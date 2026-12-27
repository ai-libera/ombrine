package webapi

import (
	"math"

	"browser/js"
	"browser/platform/location"
)

type PositionOptions struct {
	HighAccuracy, Watch bool
	Timeout, MaximumAge uint32
}

// LocationHost delivers fixes on the document loop after permission checks.
type LocationHost interface {
	PermissionState(string) string
	RequestLocation(PositionOptions, func(location.Fix, int)) func()
}

type geoFields map[string]js.Value

var geoCoordKeys = []string{"latitude", "longitude", "altitude", "accuracy", "altitudeAccuracy", "heading", "speed"}

func (w *Window) installGeolocation() {
	nav := w.Class("Navigator")
	if w.wk != nil || w.doc == nil || nav == nil {
		return
	}
	geo := w.DefineClass("Geolocation", "", nil, 0)
	obj := w.rt.NewHostObject(geo.JS, struct{}{}).Value()
	nav.Getter("geolocation", func(*Call) js.Value { return obj })
	define := func(name string, keys ...string) *Class {
		cl := w.DefineClass(name, "", nil, 0)
		for _, k := range keys {
			cl.Getter(k, func(c *Call) js.Value { return HostAs[geoFields](c)[k] })
		}
		if name != "GeolocationPositionError" {
			cl.Method("toJSON", 0, func(c *Call) js.Value { return w.geoJSON(HostAs[geoFields](c), keys) })
		}
		return cl
	}
	coords := define("GeolocationCoordinates", geoCoordKeys...)
	pos := define("GeolocationPosition", "coords", "timestamp")
	errClass := define("GeolocationPositionError", "code", "message")
	errClass.Const("PERMISSION_DENIED", 1).Const("POSITION_UNAVAILABLE", 2).Const("TIMEOUT", 3)
	next := 0
	pending := map[int]func(){}
	watches := map[int]bool{}
	for _, method := range []string{"getCurrentPosition", "watchPosition"} {
		geo.Method(method, 1, func(c *Call) js.Value {
			c.Need(1)
			success, fail := c.Func(0), c.Func(1)
			if success == nil {
				c.TypeError("parameter 1 is not of type 'Function'.")
			}
			opts := PositionOptions{Timeout: math.MaxUint32, Watch: method == "watchPosition"}
			if !c.Arg(2).IsNullish() {
				o := c.Obj(2)
				if o == nil {
					c.TypeError("Expected PositionOptions.")
				}
				opts.HighAccuracy = w.toBool(c.Get(o, "enableHighAccuracy"))
				read := func(key string, def uint32) uint32 {
					v := c.Get(o, key)
					if v.IsUndefined() {
						return def
					}
					x := w.toNum(v)
					if !(x > 0) {
						return 0
					}
					return uint32(math.RoundToEven(min(x, math.MaxUint32)))
				}
				opts.MaximumAge = read("maximumAge", 0)
				opts.Timeout = read("timeout", opts.Timeout)
			}
			if len(pending) >= 64 || next == math.MaxInt32 {
				c.DOMError("QuotaExceededError", "Too many location requests.")
			}
			next++
			id := next
			pending[id] = nil
			if opts.Watch {
				watches[id] = true
			}
			deliver := func(f location.Fix, code int) {
				if _, ok := pending[id]; !ok {
					return
				}
				if !opts.Watch || code != 0 && code != 3 {
					delete(pending, id)
					delete(watches, id)
				}
				if code != 0 {
					messages := [...]string{"", "Permission denied", "Position unavailable", "Timeout expired"}
					if code < 1 || code > 3 {
						code = 2
					}
					w.callCallback(fail, w.rt.NewHostObject(errClass.JS, geoFields{"code": Num(float64(code)), "message": Str(messages[code])}).Value())
					return
				}
				opt := func(v *float64) js.Value {
					if v == nil {
						return js.Null
					}
					return Num(*v)
				}
				if f.Speed != nil && *f.Speed == 0 {
					heading := math.NaN()
					f.Heading = &heading
				}
				fields := geoFields{"latitude": Num(f.Latitude), "longitude": Num(f.Longitude), "accuracy": Num(f.Accuracy), "altitude": opt(f.Altitude), "altitudeAccuracy": opt(f.AltitudeAccuracy), "heading": opt(f.Heading), "speed": opt(f.Speed)}
				co := w.rt.NewHostObject(coords.JS, fields).Value()
				w.callCallback(success, w.rt.NewHostObject(pos.JS, geoFields{"coords": co, "timestamp": Num(float64(f.Timestamp))}).Value())
			}
			w.host.PostTask("geolocation", func() {
				if _, ok := pending[id]; !ok {
					return
				}
				h, ok := w.host.(LocationHost)
				if !ok || !w.secureContext() {
					deliver(location.Fix{}, 1)
					return
				}
				stop := h.RequestLocation(opts, deliver)
				if _, ok := pending[id]; ok {
					pending[id] = stop
				}
			})
			if opts.Watch {
				return Num(float64(id))
			}
			return js.Undefined
		})
	}
	geo.Method("clearWatch", 1, func(c *Call) js.Value {
		c.Need(1)
		id := c.Long(0)
		if !watches[id] {
			return js.Undefined
		}
		if stop := pending[id]; stop != nil {
			stop()
		}
		delete(pending, id)
		delete(watches, id)
		return js.Undefined
	})
}

func (w *Window) geoJSON(fields geoFields, keys []string) js.Value {
	o := w.rt.NewObject()
	for _, k := range keys {
		v := fields[k]
		if k == "heading" && v.IsNumber() && math.IsNaN(v.Float()) {
			v = js.Null
		}
		if k == "coords" {
			fields, _ := v.Object().Host().(geoFields)
			v = w.geoJSON(fields, geoCoordKeys)
		}
		o.DefineDataProperty(k, v, true, true, true)
	}
	return o.Value()
}
