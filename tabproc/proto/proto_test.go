package proto

import (
	"image"
	"net/http"
	"net/url"
	"reflect"
	"testing"

	"browser/netload"
	"browser/platform"
	"browser/tabproc/broker"
	"browser/tabproc/frames"
)

const shm = 64 << 20

func TestRoundTrips(t *testing.T) {
	l, err := frames.Plan(shm, 640, 480)
	if err != nil {
		t.Fatal(err)
	}
	in := Init{W: 640, H: 480, DPR: 2, Scripting: true, Layout: l}
	if got, err := DecodeInit(in.Encode(), shm); err != nil || got != in {
		t.Fatalf("init: %+v %v", got, err)
	}
	if _, err := DecodeInit(in.Encode(), 1<<20); err == nil {
		t.Fatal("layout beyond the shared memory accepted")
	}
	rs := Resize{W: 640, H: 480, Layout: l}
	if got, err := DecodeResize(rs.Encode(), shm); err != nil || got != rs {
		t.Fatalf("resize: %+v %v", got, err)
	}
	nv := Navigate{URL: "https://example.com/a", Token: 7}
	if got, err := DecodeNavigate(nv.Encode()); err != nil || got != nv {
		t.Fatalf("navigate: %+v %v", got, err)
	}
	st := State{Title: "T", URL: "https://example.com/", Loading: true}
	if got, seq, err := DecodeState(EncodeState(st, 9)); err != nil || got != st || seq != 9 {
		t.Fatalf("state: %+v %d %v", got, seq, err)
	}
	a := frames.Announce{Slot: 1, Gen: 3, Damage: image.Rect(1, 2, 30, 40)}
	if e, got, err := DecodeFrame(EncodeFrame(2, a)); err != nil || e != 2 || got != a {
		t.Fatalf("frame: %d %+v %v", e, got, err)
	}
	for _, ev := range []platform.Event{
		platform.MouseEvent{X: 10, Y: 20, Button: 2, Buttons: 2, Mods: 1, Kind: platform.MouseDown},
		platform.WheelEvent{X: 1, Y: 2, DX: 0.5, DY: -3, DeltaMode: platform.DeltaLine, Precise: true, Phase: platform.WheelPhaseChanged},
		platform.KeyEvent{Key: "é", Code: "KeyE", Text: "é", Down: true},
	} {
		if got, err := DecodeInput(EncodeInput(ev)); err != nil || !reflect.DeepEqual(got, ev) {
			t.Fatalf("input %T: %+v %v", ev, got, err)
		}
	}
	if EncodeInput(platform.ResizeEvent{W: 1, H: 1}) != nil {
		t.Fatal("resize event encoded as input")
	}
	q := broker.NetRequest{Client: 4, URL: "https://example.com/x", Method: "POST", Header: http.Header{"X-A": {"1", "2"}},
		Body: []byte("b"), Dest: netload.DestStyle, Mode: "no-cors", Credentials: "include", FrameParent: 0}
	if got, err := DecodeRequest(EncodeRequest(q)); err != nil || !reflect.DeepEqual(got, q) {
		t.Fatalf("request: %+v %v", got, err)
	}
	u, _ := url.Parse("https://example.com/final")
	resp := &netload.Response{Client: 5, URL: u, URLList: []*url.URL{u}, Status: 200, StatusText: "OK",
		Header: http.Header{"Content-Type": {"text/html"}}, ContentType: "text/html", Body: []byte("<p>")}
	got, complete, err := DecodeHead(EncodeHead(resp, false))
	if err != nil || complete || got.Status != 200 || got.URL.String() != u.String() || string(got.Body) != "<p>" || got.Client != 5 {
		t.Fatalf("head: %+v %v %v", got, complete, err)
	}
	if got, complete, err := DecodeHead(EncodeHead(resp, true)); err != nil || !complete || len(got.Body) != 0 {
		t.Fatalf("complete head: %+v %v", got, err)
	}
}

func TestStateClipsUTF8(t *testing.T) {
	long := ""
	for len(long) < maxTitle+10 {
		long += "é"
	}
	got, _, err := DecodeState(EncodeState(State{Title: long}, 1))
	if err != nil || len(got.Title) > maxTitle || !utf8Valid(got.Title) {
		t.Fatalf("title %d bytes, %v", len(got.Title), err)
	}
}

func utf8Valid(s string) bool {
	for _, r := range s {
		if r == 0xFFFD {
			return false
		}
	}
	return true
}

// Decoders never panic and never accept trailing or truncated input.
func FuzzDecoders(f *testing.F) {
	l, _ := frames.Plan(shm, 64, 64)
	f.Add(Init{W: 64, H: 64, DPR: 1, Layout: l}.Encode())
	f.Add(EncodeInput(platform.KeyEvent{Key: "a"}))
	f.Add(EncodeRequest(broker.NetRequest{URL: "https://a/", Mode: "cors", Credentials: "omit"}))
	u, _ := url.Parse("https://a/")
	f.Add(EncodeHead(&netload.Response{URL: u, Status: 200}, false))
	f.Fuzz(func(t *testing.T, b []byte) {
		DecodeInit(b, shm)
		DecodeResize(b, shm)
		DecodeNavigate(b)
		DecodeFrameAck(b)
		DecodeState(b)
		DecodeFrame(b)
		DecodeInput(b)
		DecodeRequest(b)
		DecodeHead(b)
	})
}
