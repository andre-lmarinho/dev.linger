package tray

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/godbus/dbus/v5"
)

type menuItem struct {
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

// validText makes text safe to send: names from /proc may hold any bytes, and
// D-Bus drops a message that is not valid UTF-8.
func validText(text string) string { return strings.ToValidUTF8(text, "\uFFFD") }

func (t *Tray) GetLayout(parent int32, depth int32, properties []string) (uint32, layout, *dbus.Error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	root := t.root()
	if parent != 0 {
		found, ok := findItem(root, parent)
		if !ok {
			return 0, root, dbus.MakeFailedError(fmt.Errorf("unknown menu item"))
		}
		root = found
	}
	return t.revision, limitDepth(root, depth), nil
}

func (t *Tray) root() layout {
	root := layout{ID: 0, Properties: map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}, Children: make([]dbus.Variant, len(t.menu))}
	for i, item := range t.menu {
		root.Children[i] = dbus.MakeVariant(item)
	}
	return root
}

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

func limitDepth(item layout, depth int32) layout {
	if depth == 0 {
		item.Children = []dbus.Variant{}
		return item
	}
	// The children are shared with the stored menu.
	children := make([]dbus.Variant, len(item.Children))
	for i, child := range item.Children {
		next := depth
		if depth > 0 {
			next--
		}
		children[i] = dbus.MakeVariant(limitDepth(child.Value().(layout), next))
	}
	item.Children = children
	return item
}

func (t *Tray) GetGroupProperties(ids []int32, names []string) ([]menuItem, *dbus.Error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	var result []menuItem
	root := t.root()
	for _, id := range ids {
		if item, ok := findItem(root, id); ok {
			result = append(result, menuItem{item.ID, item.Properties})
		}
	}
	if result == nil {
		result = []menuItem{}
	}
	return result, nil
}

func (t *Tray) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	root := t.root()
	if item, ok := findItem(root, id); ok {
		if value, ok := item.Properties[name]; ok {
			return value, nil
		}
	}
	return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unknown property"))
}

func (t *Tray) Event(id int32, eventID string, _ dbus.Variant, _ uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	t.mu.RLock()
	a, found := t.actions[id]
	ctx := t.ctx
	t.mu.RUnlock()
	if !found {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if a.url != "" {
		go func() {
			if err := t.open(a.url); err != nil {
				t.report("Couldn't open "+a.url, err)
			}
		}()
		return nil
	}
	go t.stopServices(ctx, a.stop)
	return nil
}

func (t *Tray) EventGroup(events []event) ([]int32, *dbus.Error) {
	for _, e := range events {
		t.Event(e.ID, e.EventID, e.Data, e.Timestamp)
	}
	return []int32{}, nil
}

func (t *Tray) AboutToShow(id int32) (bool, *dbus.Error) {
	if id == 0 {
		t.requestRefresh()
	}
	return false, nil
}

func (t *Tray) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	if slices.Contains(ids, 0) {
		t.requestRefresh()
	}
	return []int32{}, []int32{}, nil
}
