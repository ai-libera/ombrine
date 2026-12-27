package webapi_test

import (
	"runtime"
	"testing"
	"time"
)

func TestLongHiddenSoak(t *testing.T) {
	e := throttleEnv(t)
	e.W.SetHidden(true)
	e.Advance(time.Hour)
	e.Run("var ticks=0;setInterval(function(){ticks++},100)")
	var base uint64
	for day := 1; day <= 14; day++ {
		e.Advance(24 * time.Hour)
		if got := atoiJS(e, "ticks"); got != 1440*day {
			t.Fatalf("day %d: %d callbacks", day, got)
		}
		if day == 1 || day == 14 {
			runtime.GC()
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			t.Logf("day=%d heap=%d", day, m.HeapAlloc)
			if day == 1 {
				base = m.HeapAlloc
			} else if m.HeapAlloc > base+4<<20 {
				t.Error("timer heap growth")
			}
		}
	}
	runtime.KeepAlive(e)
}
