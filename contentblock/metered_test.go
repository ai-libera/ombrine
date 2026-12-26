package contentblock

import (
	"context"
	"testing"
	"time"
)

func TestMeteredRefresh(t *testing.T) {
	now := time.Unix(1800000000, 0)
	metered := true
	ff := newFake()
	ff.body[listURL("ubo-badware")] = "||bad.test^\n"
	p := Policy{Enabled: true, Lists: []string{"easylist", "ubo-badware"}}
	s := New(Options{Policy: &p, Fetch: ff.fetch, Now: func() time.Time { return now },
		metered: func(context.Context) bool { return metered }})
	defer s.Close()
	check := func(ad, threat int) {
		t.Helper()
		a, b := ff.count(listURL("easylist")), ff.count(listURL("ubo-badware"))
		if a != ad || b != threat {
			t.Fatalf("fetch counts = %d, %d, want %d, %d", a, b, ad, threat)
		}
	}
	ctx := t.Context()
	s.updateDue(ctx)
	check(1, 1)
	now = now.Add(15 * 24 * time.Hour)
	next := s.updateDue(ctx)
	check(1, 1)
	if d := next.Sub(now); d < time.Second || d > time.Minute {
		t.Fatalf("recheck in %v", d)
	}
	metered = false
	now = next
	s.updateDue(ctx)
	check(2, 2)
	metered = true
	now = now.Add(15 * 24 * time.Hour)
	p.Enabled = false
	s.SetPolicy(p)
	s.updateDue(ctx)
	check(2, 2)
	p.RefreshMetered = true
	s.SetPolicy(p)
	s.updateDue(ctx)
	check(2, 3)
	p.Enabled, p.RefreshMetered = true, false
	s.SetPolicy(p)
	s.UpdateNow()
	s.updateDue(ctx)
	check(3, 4)
	now = now.Add(15 * 24 * time.Hour)
	s.updateDue(ctx)
	check(3, 4)
}

func TestMeteredMissingAndRetry(t *testing.T) {
	now := time.Unix(1800000000, 0)
	ff := newFake()
	ads, privacy := listURL("easylist"), listURL("easyprivacy")
	ff.fail = map[string]bool{privacy: true}
	p := Policy{Enabled: true, Lists: []string{"easylist", "easyprivacy"}}
	s := New(Options{Policy: &p, Fetch: ff.fetch, Now: func() time.Time { return now },
		metered: func(context.Context) bool { return true }})
	defer s.Close()
	s.updateDue(t.Context())
	now = now.Add(time.Second)
	s.updateDue(t.Context())
	if ff.count(privacy) != 1 {
		t.Fatal("lost retry backoff for missing list")
	}
	ff.fail[privacy] = false
	now = now.Add(3 * 24 * time.Hour)
	s.updateDue(t.Context())
	if ff.count(ads) != 1 || ff.count(privacy) != 2 {
		t.Fatalf("mixed pass fetched ads %d times, privacy %d", ff.count(ads), ff.count(privacy))
	}
}

func TestMeteredManualLifetime(t *testing.T) {
	for _, event := range []string{"in flight", "blocking off", "list removed"} {
		t.Run(event, func(t *testing.T) {
			now := time.Unix(1800000000, 0)
			ff := newFake()
			p := Policy{Enabled: true, Lists: []string{"easylist"}}
			var s *Service
			fetch := func(ctx context.Context, u string) ([]byte, error) {
				if event == "in flight" {
					s.UpdateNow()
				}
				return ff.fetch(ctx, u)
			}
			s = New(Options{Policy: &p, Fetch: fetch, Now: func() time.Time { return now },
				metered: func(context.Context) bool { return true }})
			defer s.Close()
			s.updateDue(t.Context())
			if event != "in flight" {
				s.UpdateNow()
				disabled := p
				if event == "blocking off" {
					disabled.Enabled = false
				} else {
					disabled.Lists = []string{BuiltinID}
				}
				s.SetPolicy(disabled)
				s.SetPolicy(p)
			}
			now = now.Add(15 * 24 * time.Hour)
			s.updateDue(t.Context())
			if n := ff.count(listURL("easylist")); n != 1 {
				t.Fatalf("manual request leaked into a later refresh: %d fetches", n)
			}
		})
	}
}

func TestMeteredDeferredRetry(t *testing.T) {
	now := time.Unix(1800000000, 0)
	ff := newFake()
	u := listURL("easylist")
	p := Policy{Enabled: true, Lists: []string{"easylist"}}
	queries := 0
	s := New(Options{Policy: &p, Fetch: ff.fetch, Now: func() time.Time { return now },
		metered: func(context.Context) bool {
			queries++
			return true
		}})
	defer s.Close()
	s.updateDue(t.Context())
	ff.fail = map[string]bool{u: true}
	s.UpdateNow()
	s.updateDue(t.Context())
	s.updateDue(t.Context())
	before := s.Status().Lists[0]
	if queries != 0 || ff.count(u) != 2 || before.Error == "" || !before.NextUpdate.After(now) {
		t.Fatalf("manual attempt or backoff: %+v, %d queries", before, queries)
	}
	now = before.NextUpdate
	s.updateDue(t.Context())
	after := s.Status().Lists[0]
	if !after.Deferred || after.Error != before.Error || after.NextUpdate != before.NextUpdate || ff.count(u) != 2 {
		t.Fatalf("deferred retry: %+v", after)
	}
	p.RefreshMetered = true
	s.SetPolicy(p)
	ff.fail[u] = false
	s.updateDue(t.Context())
	if l := s.Status().Lists[0]; l.Deferred || l.Error != "" || ff.count(u) != 3 {
		t.Fatalf("opt-in did not resume retry: %+v", l)
	}
}

func TestMeteredPolicyDuringQuery(t *testing.T) {
	now := time.Unix(1800000000, 0)
	ff := newFake()
	p := Policy{Enabled: true, Lists: []string{"easylist"}}
	var s *Service
	s = New(Options{Policy: &p, Fetch: ff.fetch, Now: func() time.Time { return now },
		metered: func(context.Context) bool {
			s.SetPolicy(Policy{Enabled: false})
			return false
		}})
	defer s.Close()
	s.updateDue(t.Context())
	now = now.Add(15 * 24 * time.Hour)
	s.updateDue(t.Context())
	if n := ff.count(listURL("easylist")); n != 1 {
		t.Fatalf("started a disabled download: %d fetches", n)
	}
}
