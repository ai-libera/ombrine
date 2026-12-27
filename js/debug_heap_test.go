package js

import "testing"

func TestDebugHeap(t *testing.T) {
	rt := New()
	if _, err := rt.RunScript("x", "var data=Array.from({length:50},()=>[1,2,3]);"); err != nil {
		t.Fatal(err)
	}
	before := rt.MemoryUsage()
	h := rt.DebugHeap()
	if h.Objects < h.Arrays || h.Arrays < 51 || h.Bytes <= 0 || before != rt.MemoryUsage() {
		t.Fatal(h)
	}
}
