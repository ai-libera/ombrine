package webapi_test

import (
	"fmt"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWSCompressorRetention(t *testing.T) {
	srv := rawWSServer(t, func(c io.ReadWriter, key string) {
		fmt.Fprintf(c, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\nSec-WebSocket-Extensions: permessage-deflate\r\n\r\n", wsAccept(key))
		io.Copy(io.Discard, c)
	})
	e := netEnv(t, srv.URL+"/", "")
	defer e.W.Close()
	runtime.GC()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	e.Run(fmt.Sprintf(`var sockets=[],opened=0; for(let i=0;i<30;i++){
 const s=new WebSocket(%q); sockets.push(s);
 s.onopen=()=>{s.send("x");opened++}
 }`, "ws"+strings.TrimPrefix(srv.URL, "http")))
	if !e.WaitJS(15*time.Second, `opened===30 && sockets.every(s=>s.readyState===1 && s.bufferedAmount===0 && s.extensions!=="")`) {
		t.Fatalf("open sockets: %s", e.String("String(opened)"))
	}
	runtime.GC()
	runtime.ReadMemStats(&b)
	held, _, _, _, _ := e.W.NetBudgetUsageForTest()
	t.Logf("30 compressed connections: heap delta=%d held=%d", int64(b.HeapAlloc)-int64(a.HeapAlloc), held)
	if held < 30<<20 {
		t.Errorf("compressor state undercharged")
	}
	e.W.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		held, _, _, _, open := e.W.NetBudgetUsageForTest()
		if open == 0 && held == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after abort: open=%d held=%d", open, held)
		}
		time.Sleep(time.Millisecond)
	}
}
