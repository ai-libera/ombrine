package webapi_test

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestWSFullBufferCloses(t *testing.T) {
	srv := testDeflateServer(t, "", func(_ *http.Request, r *bufio.Reader, _ io.Writer) { io.Copy(io.Discard, r) })
	e := netEnv(t, srv.URL+"/", "")
	defer e.W.Close()
	e.W.SetNetBudgetLimitForTest(63)
	e.Run(fmt.Sprintf(`var result="",code=0,s=new WebSocket(%q);
 s.onopen=()=>{
 s.send("");
 s.send("abc");
 result=s.readyState+":"+s.bufferedAmount;
 };
 s.onclose=ev=>code=ev.code;`, "ws"+strings.TrimPrefix(srv.URL, "http")))
	if !e.WaitJS(5*time.Second, "code!==0") {
		t.Fatalf("no close: %s", e.ConsoleText())
	}
	e.Expect("result", "2:3")
	e.Expect("code", "1006")
}
