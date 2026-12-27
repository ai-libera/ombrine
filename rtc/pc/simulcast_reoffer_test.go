package pc_test

import (
	"strings"
	"testing"
	"time"

	"browser/internal/rtctest/fake"
	"browser/media/mstream"
	"browser/rtc/pc"
)

func TestSimulcastRemoteReoffer(t *testing.T) {
	for _, tc := range []struct {
		name, recv, send string
	}{
		{"plain", "", ""},
		{"unmatched", "x;y", ""},
		{"subset", "h", "h"},
		{"alternatives", "x,h,f", "h"},
		{"missing extension", "q;h", ""},
		{"undeclared", "q;h", "h"},
		{"duplicate", "h;h", "h"},
		{"all paused", "~q;~h", "~q;~h"},
		{"same layers", "~q;h;f", "~q;h;f"},
		{"paused", "~q;h", "~q;h"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupFake()
			a, b, w := newPeers(t, probeFake)
			vs := fake.NewVideoSource(w.clk, 320, 240, 30)
			_, err := a.AddTransceiver(mstream.Video, mstream.NewTrack(vs), pc.TransceiverInit{
				Direction: "sendonly",
				SendEncodings: []pc.Encoding{
					{RID: "q", Active: true}, {RID: "h", Active: true}, {RID: "f", Active: true},
				},
			})
			must(t, err)
			// Model an SFU accepting all three layers, then originating an offer.
			withRecv := func(s, list string) string {
				if list == "" {
					return s
				}
				lines := ""
				for _, id := range strings.Split(strings.ReplaceAll(list, ",", ";"), ";") {
					lines += "a=rid:" + strings.TrimPrefix(id, "~") + " recv\r\n"
				}
				return strings.Replace(s, "a=rtcp-mux\r\n", "a=rtcp-mux\r\n"+lines+"a=simulcast:recv "+list+"\r\n", 1)
			}
			o := offer(t, a)
			must(t, setLocal(a, "offer", o))
			must(t, setRemote(b, "offer", o))
			ans := answer(t, b)
			must(t, setLocal(b, "answer", ans))
			must(t, setRemote(a, "answer", withRecv(ans, "q;h;f")))

			o = withRecv(offer(t, b), tc.recv)
			switch tc.name {
			case "missing extension":
				var lines []string
				for _, line := range strings.Split(o, "\r\n") {
					if !strings.Contains(line, "sdes:rtp-stream-id") {
						lines = append(lines, line)
					}
				}
				o = strings.Join(lines, "\r\n")
			case "undeclared":
				o = strings.Replace(o, "a=rid:q recv\r\n", "", 1)
			case "duplicate":
				o = strings.Replace(o, "a=rid:h recv\r\n", "", 1)
			}
			must(t, setLocal(b, "offer", o))
			must(t, setRemote(a, "offer", o))
			ans = answer(t, a)
			m := parse(t, ans).Media[0]
			if tc.send == "" {
				if m.Has("simulcast") || len(m.RIDs()) != 0 || len(m.SSRCs()) == 0 {
					t.Error("plain reoffer needs an SSRC answer without simulcast")
				}
			} else if !strings.Contains(ans, "a=simulcast:send "+tc.send+"\r\n") || len(m.RIDs()) != len(strings.Split(tc.send, ";")) {
				t.Errorf("answer RIDs %v, want send %s", m.RIDs(), tc.send)
			}
			must(t, setLocal(a, "answer", ans))
			must(t, setRemote(b, "answer", ans))
			vs.Start()
			for i := 0; i < 100; i++ {
				w.clk.Advance(10 * time.Millisecond)
			}
			stats := outboundByRID(t, a.PeerConnection)
			if tc.send == "" {
				if len(stats) != 1 || stats[""] == nil {
					t.Error("expected one plain stream")
				}
				return
			}
			if len(stats) != len(m.RIDs()) {
				t.Errorf("got %d streams, want %d", len(stats), len(m.RIDs()))
			}
			for _, rid := range strings.Split(tc.send, ";") {
				id := strings.TrimPrefix(rid, "~")
				st := stats[id]
				if st["encodingIndex"] != strings.Index("qhf", id) || st["active"] != (rid == id) {
					t.Errorf("%s index %v, active %v", rid, st["encodingIndex"], st["active"])
				}
			}
		})
	}
}
