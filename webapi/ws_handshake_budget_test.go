package webapi_test

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestWSOfferBudget(t *testing.T) {
	for _, tc := range []struct {
		limit int64
		offer bool
	}{{1024, false}, {4 << 20, true}} {
		offered := make(chan bool, 1)
		srv := testDeflateServer(t, "", func(r *http.Request, br *bufio.Reader, _ io.Writer) {
			offered <- strings.Contains(r.Header.Get("Sec-WebSocket-Extensions"), "permessage-deflate")
			io.Copy(io.Discard, br)
		})
		e := netEnv(t, srv.URL+"/", "")
		defer e.W.Close()
		e.W.SetNetBudgetLimitForTest(tc.limit)
		e.Run(fmt.Sprintf(`var s=new WebSocket(%q)`, "ws"+strings.TrimPrefix(srv.URL, "http")))
		if !e.WaitJS(5*time.Second, `s.readyState===1`) {
			t.Fatal("uncompressed handshake failed")
		}
		if got := <-offered; got != tc.offer {
			t.Errorf("limit=%d offer=%v", tc.limit, got)
		}
		if held, _, _, _, _ := e.W.NetBudgetUsageForTest(); held != 0 {
			t.Fatalf("unnegotiated state held: %d", held)
		}
		e.Run(`s.close()`)
	}
}

func TestWSCodecRelease(t *testing.T) {
	for _, accept := range []bool{false, true} {
		ext := "permessage-deflate"
		if !accept {
			ext = "unsupported"
		}
		srv := testDeflateServer(t, ext, func(_ *http.Request, br *bufio.Reader, w io.Writer) {
			if !accept {
				return
			}
			first, err := readClientFrame(br)
			if err != nil {
				return
			}
			second, err := readClientFrame(br)
			if err != nil {
				return
			}
			// Under pressure the client starts each message with empty history.
			if !first.rsv1 || !second.rsv1 || !bytes.Equal(first.payload, second.payload) {
				return
			}
			writeServerFrame(w, true, false, 8, []byte{3, 232})
			readClientFrame(br)
		})
		e := netEnv(t, srv.URL+"/", "")
		defer e.W.Close()
		e.W.SetNetBudgetLimitForTest(4 << 20)
		e.Run(fmt.Sprintf(`var code=0,s=new WebSocket(%q);
 s.onopen=()=>{const text="abcdef0123456789".repeat(100);s.send(text);s.send(text)};
 s.onclose=ev=>code=ev.code`, "ws"+strings.TrimPrefix(srv.URL, "http")))
		if !e.WaitJS(5*time.Second, `code!==0`) {
			t.Fatal("no close")
		}
		if accept {
			e.Expect("code", "1000")
		} else {
			e.Expect("code", "1006")
		}
		if !e.Wait(5*time.Second, func() bool {
			held, _, _, _, ws := e.W.NetBudgetUsageForTest()
			return held == 0 && ws == 0
		}) {
			t.Fatal("codec or connection reservation leaked")
		}
	}
}
