package webapi

import (
	"testing"
	"time"
)

func TestWSReceiveAllowance(t *testing.T) {
	var b wsWork
	now := time.Now()
	for i := 0; i < 10; i++ {
		if !b.take(now, 10) {
			t.Fatal(i)
		}
	}
	if b.take(now, 10) {
		t.Fatal("unbounded work")
	}
	if !b.take(now.Add(time.Second), 10) {
		t.Fatal("no replenishment")
	}
}
func TestWSReceiveCloseValidation(t *testing.T) {
	for _, code := range []int{999, 1004, 1005, 1006, 1015, 2000, 5000} {
		if wsValidClose(code, nil) {
			t.Fatal(code)
		}
	}
	if wsValidClose(1000, []byte{255}) {
		t.Fatal("invalid text")
	}
	if !wsValidClose(1000, []byte("bye")) {
		t.Fatal("valid close")
	}
}
