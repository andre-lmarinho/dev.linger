package tray

import (
	"errors"
	"slices"
	"strings"

	"github.com/godbus/dbus/v5"
)

// menuService exports a menu as com.canonical.dbusmenu.
type menuService struct{ menu *menu }

type itemProperties struct {
	ID         int32
	Properties map[string]dbus.Variant
}

// event is a dbusmenu Event call. Data and Timestamp exist only for the D-Bus
// wire shape; a click carries neither.
type event struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

func (s menuService) find(id int32) (layout, uint32, bool) {
	s.menu.mu.RLock()
	defer s.menu.mu.RUnlock()
	item, ok := findItem(s.menu.root(), id)
	return item, s.menu.revision, ok
}

func (s menuService) GetLayout(parent int32, depth int32, _ []string) (uint32, layout, *dbus.Error) {
	item, revision, ok := s.find(parent)
	if !ok {
		return 0, layout{}, dbus.MakeFailedError(errors.New("unknown menu item"))
	}
	return revision, limitDepth(item, depth), nil
}

func (s menuService) GetGroupProperties(ids []int32, _ []string) ([]itemProperties, *dbus.Error) {
	var result []itemProperties
	for _, id := range ids {
		if item, _, ok := s.find(id); ok {
			result = append(result, itemProperties{item.ID, item.Properties})
		}
	}
	return result, nil
}

func (s menuService) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	item, _, _ := s.find(id)
	value, ok := item.Properties[name]
	if !ok {
		return dbus.Variant{}, dbus.MakeFailedError(errors.New("unknown property"))
	}
	return value, nil
}

func (s menuService) Event(id int32, eventID string, _ dbus.Variant, _ uint32) *dbus.Error {
	if eventID == "clicked" {
		s.menu.click(id)
	}
	return nil
}

func (s menuService) EventGroup(events []event) ([]int32, *dbus.Error) {
	for _, e := range events {
		s.Event(e.ID, e.EventID, e.Data, e.Timestamp)
	}
	return nil, nil
}

func (s menuService) AboutToShow(id int32) (bool, *dbus.Error) {
	s.AboutToShowGroup([]int32{id})
	return false, nil
}

func (s menuService) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	if slices.Contains(ids, 0) {
		s.menu.opened()
	}
	return nil, nil, nil
}

// validText makes text safe to send: names from /proc may hold any bytes, and
// D-Bus drops a message that is not valid UTF-8.
func validText(text string) string { return strings.ToValidUTF8(text, "\uFFFD") }

func findItem(item layout, id int32) (layout, bool) {
	if item.ID == id {
		return item, true
	}
	for _, child := range item.Children {
		if found, ok := findItem(child.Value().(layout), id); ok {
			return found, true
		}
	}
	return layout{}, false
}

// limitDepth copies item down to depth levels; a negative depth is unlimited.
func limitDepth(item layout, depth int32) layout {
	children := item.Children
	item.Children = nil
	if depth == 0 {
		return item
	}
	for _, child := range children {
		item.Children = append(item.Children, dbus.MakeVariant(limitDepth(child.Value().(layout), depth-1)))
	}
	return item
}
