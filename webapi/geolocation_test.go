package webapi_test

import (
	"browser/platform/location"
	"browser/webapi"
	"browser/webapi/webapitest"
	"testing"
)

func TestGeolocation(t *testing.T) {
	e := secureEnv(t, "")
	check(t, e, "typeof navigator.geolocation", "object")
	e.Run(`var g=navigator.geolocation, errors=[]
 var id=g.watchPosition(()=>{},()=>errors.push("cancelled"))
 g.clearWatch(id)
 g.getCurrentPosition(()=>{},e=>errors.push(e instanceof GeolocationPositionError,e.code,e.PERMISSION_DENIED))
 errors.push("sync")`)
	e.RunTasks()
	check(t, e, "errors.join()", "sync,true,1,1", "g===navigator.geolocation", "true")
}

type geoHost struct {
	*webapitest.Host
	opts webapi.PositionOptions
	stop bool
}

func (h *geoHost) PermissionState(string) string { return "granted" }
func (h *geoHost) RequestLocation(opts webapi.PositionOptions, done func(location.Fix, int)) func() {
	h.opts = opts
	speed, heading := 0.0, 12.0
	h.PostTask("geolocation", func() {
		done(location.Fix{Latitude: 2, Longitude: 3, Accuracy: 4, Speed: &speed, Heading: &heading, Timestamp: 123}, 0)
	})
	return func() { h.stop = true }
}

func TestGeolocationPosition(t *testing.T) {
	h := &geoHost{}
	e := webapitest.New(t, "<p>x", webapitest.Options{URL: "https://site.test/", WrapHost: func(host *webapitest.Host) webapi.Host { h.Host = host; return h }})
	e.Run(`var g=navigator.geolocation,p,state;
 navigator.permissions.query({name:'geolocation'}).then(s=>state=s.state)
 var id=g.watchPosition(pos=>{p=pos;g.clearWatch(id)},null,{timeout:123,maximumAge:-1,enableHighAccuracy:true})`)
	e.RunTasks()
	check(t, e, "Number.isNaN(p.coords.heading)", "true", "state", "granted", "[p instanceof GeolocationPosition,p.coords instanceof GeolocationCoordinates,p.coords===p.coords].join()", "true,true,true",
		"p.toJSON().coords.latitude", "2", "p.coords.toJSON().heading===null", "true", "JSON.parse(JSON.stringify(p)).timestamp", "123")
	if !h.stop || !h.opts.Watch || !h.opts.HighAccuracy || h.opts.Timeout != 123 || h.opts.MaximumAge != 0 {
		t.Fatal(h.opts, h.stop)
	}
}
