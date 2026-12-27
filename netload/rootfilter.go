package netload

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"runtime"
	"slices"
)

var ErrRootDisabled = errors.New("certificate root disabled")

type rootFilter struct {
	all bool
	ids map[string]bool
}

func RootID(c *x509.Certificate) string { return fmt.Sprintf("%x", sha256Of(c)) }

// SetRootFilter subtracts from ordinary verification. With all set, ids
// are the only roots still eligible, including after a store update.
func (s *NetworkState) SetRootFilter(all bool, ids []string) {
	f := &rootFilter{all: all, ids: make(map[string]bool)}
	for _, id := range ids {
		f.ids[id] = true
	}
	if !all && len(ids) == 0 {
		f = nil
	}
	if s.filter.Swap(f) == nil && f == nil {
		return
	}
	s.TLS.Clear()
	s.CloseConnections()
	if s == DefaultNetworkState() {
		androidDNS.reset()
		liveStates.mu.Lock()
		states := append(liveStates.list[:0:0], liveStates.list...)
		liveStates.mu.Unlock()
		for _, w := range states {
			if other := w.Value(); other != nil && other != s && other.followDefault {
				other.CloseConnections()
			}
		}
	}
}

func (s *NetworkState) rootPolicy() *rootFilter {
	if s == nil || s.followDefault {
		s = DefaultNetworkState()
	}
	if s == nil {
		return nil
	}
	return s.filter.Load()
}

func (f *rootFilter) allowed(ch []*x509.Certificate) bool {
	return len(ch) > 0 && (f == nil || f.ids[RootID(ch[len(ch)-1])] == f.all)
}

func (s *NetworkState) CheckRoots(cs tls.ConnectionState) error {
	if runtime.GOOS == "ios" && s != nil {
		s.trust.mu.Lock()
		for _, ch := range cs.VerifiedChains {
			if len(ch) > 0 {
				s.observed.add(ch[len(ch)-1].Raw)
			}
		}
		s.trust.mu.Unlock()
	}
	f := s.rootPolicy()
	if f == nil {
		return nil
	}
	for _, ch := range cs.VerifiedChains {
		if f.allowed(ch) {
			return nil
		}
	}
	return &TLSError{ErrRootDisabled}
}

type CertificateChain []*x509.Certificate

func (s *NetworkState) responseChain(req *Request, cs *tls.ConnectionState) CertificateChain {
	if cs == nil || !req.Dest.isNavigation() {
		return nil
	}
	f := s.rootPolicy()
	for _, ch := range cs.VerifiedChains {
		if f.allowed(ch) && len(ch) <= 16 {
			total := 0
			for _, c := range ch {
				total += len(c.Raw)
			}
			if total <= 256<<10 {
				return slices.Clone(ch)
			}
		}
	}
	return nil
}

func (s *NetworkState) ObservedRoots() []*x509.Certificate {
	if s == nil {
		return nil
	}
	s.trust.mu.Lock()
	defer s.trust.mu.Unlock()
	return slices.Clone(s.observed.certs)
}
