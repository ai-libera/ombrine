package ziplimit

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"testing"
)

func sample(name string, data []byte) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, _ := w.Create(name)
	_, _ = f.Write(data)
	_ = w.Close()
	return b.Bytes()
}

func TestLimits(t *testing.T) {
	for _, name := range []string{"../a.jpg", "/a.jpg", "a/../b", "c:/a", "x\\y", "."} {
		if _, err := Open(sample(name, nil)); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
	if _, err := Open(sample("bomb.png", make([]byte, 1<<20))); err == nil {
		t.Error("accepted excessive ratio")
	}
	b := sample("a.png", []byte("page"))
	for _, n := range []uint16{0, MaxEntries + 1} {
		binary.LittleEndian.PutUint16(b[len(b)-12:], n)
		if _, err := Open(b); err == nil {
			t.Errorf("accepted count %d", n)
		}
	}
}

func FuzzCBZ(f *testing.F) {
	f.Add(sample("book/1.png", []byte("page")))
	f.Add(sample("../escape", nil))
	f.Add([]byte("PK\x05\x06"))
	f.Fuzz(func(t *testing.T, b []byte) {
		files, err := Open(b)
		if err != nil {
			return
		}
		if len(files) > MaxEntries {
			t.Fatal("unbounded directory")
		}
		if len(files) > 0 {
			data, _ := Read(files[0])
			if len(data) > MaxEntry {
				t.Fatal("unbounded expansion")
			}
		}
	})
}
