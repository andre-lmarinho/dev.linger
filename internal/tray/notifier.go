package tray

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	notificationsInterface = "org.freedesktop.Notifications"
	notificationsPath      = dbus.ObjectPath("/org/freedesktop/Notifications")

	offerAction = "stop"
)

// notifier shows desktop notifications and runs what their button offers.
type notifier struct {
	// send shows a notification; actions alternates action keys and labels.
	send func(summary, body string, actions []string) (uint32, error)

	mu     sync.Mutex
	offers map[uint32]func()
}

func newNotifier(send func(summary, body string, actions []string) (uint32, error)) *notifier {
	return &notifier{send: send, offers: map[uint32]func(){}}
}

func (n *notifier) failure(summary string, err error) {
	log.Printf("%s: %v", summary, err)
	if _, err := n.send(validText(summary), validText(err.Error()), nil); err != nil {
		log.Printf("notify: %v", err)
	}
}

// offer shows a notification with one button, which works until the
// notification closes or the button is used.
func (n *notifier) offer(summary, body, button string, run func()) {
	// Held across send so a close or click signal cannot arrive before the ID is registered.
	n.mu.Lock()
	defer n.mu.Unlock()
	id, err := n.send(validText(summary), validText(body), []string{offerAction, button})
	if err != nil {
		log.Printf("notify: %v", err)
		return
	}
	n.offers[id] = run
}

func (n *notifier) take(id uint32) func() {
	n.mu.Lock()
	defer n.mu.Unlock()
	run := n.offers[id]
	delete(n.offers, id)
	return run
}

// handle receives the signals of every notification on the desktop, not only
// DevLinger's.
func (n *notifier) handle(signal *dbus.Signal) {
	switch signal.Name {
	case notificationsInterface + ".ActionInvoked":
		var id uint32
		var action string
		if dbus.Store(signal.Body, &id, &action) != nil {
			return
		}
		if run := n.take(id); run != nil && action == offerAction {
			go run()
		}
	case notificationsInterface + ".NotificationClosed":
		var id, reason uint32
		if dbus.Store(signal.Body, &id, &reason) == nil {
			n.take(id)
		}
	}
}

func sendNotification(ctx context.Context, conn *dbus.Conn) func(summary, body string, actions []string) (uint32, error) {
	return func(summary, body string, actions []string) (id uint32, err error) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		err = conn.Object(notificationsInterface, notificationsPath).CallWithContext(ctx, notificationsInterface+".Notify", 0,
			"DevLinger", uint32(0), "dialog-warning", summary, body, actions, map[string]dbus.Variant{}, int32(-1)).Store(&id)
		return id, err
	}
}
