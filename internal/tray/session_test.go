package tray

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/devlinger/devlinger/internal/monitor"
	"github.com/godbus/dbus/v5"
)

type notification struct {
	summary, body string
	actions       []string
}

// harness drives a session the way the scan loop, the tray host and the
// notification daemon do, and records what reaches the outside.
type harness struct {
	*testing.T
	session *session
	menu    menuService

	mu      sync.Mutex
	stopErr error
	stopped []monitor.Service
	opened  []string
	shown   []notification
}

func simulate(t *testing.T, test func(h *harness)) {
	synctest.Test(t, func(t *testing.T) {
		h := &harness{T: t}
		h.session = newSession(t.Context(), desktop{
			stop: func(_ context.Context, s monitor.Service) error {
				h.mu.Lock()
				defer h.mu.Unlock()
				h.stopped = append(h.stopped, s)
				return h.stopErr
			},
			open: func(url string) error {
				h.mu.Lock()
				defer h.mu.Unlock()
				h.opened = append(h.opened, url)
				return nil
			},
			notify: func(summary, body string, actions []string) (uint32, error) {
				h.mu.Lock()
				defer h.mu.Unlock()
				h.shown = append(h.shown, notification{summary, body, actions})
				return uint32(len(h.shown)), nil
			},
		})
		h.menu = menuService{h.session.menu}
		test(h)
	})
}

func (h *harness) scan(services ...monitor.Service) bool {
	changed := h.session.update(services, nil)
	synctest.Wait()
	return changed
}

func (h *harness) rows() []layout {
	_, root, err := h.menu.GetLayout(0, -1, nil)
	if err != nil {
		h.Fatal(err)
	}
	return children(root)
}

func (h *harness) find(label string) layout {
	h.Helper()
	row, ok := findLabel(h.rows(), label)
	if !ok {
		h.Fatalf("no row %q in %q", label, labels(h.rows()))
	}
	return row
}

func (h *harness) click(id int32) {
	h.menu.Event(id, "clicked", dbus.Variant{}, 0)
	synctest.Wait()
}

func (h *harness) signal(member string, body ...any) {
	h.session.notifier.handle(&dbus.Signal{Name: "org.freedesktop.Notifications." + member, Body: body})
	synctest.Wait()
}

func (h *harness) stoppedNames() []string {
	var names []string
	for _, s := range h.stopped {
		names = append(names, s.Name)
	}
	slices.Sort(names)
	return names
}

func (h *harness) refreshRequested() bool {
	select {
	case <-h.session.refresh:
		return true
	default:
		return false
	}
}

func children(item layout) []layout {
	var rows []layout
	for _, child := range item.Children {
		row, ok := child.Value().(layout)
		if !ok { // decoded from the bus
			if err := dbus.Store(child.Value().([]any), &row.ID, &row.Properties, &row.Children); err != nil {
				panic(err)
			}
		}
		rows = append(rows, row)
	}
	return rows
}

func labels(rows []layout) []string {
	var result []string
	for _, row := range rows {
		label, ok := row.Properties["label"].Value().(string)
		if !ok {
			label = "-"
		}
		result = append(result, label)
	}
	return result
}

func findLabel(rows []layout, label string) (layout, bool) {
	for _, row := range rows {
		if row.Properties["label"].Value() == label {
			return row, true
		}
		if found, ok := findLabel(children(row), label); ok {
			return found, true
		}
	}
	return layout{}, false
}

func workload() []monitor.Service {
	return []monitor.Service{
		{Name: "Vite", Kind: monitor.Server, PID: 42, Project: "/w/shop", Ports: []uint16{5173}},
		{Name: "shop", Kind: monitor.Compose, Project: "/w/shop", Ports: []uint16{5432}, ContainerIDs: []string{"db"}},
		{Name: "Django", Kind: monitor.Server, PID: 43, Project: "/w/api", Ports: []uint16{8000}},
		{Name: "spotify", PID: 44, Project: "/home/u", Ports: []uint16{57621}},
	}
}

func TestMenuRows(t *testing.T) {
	long := strings.Repeat("x", 60)
	for _, tc := range []struct {
		name     string
		services []monitor.Service
		open     string // the submenu to look at; the top level if empty
		want     []string
	}{
		{"projects", workload(), "", []string{"api :8000", "shop :5173, :5432", "-", "Other listeners (1)", "-", "Stop everything"}},
		{"project", workload(), "shop :5173, :5432", []string{"Stop all (2)", "-", "Stop Vite :5173", "Stop Docker Compose (1) :5432", "-", "Open localhost:5173"}},
		{"unrecognized", workload(), "Other listeners (1)", []string{"Stop spotify :57621"}},
		{"stop everything confirms", workload(), "Stop everything", []string{"Stop 3 services in 2 projects"}},
		{"nothing", nil, "", []string{"Nothing left running"}},
		{"only unrecognized", workload()[3:], "", []string{"Other listeners (1)"}},
		{"one service", []monitor.Service{{Name: "Vite", Kind: monitor.Server, Project: "/w/shop"}}, "shop", []string{"Stop Vite"}},
		{"many ports", []monitor.Service{{Name: "Vite", Kind: monitor.Server, Ports: []uint16{1, 2, 3, 4}}}, "", []string{"Vite :1, :2, :3, …"}},
		{"standalone containers", []monitor.Service{
			{Name: "redis", Kind: monitor.Container, ContainerIDs: []string{"a"}},
			{Name: "mongo", Kind: monitor.Container, ContainerIDs: []string{"b"}},
		}, "Containers", []string{"Stop all (2)", "-", "Stop container redis", "Stop container mongo"}},
		{"long name in another script", []monitor.Service{{Name: strings.Repeat("é", 60)}}, "Other listeners (1)", []string{"Stop " + strings.Repeat("é", 40) + "…"}},
		{"long name", []monitor.Service{{Name: long}}, "Other listeners (1)", []string{"Stop " + long[:40] + "…"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			simulate(t, func(h *harness) {
				h.scan(tc.services...)
				rows := h.rows()
				if tc.open != "" {
					rows = children(h.find(tc.open))
				}
				if got := labels(rows); !slices.Equal(got, tc.want) {
					t.Errorf("got  %q\nwant %q", got, tc.want)
				}
			})
		})
	}
}

// The menu must never offer to quit or to start at login: a product decision.
func TestMenuHasNoQuitNoAutostart(t *testing.T) {
	for _, services := range [][]monitor.Service{nil, workload()} {
		simulate(t, func(h *harness) {
			h.scan(services...)
			for _, label := range []string{"Quit", "Start at login"} {
				if _, found := findLabel(h.rows(), label); found {
					t.Errorf("forbidden row %q", label)
				}
			}
		})
	}
}

func TestScanErrorShowsNotice(t *testing.T) {
	simulate(t, func(h *harness) {
		h.scan(workload()...)
		before := labels(h.rows())
		h.session.update(nil, errors.New("boom"))
		if got := labels(h.rows()); !slices.Equal(got, []string{"Unable to read listeners"}) {
			t.Fatalf("got %q", got)
		}
		if !h.session.active || h.session.title != "Unable to read listeners" {
			t.Errorf("the icon (active %v) and title %q must not claim that nothing is running", h.session.active, h.session.title)
		}
		h.click(h.rows()[0].ID)
		if len(h.stopped) != 0 {
			t.Error("the notice stopped something")
		}
		h.scan(workload()...)
		if got := labels(h.rows()); !slices.Equal(got, before) {
			t.Errorf("recovered menu: %q, want %q", got, before)
		}
	})
}

func TestClicksStopExactlyWhatTheRowNames(t *testing.T) {
	for row, want := range map[string][]string{
		"Stop Django :8000":             {"Django"},
		"Stop spotify :57621":           {"spotify"},
		"Stop all (2)":                  {"Vite", "shop"},
		"Stop 3 services in 2 projects": {"Django", "Vite", "shop"},
		"Open localhost:5173":           nil,
		"shop :5173, :5432":             nil,
	} {
		simulate(t, func(h *harness) {
			h.scan(workload()...)
			h.click(h.find(row).ID)
			if got := h.stoppedNames(); !slices.Equal(got, want) {
				t.Errorf("%s stopped %q, want %q", row, got, want)
			}
		})
	}
}

func TestStopRequestsAScanOnceProcessesSettle(t *testing.T) {
	simulate(t, func(h *harness) {
		h.scan(workload()...)
		h.click(h.find("Stop Django :8000").ID)
		if h.refreshRequested() {
			t.Fatal("scan requested before the process had time to exit")
		}
		time.Sleep(stopSettleDelay)
		synctest.Wait()
		if !h.refreshRequested() {
			t.Fatal("stop did not request a scan")
		}
	})
}

func TestStopFailureNotifies(t *testing.T) {
	simulate(t, func(h *harness) {
		h.stopErr = errors.New("permission denied")
		h.scan(workload()...)
		h.click(h.find("Stop Django :8000").ID)
		if len(h.shown) != 1 || h.shown[0].summary != "Couldn't stop Django" || h.shown[0].body != "permission denied" || len(h.shown[0].actions) != 0 {
			t.Fatalf("got %+v", h.shown)
		}
	})
}

func TestOpenRowOpensURL(t *testing.T) {
	simulate(t, func(h *harness) {
		h.scan(workload()...)
		h.click(h.find("Open localhost:5173").ID)
		if !slices.Equal(h.opened, []string{"http://localhost:5173"}) {
			t.Fatalf("got %q", h.opened)
		}
	})
}

func TestOpeningMenuRequestsScan(t *testing.T) {
	simulate(t, func(h *harness) {
		h.menu.AboutToShow(5)
		if h.refreshRequested() {
			t.Fatal("opening a submenu requested a scan")
		}
		h.menu.AboutToShow(0)
		h.menu.AboutToShowGroup([]int32{5, 0})
		if !h.refreshRequested() {
			t.Fatal("opening the menu did not request a scan")
		}
		if h.refreshRequested() {
			t.Fatal("requests must not pile up")
		}
	})
}

func TestRescanKeepsOpenMenu(t *testing.T) {
	simulate(t, func(h *harness) {
		h.scan(workload()...)
		revision := h.session.menu.currentRevision()
		django := h.find("Stop Django :8000").ID
		if h.scan(workload()...) || h.session.menu.currentRevision() != revision {
			t.Fatal("an unchanged rescan was announced")
		}
		if !h.scan(workload()[:3]...) || h.session.menu.currentRevision() == revision {
			t.Fatal("a changed rescan was not announced")
		}
		if got := h.find("Stop Django :8000").ID; got != django {
			t.Fatalf("a row that stayed changed its ID from %d to %d", django, got)
		}
	})
}

func TestStaleRowDoesNotStopAnotherService(t *testing.T) {
	simulate(t, func(h *harness) {
		h.scan(monitor.Service{Name: "old", Kind: monitor.Server, PID: 1})
		stale := h.find("Stop old").ID
		h.scan(monitor.Service{Name: "new", Kind: monitor.Server, PID: 2})
		h.click(stale)
		if len(h.stopped) != 0 {
			t.Fatalf("stopped %+v", h.stopped)
		}
	})
}

func TestEditorClosedOffersToStop(t *testing.T) {
	simulate(t, func(h *harness) {
		open := workload()
		open[0].EditorOpen = true
		h.scan(open...)
		h.scan(open...)
		if len(h.shown) != 0 {
			t.Fatalf("notified while the editor is open: %+v", h.shown)
		}
		h.scan(workload()...)
		if len(h.shown) != 1 {
			t.Fatalf("got %d notifications, want 1", len(h.shown))
		}
		got := h.shown[0]
		if got.summary != "Editor closed: shop is still running" || got.body != "Vite :5173\nDocker Compose (1) :5432" || len(got.actions) != 2 || got.actions[1] != "Stop all (2)" {
			t.Fatalf("got %+v", got)
		}
		h.scan(append(workload(), monitor.Service{Name: "Astro", Kind: monitor.Server, PID: 99, Project: "/w/shop"})...)
		if len(h.shown) != 1 {
			t.Fatalf("notified twice: %+v", h.shown)
		}

		h.signal("ActionInvoked", uint32(1), got.actions[0])
		if want := []string{"Vite", "shop"}; !slices.Equal(h.stoppedNames(), want) {
			t.Fatalf("the button stopped %q, want only the listed %q", h.stoppedNames(), want)
		}
		h.signal("ActionInvoked", uint32(1), got.actions[0])
		if len(h.stopped) != 2 {
			t.Fatal("the button worked twice")
		}
	})
}

// Supabase containers carry no directory label: once the server that tied them
// to the project directory exits with the editor, they form a group of their own.
func TestEditorClosedNotifiesForContainersLeftAlone(t *testing.T) {
	simulate(t, func(h *harness) {
		db := monitor.Service{Name: "trip", Kind: monitor.Compose, Ports: []uint16{54322}, ContainerIDs: []string{"db"}}
		tied := db
		tied.Project, tied.EditorOpen = "/w/trip", true
		h.scan(monitor.Service{Name: "Next.js", Kind: monitor.Server, PID: 1, Project: "/w/trip", EditorOpen: true}, tied)
		h.scan(db)
		if len(h.shown) != 1 || h.shown[0].summary != "Editor closed: trip is still running" || h.shown[0].body != "Docker Compose (1) :54322" {
			t.Fatalf("got %+v", h.shown)
		}
	})
}

func TestEditorClosedNotifiesOnlyItsOwnProject(t *testing.T) {
	simulate(t, func(h *harness) {
		a := monitor.Service{Name: "Vite", Kind: monitor.Server, PID: 1, Project: "/a/app", EditorOpen: true}
		b := monitor.Service{Name: "Vite", Kind: monitor.Server, PID: 2, Project: "/b/app"}
		h.scan(a, b)
		h.scan(a, b)
		if len(h.shown) != 0 {
			t.Fatalf("notified for a project never seen open: %+v", h.shown)
		}
		a.EditorOpen = false
		h.scan(a, b)
		if len(h.shown) != 1 {
			t.Fatalf("got %+v, want one notification for /a/app", h.shown)
		}
	})
}

func TestNotificationSignalsThatMustNotStop(t *testing.T) {
	for name, send := range map[string]func(h *harness){
		"button after closing": func(h *harness) {
			h.signal("NotificationClosed", uint32(1), uint32(2))
			h.signal("ActionInvoked", uint32(1), h.shown[0].actions[0])
		},
		"another notification": func(h *harness) { h.signal("ActionInvoked", uint32(9), h.shown[0].actions[0]) },
		"another action":       func(h *harness) { h.signal("ActionInvoked", uint32(1), "default") },
		"malformed":            func(h *harness) { h.signal("ActionInvoked", "1") },
	} {
		t.Run(name, func(t *testing.T) {
			simulate(t, func(h *harness) {
				open := workload()
				open[0].EditorOpen = true
				h.scan(open...)
				h.scan(workload()...)
				send(h)
				if len(h.stopped) != 0 {
					t.Fatalf("stopped %+v", h.stopped)
				}
			})
		})
	}
}
