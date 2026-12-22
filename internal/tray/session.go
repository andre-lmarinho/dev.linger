package tray

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/devlinger/devlinger/internal/monitor"
)

// stopSettleDelay gives stopped processes time to exit before the next scan:
// SIGTERM does not wait for them.
const stopSettleDelay = time.Second

// desktop is what a session needs from the outside.
type desktop struct {
	stop   func(context.Context, monitor.Service) error
	open   func(url string) error
	notify func(summary, body string, actions []string) (uint32, error)
}

// session turns scans into menu rows and notifications, and clicks into stops.
type session struct {
	ctx      context.Context
	desktop  desktop
	menu     *menu
	notifier *notifier
	editors  editorWatch
	refresh  chan struct{}
	title    string
	active   bool
}

func newSession(ctx context.Context, d desktop) *session {
	s := &session{ctx: ctx, desktop: d, notifier: newNotifier(d.notify), refresh: make(chan struct{}, 1)}
	s.menu = &menu{stop: s.stop, open: s.open, opened: s.requestRefresh}
	s.update(nil, nil)
	return s
}

// update shows the result of a scan and reports whether anything changed.
func (s *session) update(services []monitor.Service, scanErr error) bool {
	if scanErr != nil {
		s.title, s.active = "Unable to read listeners", true
		return s.menu.showNotice(s.title)
	}
	projects, others := groupServices(services)
	for _, g := range s.editors.closed(projects) {
		go s.offerStop(g)
	}
	s.title, s.active = projectsTitle(len(projects)), len(projects) > 0
	return s.menu.showServices(projects, others)
}

func (s *session) offerStop(g group) {
	lines := make([]string, len(g.services))
	for i, service := range g.services {
		lines[i] = describe(service)
	}
	button := "Stop"
	if len(g.services) > 1 {
		button = stopAllLabel(g)
	}
	s.notifier.offer("Editor closed: "+g.title+" is still running", strings.Join(lines, "\n"), button, func() { s.stop(g.services) })
}

func (s *session) stop(services []monitor.Service) {
	var wg sync.WaitGroup
	for _, service := range services {
		wg.Go(func() {
			if err := s.desktop.stop(s.ctx, service); err != nil {
				s.notifier.failure("Couldn't stop "+service.Name, err)
			}
		})
	}
	wg.Wait()
	select {
	case <-s.ctx.Done():
	case <-time.After(stopSettleDelay):
		s.requestRefresh()
	}
}

func (s *session) open(url string) {
	if err := s.desktop.open(url); err != nil {
		s.notifier.failure("Couldn't open "+url, err)
	}
}

func (s *session) requestRefresh() {
	select {
	case s.refresh <- struct{}{}:
	default:
	}
}
