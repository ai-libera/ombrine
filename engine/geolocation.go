package engine

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"math"
	"time"

	"browser/platform/location"
	"browser/profile"
	"browser/webapi"
)

const locationBlockKey = "blockLocation"

func (p *Page) locationBlocked() bool {
	return p.cfg.Profile != nil && string(p.cfg.Profile.Prefs().Extra(locationBlockKey)) == "true"
}

// A fixed grid per top origin prevents averaging independently jittered fixes.
// Size longitude cells from the rounded latitude so their width cannot
// reveal the original latitude.
func approximate(f location.Fix, salt []byte, top string) location.Fix {
	m := hmac.New(sha256.New, salt)
	m.Write([]byte("location\x00" + top))
	b := m.Sum(nil)
	snap := func(x, step float64, key []byte) float64 {
		offset := float64(binary.BigEndian.Uint32(key)) / 4294967296
		return (math.Round(x/step-offset) + offset) * step
	}
	lat := max(-90.0, min(90.0, snap(f.Latitude, 0.02, b)))
	cells := max(1.0, math.Round(18000*math.Cos(lat*math.Pi/180)))
	lon := snap(f.Longitude, 360/cells, b[4:])
	return location.Fix{Latitude: lat, Longitude: math.Mod(lon+540, 360) - 180, Accuracy: max(3000.0, f.Accuracy), Timestamp: f.Timestamp}
}

type geoRequest struct {
	opts     webapi.PositionOptions
	done     func(location.Fix, int)
	timer    *time.Timer
	received bool
}

type geoDocument struct {
	requests      map[*geoRequest]bool
	prompt        *permPrompt
	precise, high bool
	stop          func()
	epoch         uint64
	cached        location.Fix
}

// RequestLocation is called as a document task. Share one OS subscription
// across one-shot requests and watches, bounded across all frames of a tab.
func (h webHost) RequestLocation(opts webapi.PositionOptions, done func(location.Fix, int)) func() {
	ds := h.ds
	c := &ds.p.capt
	if ds.permState(featLocation) == "denied" || c.geoCount >= 32 {
		done(location.Fix{}, 1)
		return func() {}
	}
	trackPermPage(ds.p)
	g := &c.docPerm(ds).geo
	if g.requests == nil {
		g.requests = make(map[*geoRequest]bool)
	}
	r := &geoRequest{opts: opts, done: done}
	g.requests[r] = true
	c.geoCount++
	g.resume(ds)
	return func() { g.remove(ds, r); c.pump(ds.p) }
}

func (g *geoDocument) remove(ds *docState, r *geoRequest) {
	if !g.requests[r] {
		return
	}
	delete(g.requests, r)
	ds.p.capt.geoCount--
	if r.timer != nil {
		r.timer.Stop()
	}
	if len(g.requests) == 0 {
		g.pause(ds)
		return
	}
	// A remaining low-accuracy watch should not keep GPS running.
	if r.opts.HighAccuracy && g.high && g.stop != nil {
		for other := range g.requests {
			if other.opts.HighAccuracy {
				return
			}
		}
		ds.post("geolocation", func() {
			if g.stop != nil && g.high && ds.current() {
				g.pause(ds)
				g.resume(ds)
			}
		})
	}
}

func (g *geoDocument) drop(ds *docState) {
	for r := range g.requests {
		g.remove(ds, r)
	}
	g.cached = location.Fix{}
}

func (g *geoDocument) pause(ds *docState) {
	c := &ds.p.capt
	if pp := g.prompt; pp != nil {
		g.prompt = nil
		pp.withdraw()
		if c.prompt == pp {
			c.prompt = nil
		}
	}
	g.epoch++
	for r := range g.requests {
		if r.timer != nil {
			r.timer.Stop()
			r.timer = nil
		}
	}
	if g.stop != nil {
		g.stop()
		g.stop = nil
		ds.p.locationIndicator()
	}
}

func (p *Page) locationIndicator() {
	c := &p.capt
	top := ""
	for d, dp := range c.docs {
		if dp.geo.stop != nil {
			top = d.topOrigin()
			break
		}
	}
	c.mu.Lock()
	c.locationTop = top
	c.mu.Unlock()
	c.notify(p)
}

// Hide invalidates outstanding callbacks, including a queued OS fix.
// Keep watches to resume when the tab becomes visible again.
func (g *geoDocument) visibility(ds *docState, visible bool) {
	if !visible {
		g.pause(ds)
	} else {
		g.resume(ds)
	}
}

func (g *geoDocument) fail(ds *docState, code int) {
	g.cached = location.Fix{}
	for r := range g.requests {
		g.remove(ds, r)
		if ds.current() {
			ds.post("geolocation", func() {
				if ds.current() {
					r.done(location.Fix{}, code)
				}
			})
		}
	}
}

func (p *Page) stopLocation(top string) {
	for ds, dp := range p.capt.docs {
		if top == "" || ds.topOrigin() == top {
			dp.granted[featLocation] = false
			dp.geo.fail(ds, 1)
		}
	}
	p.capt.pump(p)
}

func (ds *docState) locationPrecise() bool {
	rec := readPermData(ds.p.prefStore()).Origins[ds.topOrigin()]
	if rec.Location == profile.ToggleAllow {
		return rec.Precise
	}
	dp := ds.p.capt.docs[ds.top()]
	return dp != nil && dp.granted[featLocation] && dp.locationPrecise
}

func (g *geoDocument) resume(ds *docState) {
	p := ds.p
	if len(g.requests) == 0 || p.hidden || g.prompt != nil {
		return
	}
	c := &p.capt
	switch ds.permState(featLocation) {
	case "denied":
		g.fail(ds, 1)
		return
	case "prompt":
		if len(c.queue) >= maxQueuedPrompts {
			g.fail(ds, 1)
			return
		}
		pp := &permPrompt{ds: ds, cancel: make(chan struct{})}
		pp.kinds[featLocation] = true
		g.prompt = pp
		c.queue = append(c.queue, pp)
		c.pump(p)
		return
	}
	precise := ds.locationPrecise()
	if precise != g.precise {
		g.pause(ds)
		g.cached = location.Fix{}
	}
	g.precise = precise
	high := false
	for r := range g.requests {
		if !r.received && r.opts.MaximumAge > 0 && g.cached.Timestamp > 0 && g.high == r.opts.HighAccuracy {
			age := time.Now().UnixMilli() - g.cached.Timestamp
			if age >= 0 && age <= int64(r.opts.MaximumAge) {
				g.send(ds, r, g.cached, 0)
				if !g.requests[r] {
					continue
				}
			}
		}
		if !r.received && r.opts.Timeout == 0 {
			g.send(ds, r, location.Fix{}, 3)
			if !g.requests[r] {
				continue
			}
		}
		high = high || r.opts.HighAccuracy
	}
	if len(g.requests) == 0 {
		return
	}
	if g.stop != nil && high && !g.high {
		g.pause(ds)
	}
	if g.stop == nil {
		if p.cfg.Location == nil {
			g.fail(ds, 2)
			return
		}
		g.high = high
		g.cached = location.Fix{}
		g.epoch++
		epoch := g.epoch
		g.stop = p.cfg.Location.StartLocation(precise, precise && high, func(f location.Fix, code int) {
			ds.post("geolocation", func() {
				if g.epoch != epoch || !ds.current() || p.hidden {
					return
				}
				if ds.permState(featLocation) != "granted" || precise && !ds.locationPrecise() {
					g.fail(ds, 1)
					return
				}
				if code != 0 || !f.Valid() {
					if code != 1 {
						code = 2
					}
					g.fail(ds, code)
					return
				}
				if !precise {
					// Never rotate on each fix if the store cannot save its first salt.
					salt := deviceSalt(p.prefStore())
					saved, _ := base64.StdEncoding.DecodeString(readPermData(p.prefStore()).Salt)
					if len(salt) != 32 || !bytes.Equal(saved, salt) {
						g.fail(ds, 2)
						return
					}
					f = approximate(f, salt, ds.topOrigin())
				}
				g.cached = f
				for r := range g.requests {
					g.send(ds, r, f, 0)
				}
			})
		})
		if g.stop == nil {
			g.fail(ds, 2)
			return
		}
		p.locationIndicator()
	}
	for r := range g.requests {
		if r.received || r.timer != nil || r.opts.Timeout == math.MaxUint32 {
			continue
		}
		epoch := g.epoch
		r.timer = time.AfterFunc(time.Duration(r.opts.Timeout)*time.Millisecond, func() {
			ds.post("geolocation", func() {
				if epoch == g.epoch && !r.received && g.requests[r] {
					g.send(ds, r, location.Fix{}, 3)
				}
			})
		})
	}
}

func (g *geoDocument) send(ds *docState, r *geoRequest, f location.Fix, code int) {
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	r.received = true
	precise := g.precise
	if !r.opts.Watch {
		g.remove(ds, r)
	}
	ds.post("geolocation", func() {
		if !ds.current() || r.opts.Watch && !g.requests[r] {
			return
		}
		if ds.permState(featLocation) != "granted" || precise && !ds.locationPrecise() {
			g.remove(ds, r)
			r.done(location.Fix{}, 1)
			return
		}
		if ds.p.hidden {
			if !r.opts.Watch {
				if ds.p.capt.geoCount >= 32 {
					r.done(location.Fix{}, 2)
					return
				}
				r.received = false
				g.requests[r] = true
				ds.p.capt.geoCount++
			}
			return
		}
		r.done(f, code)
	})
}

func (c *pageCapture) showLocation(p *Page, pp *permPrompt) {
	if pp.over {
		return
	}
	ds := pp.ds
	g := &c.docPerm(ds).geo
	if ds.permState(featLocation) != "prompt" {
		pp.withdraw()
		g.prompt = nil
		g.resume(ds)
		return
	}
	dp := c.docPerm(ds.top())
	if dp.needGesture && !ds.hasTransientActivation() || dp.rateLimited(permNow()) {
		g.fail(ds, 1)
		return
	}
	c.prompt = pp
	c.nextID++
	c.present(p, pp, PermissionRequest{ID: c.nextID, Location: true, CanRemember: !p.cfg.Profile.Private(), Origin: ds.org.Serialize(), TopOrigin: ds.topOrigin(), Cancel: pp.cancel})
}

func (c *pageCapture) locationDecision(p *Page, pp *permPrompt, d PermissionDecision) {
	ds := pp.ds
	g := &c.docPerm(ds).geo
	g.prompt = nil
	if ds.permState(featLocation) != "prompt" || p.hidden {
		g.resume(ds)
		return
	}
	dp := c.docPerm(ds.top())
	ps, top := p.prefStore(), ds.topOrigin()
	if d.Dismissed {
		recordDismissal(ps, top, PermissionLocation)
	} else {
		clearDismissals(ps, top, PermissionLocation)
		if d.Remember && pp.req.CanRemember {
			v := profile.ToggleBlock
			if d.Allow {
				v = profile.ToggleAllow
			}
			_ = SetLocationPermission(ps, top, v, d.Precise)
		} else if d.Allow {
			dp.granted[featLocation] = true
			dp.locationPrecise = d.Precise
		}
	}
	if !d.Allow || ds.permState(featLocation) != "granted" {
		dp.needGesture = true
		g.fail(ds, 1)
	} else {
		g.resume(ds)
	}
	c.permNotify(p)
}

func setLocationBlock(ps *profile.PrefStore, on bool) error {
	value := "false"
	if on {
		value = "true"
	}
	if err := ps.SetExtra(locationBlockKey, []byte(value)); err != nil {
		return err
	}
	permPages.mu.Lock()
	defer permPages.mu.Unlock()
	for p := range permPages.m {
		if p.cfg.Profile != nil && (p.cfg.Profile.Prefs() == ps || (p.cfg.Profile.RegularProfile() != nil && p.cfg.Profile.RegularProfile().Prefs() == ps)) {
			p.post("permission", func() {
				if on {
					p.stopLocation("")
				}
				p.capt.permNotify(p)
			})
		}
	}
	return nil
}

// SetLocationPermission updates both parts of the site choice atomically.
func SetLocationPermission(ps *profile.PrefStore, origin string, v profile.Toggle, precise bool) error {
	return setMediaPermission(ps, origin, PermissionLocation, v, precise)
}
