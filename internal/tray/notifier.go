package tray

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/devlinger/devlinger/internal/monitor"
	"github.com/godbus/dbus/v5"
)

func (t *Tray) report(summary string, err error) {
	log.Printf("%s: %v", summary, err)
	if t.notify != nil {
		t.notify(summary, err.Error(), nil)
	}
}

func (t *Tray) notifyClosed(g group) {
	if t.notify == nil {
		return
	}
	lines := make([]string, len(g.services))
	for i, s := range g.services {
		lines[i] = strings.TrimPrefix(stopLabel(s), "Stop ")
	}
	action := "Stop"
	if len(g.services) > 1 {
		action = fmt.Sprintf("Stop all (%d)", len(g.services))
	}
	// Held across Notify so a close or click signal cannot arrive before the ID is registered.
	t.pendingMu.Lock()
	defer t.pendingMu.Unlock()
	id := t.notify("Editor closed: "+g.title+" is still running", strings.Join(lines, "\n"), []string{"stop", action})
	if id == 0 {
		return
	}
	if t.pending == nil {
		t.pending = map[uint32][]monitor.Service{}
	}
	t.pending[id] = g.services
}

func (t *Tray) handleNotification(signal *dbus.Signal) bool {
	if signal == nil || len(signal.Body) != 2 {
		return false
	}
	id, ok := signal.Body[0].(uint32)
	if !ok {
		return false
	}
	switch signal.Name {
	case "org.freedesktop.Notifications.ActionInvoked":
		t.pendingMu.Lock()
		services := t.pending[id]
		delete(t.pending, id)
		t.pendingMu.Unlock()
		ctx := t.ctx
		if signal.Body[1] == "stop" && len(services) > 0 {
			if ctx == nil {
				ctx = context.Background()
			}
			go t.stopServices(ctx, services)
		}
	case "org.freedesktop.Notifications.NotificationClosed":
		t.pendingMu.Lock()
		delete(t.pending, id)
		t.pendingMu.Unlock()
	default:
		return false
	}
	return true
}

func notify(ctx context.Context, conn *dbus.Conn, summary, body string, actions []string) uint32 {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if actions == nil {
		actions = []string{}
	}
	var id uint32
	err := conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications").CallWithContext(ctx,
		"org.freedesktop.Notifications.Notify", 0,
		"DevLinger", uint32(0), "dialog-warning", validText(summary), validText(body), actions, map[string]dbus.Variant{}, int32(-1)).Store(&id)
	if err != nil {
		log.Printf("notify: %v", err)
	}
	return id
}
