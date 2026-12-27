package ui

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"browser/download"
	"browser/platform"
	"browser/platform/notify"
	"browser/profile"
)

type downloadNotifier struct {
	early  notify.Event
	event  func(notify.Event)
	closed int
}

func (n *downloadNotifier) Show(_ context.Context, _ notify.Notification, event func(notify.Event)) (func(), error) {
	n.event = event
	if n.early != 0 {
		event(n.early)
	}
	return func() { n.closed++ }, nil
}

func TestDownloadAlertRelease(t *testing.T) {
	old := osNotifier
	defer func() { osNotifier = old }()
	for _, e := range []notify.Event{notify.Closed, notify.Failed, notify.Clicked, 0} {
		synctest.Test(t, func(t *testing.T) {
			n := &downloadNotifier{}
			if e == notify.Failed {
				n.early = e
			}
			osNotifier = func() notify.Backend { return n }
			go showDownloadNotification("book.pdf")
			synctest.Wait()
			if e != 0 {
				n.event(e)
				n.event(notify.Closed)
			}
			synctest.Wait()
			if e == 0 {
				time.Sleep(time.Minute)
			}
			synctest.Wait()
			if n.closed != 1 {
				t.Errorf("event %d: closed %d times", e, n.closed)
			}
		})
	}
}

type downloadTestShell struct {
	platform.Window
	action  func(uint32, string)
	updates []string
	saves   int
}

func (s *downloadTestShell) SetDownloadHandler(_ bool, f func(uint32, string)) { s.action = f }
func (s *downloadTestShell) DownloadStatus(status string)                      { s.updates = append(s.updates, status) }
func (s *downloadTestShell) Load() []byte                                      { return nil }
func (s *downloadTestShell) Save([]byte) error                                 { s.saves++; return nil }

func TestDownloadWatcher(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := new(downloadTestShell)
		b := &Browser{win: s}
		m := download.NewManager(download.Config{Store: s})
		defer m.Close()
		stop := b.watchDownloads(m, false)
		m.Suspend()
		synctest.Wait()
		m.Suspend()
		synctest.Wait()
		s.action(5, "42")
		synctest.Wait()
		if s.saves != 3 {
			t.Errorf("suspend stalled during progress throttle: %d saves", s.saves)
		}
		var ack struct{ Checkpoint string }
		for _, data := range s.updates {
			_ = json.Unmarshal([]byte(data), &ack)
			if ack.Checkpoint != "" {
				break
			}
		}
		if ack.Checkpoint != "42" {
			t.Error("missing checkpoint acknowledgement")
		}
		before := len(s.updates)
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		if len(s.updates) != before+1 {
			t.Error("missing coalesced update")
		}
		stop()
		synctest.Wait()
		if s.action != nil || len(s.updates) != before+2 {
			t.Error("missing detach or final clear")
		}
	})
}

func TestDownloadQueued(t *testing.T) {
	items := []download.Item{{ID: 1, Waiting: "Queued"}, {ID: 2, CanPause: true}, {ID: 3}}
	s := statusForDownloads(items, nil, false)
	if s.Count != 2 || s.ID != "2" {
		t.Errorf("count %d, target %q", s.Count, s.ID)
	}
	items[1].State = download.StateFailed
	s = statusForDownloads(items, nil, false)
	data, _ := json.Marshal(s)
	var result struct{ Failed bool }
	_ = json.Unmarshal(data, &result)
	if !result.Failed {
		t.Error("failure indistinguishable from success")
	}
}

func TestDownloadFocus(t *testing.T) {
	prof, err := profile.Open(profile.Options{Dir: t.TempDir(), CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer prof.Close()
	// Supply the manager snapshot just after a previously active file finished.
	hist := prof.DownloadHistory()
	if err := hist.Save([]byte(`{"version":1,"items":[{"id":7,"state":3}]}`)); err != nil {
		t.Fatal(err)
	}
	m := download.NewManager(download.Config{Store: hist})
	defer m.Close()
	a, b := new(Browser), new(Browser)
	shared := &dlShared{wins: []*Browser{a, b}}
	for _, w := range shared.wins {
		w.prof = prof
		w.dl.s, w.dl.m = shared, m
		w.dl.session = map[int64]bool{7: true}
	}
	old := osNotifier
	defer func() { osNotifier = old }()
	synctest.Test(t, func(t *testing.T) {
		n := &downloadNotifier{early: notify.Closed}
		osNotifier = func() notify.Backend { return n }
		a.dl.unfocused = true
		for _, background := range []bool{false, true} {
			b.dl.unfocused = background
			for _, w := range shared.wins {
				w.dl.states = map[int64]download.State{7: download.StateInProgress}
				w.downloadsChanged(false)
				synctest.Wait()
			}
			if !background && n.event != nil {
				t.Error("alert while second window focused")
			}
		}
		if n.closed != 1 {
			t.Errorf("want one released background alert, got %d", n.closed)
		}
	})
}
