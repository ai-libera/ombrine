//go:build linux

package frames

import (
	"os"
	"syscall"
	"testing"
)

func TestReleaseMapping(t *testing.T) {
	f, e := os.CreateTemp(t.TempDir(), "mapping")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	l, _ := Plan(1<<20, 32, 32)
	if e = f.Truncate(1 << 20); e != nil {
		t.Fatal(e)
	}
	b, e := syscall.Mmap(int(f.Fd()), 0, 1<<20, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if e != nil {
		t.Fatal(e)
	}
	defer syscall.Munmap(b)
	b[0] = 42
	p := NewProducer(b, l)
	p.Release()
	if b[0] != 0 {
		t.Fatal("pages not removed")
	}
	b[0] = 1
	if b[0] != 1 {
		t.Fatal("mapping unusable")
	}
}
