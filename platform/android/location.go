//go:build linux || ios

package android

import (
	"math"
	"sync"

	"browser/platform/location"
)

const (
	gLocation       = 120
	sPosition       = 26
	sLocationError  = 27
	locationVersion = 1
)

type locationStreams struct {
	mu     sync.Mutex
	next   uint32
	closed bool
	active map[uint32]func(location.Fix, int)
}

func (w *Window) StartLocation(precise, high bool, report func(location.Fix, int)) func() {
	s := &w.locations
	s.mu.Lock()
	if s.closed || s.next == math.MaxUint32 || len(s.active) >= 8 {
		s.mu.Unlock()
		return nil
	}
	s.next++
	id := s.next
	if s.active == nil {
		s.active = make(map[uint32]func(location.Fix, int))
	}
	s.active[id] = report
	s.mu.Unlock()
	if !w.c.send(gLocation, new(enc).u32(locationVersion).u32(id).bool(precise).bool(high && precise).b) {
		s.take(id, true)
		return nil
	}
	return func() {
		if s.take(id, true) != nil {
			w.c.send(gLocation, new(enc).u32(locationVersion).u32(id).b)
		}
	}
}

func (s *locationStreams) take(id uint32, end bool) func(location.Fix, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cb := s.active[id]
	if end {
		delete(s.active, id)
	}
	return cb
}

func (s *locationStreams) close() {
	s.mu.Lock()
	s.closed = true
	streams := s.active
	s.active = nil
	s.mu.Unlock()
	for _, cb := range streams {
		cb(location.Fix{}, 2)
	}
}

func (s *locationStreams) receive(kind uint32, b []byte) {
	d := newDec(b)
	if d.u32() != locationVersion {
		return
	}
	id := d.u32()
	if kind == sLocationError {
		code := d.u32()
		if len(b) == 12 && (code == 1 || code == 2) {
			if cb := s.take(id, true); cb != nil {
				cb(location.Fix{}, int(code))
			}
		}
		return
	}
	if kind != sPosition || len(b) != 72 {
		return
	}
	number := func() float64 { return math.Float64frombits(d.u64()) }
	optional := func() *float64 {
		v := number()
		if math.IsNaN(v) {
			return nil
		}
		return &v
	}
	f := location.Fix{Timestamp: int64(d.u64()), Latitude: number(), Longitude: number(), Accuracy: number(), Altitude: optional(), AltitudeAccuracy: optional(), Heading: optional(), Speed: optional()}
	if cb := s.take(id, false); cb != nil && f.Valid() {
		cb(f, 0)
	}
}
