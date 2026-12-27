package profile

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"browser/netload"
	"browser/platform/netcost"
)

const ctFile = "transparency.json"

type CTProvider struct {
	List, Signature, Key string
	Auto                 bool
}

func (c CTProvider) Valid() bool {
	if (c.Signature == "") != (c.Key == "") || len(c.Key) > 8192 {
		return false
	}
	for i, s := range []string{c.List, c.Signature} {
		if i == 1 && s == "" {
			continue
		}
		if len(s) > 2048 || strings.IndexFunc(s, func(r rune) bool { return !unicode.IsGraphic(r) || unicode.IsSpace(r) }) >= 0 || strings.ContainsAny(s, "\\#\r\n\t ") {
			return false
		}
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			return false
		}
	}
	return true
}

type CTStatus struct {
	CTProvider
	Published, Checked  time.Time
	Busy, Failed, Stale bool
}

type ctRecord struct {
	CTProvider
	Data, Proof []byte
	Updated     time.Time
}

type ctState struct {
	once                   sync.Once
	mu                     sync.Mutex
	record                 ctRecord
	policy                 *netload.CTPolicy
	clients                map[*netload.NetworkState]bool
	failed, closed, warned bool
	timer                  *time.Timer
	generation             uint64
	retry                  time.Time
	cancel                 context.CancelFunc
	wg                     sync.WaitGroup
}

func (p *Profile) ctOwner() *Profile {
	r := p.Root()
	if r.regular != nil {
		return r.regular.Root()
	}
	return r
}

func (p *Profile) attachCT() {
	r := p.ctOwner()
	s := &r.ct
	s.once.Do(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.clients = make(map[*netload.NetworkState]bool)
		if r.dir != "" {
			r.loadCT(r.dir)
		}
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed && !s.clients[p.net] {
		s.clients[p.net] = true
		p.net.SetCT(s.policy)
		r.scheduleCT()
	}
}

func (r *Profile) loadCT(dir string) {
	b, err := readFileLimited(filepath.Join(dir, ctFile), 6<<20)
	if b == nil && err == nil {
		return
	}
	s := &r.ct
	var v ctRecord
	if err != nil || json.Unmarshal(b, &v) != nil {
		s.failed = true
		return
	}
	if v.List == "" {
		return
	}
	if !v.CTProvider.Valid() || (v.Key == "") != (len(v.Proof) == 0) {
		s.failed = true
		return
	}
	s.record = v
	s.policy, err = netload.ParseCTAt(v.Data, v.Proof, v.Key, nil, v.Updated)
	s.failed = err != nil
}

// Only the persistent owner schedules downloads. A private window shares
// enforcement without creating another refresh loop.
func (r *Profile) scheduleCT() {
	s := &r.ct
	if s.closed || s.timer != nil || r.dir == "" || !s.record.Auto || s.policy == nil {
		return
	}
	delay := time.Until(s.record.Updated.Add(24 * time.Hour))
	if delay > 24*time.Hour {
		delay = 24 * time.Hour
	}
	if retry := time.Until(s.retry); retry > delay {
		delay = retry
	}
	if delay < time.Minute {
		delay = time.Minute
	}
	generation := s.generation
	s.timer = time.AfterFunc(delay, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed || generation != s.generation || !s.record.Auto {
			return
		}
		s.timer = nil
		if s.cancel == nil {
			r.startCT(s.record.CTProvider, true)
		}
	})
}

func (p *Profile) CTStatus() CTStatus {
	p.attachCT()
	s := &p.ctOwner().ct
	s.mu.Lock()
	defer s.mu.Unlock()
	v := CTStatus{CTProvider: s.record.CTProvider, Busy: s.cancel != nil, Failed: s.failed}
	if s.policy != nil {
		v.Published = s.policy.Published()
		v.Checked = s.record.Updated
		v.Stale = !s.policy.Fresh(time.Now())
	}
	return v
}

func (p *Profile) DownloadCT(c CTProvider) bool {
	if !c.Valid() {
		return false
	}
	p.attachCT()
	r := p.ctOwner()
	s := &r.ct
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.cancel != nil {
		return false
	}
	r.startCT(c, false)
	return true
}

func (r *Profile) startCT(c CTProvider, auto bool) {
	s := &r.ct
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	generation := s.generation
	s.cancel = cancel
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		skip := auto && !r.prefs.Get().RefreshMetered && netcost.Metered(ctx)
		var rec ctRecord
		var policy *netload.CTPolicy
		if !skip && ctx.Err() == nil {
			l := &netload.Loader{Net: r.NetworkState(), HSTS: r.HSTS(), MaxBodySize: 4 << 20}
			rec, policy = fetchCT(ctx, l, c)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed || generation != s.generation || s.cancel == nil {
			return
		}
		s.cancel = nil
		s.retry = time.Now().Add(time.Hour)
		if !skip {
			// Preserve the last verified list across failed refreshes.
			s.failed = policy == nil || !r.commitCT(rec, policy)
		}
		r.scheduleCT()
	}()
}

func fetchCT(ctx context.Context, l *netload.Loader, c CTProvider) (ctRecord, *netload.CTPolicy) {
	var empty ctRecord
	if !c.Valid() {
		return empty, nil
	}
	get := func(raw string, n int64) ([]byte, error) {
		u, _ := url.Parse(raw)
		resp, err := l.Fetch(ctx, netload.Request{URL: u, Initiator: u, InitiatorAddressSpace: netload.AddressPublic, Credentials: netload.CredentialsOmit, Cache: netload.CacheNoStore, MaxBodySize: n, NoReferrer: true, Redirect: netload.RedirectManual})
		if err != nil || resp.Status != 200 || len(resp.Body) == 0 || int64(len(resp.Body)) > n {
			return nil, errors.New("invalid list response")
		}
		return resp.Body, nil
	}
	data, err := get(c.List, 4<<20)
	if err != nil {
		return empty, nil
	}
	var sig []byte
	if c.Key != "" {
		sig, err = get(c.Signature, 512)
		if err != nil {
			return empty, nil
		}
	}
	checked := time.Now().UTC()
	policy, err := netload.ParseCTAt(data, sig, c.Key, nil, checked)
	if err != nil || policy.Published().After(checked) || ctx.Err() != nil {
		return empty, nil
	}
	return ctRecord{c, data, sig, checked}, policy
}

func (r *Profile) commitCT(rec ctRecord, policy *netload.CTPolicy) bool {
	s := &r.ct
	old := s.record.CTProvider
	old.Auto = rec.Auto
	if policy != nil && s.policy != nil && old == rec.CTProvider && !policy.CanReplace(s.policy, bytes.Equal(rec.Data, s.record.Data)) {
		return false
	}
	if r.dir != "" {
		b, err := json.Marshal(rec)
		if err != nil || writeFileAtomic(filepath.Join(r.dir, ctFile), b) != nil {
			return false
		}
	}
	s.generation++
	s.retry = time.Time{}
	s.policy, s.record = policy, rec
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
	for n := range s.clients {
		n.SetCT(policy)
	}
	return true
}

func (p *Profile) DisableCT() bool {
	p.attachCT()
	r := p.ctOwner()
	s := &r.ct
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || !r.commitCT(ctRecord{}, nil) {
		return false
	}
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.failed = false
	return true
}

func (p *Profile) closeCT() {
	r := p.ctOwner()
	s := &r.ct
	s.mu.Lock()
	delete(s.clients, p.net)
	if r == p {
		s.closed = true
		if s.timer != nil {
			s.timer.Stop()
		}
		if s.cancel != nil {
			s.cancel()
		}
	}
	s.mu.Unlock()
	if r == p {
		s.wg.Wait()
	}
}

// ClaimCTWarning shares one notice across regular, private and container windows.
func (p *Profile) ClaimCTWarning(now time.Time) bool {
	p.attachCT()
	s := &p.ctOwner().ct
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.warned || s.policy == nil || s.policy.Fresh(now) {
		return false
	}
	s.warned = true
	return true
}
