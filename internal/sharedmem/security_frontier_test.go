package sharedmem

import (
	"bytes"
	"fmt"
	"math"
	"testing"
)

// TestSharedMemoryAccessFrontier exercises the unsafe atomic backing store at
// every alignment and short final word, including unpublished reserved bytes.
func TestSharedMemoryAccessFrontier(t *testing.T) {
	for length := 0; length <= 17; length++ {
		for _, size := range []int{-1, 0, 1, 2, 3, 4, 7, 8, 16, math.MaxInt} {
			for _, off := range []int{math.MinInt, -8, -1, 0, 1, 2, 3, 4, 7, 8, 9, 15, 16, 17, math.MaxInt} {
				t.Run(fmt.Sprintf("len%d/size%d/off%d", length, size, off), func(t *testing.T) {
					b, err := New(length, 32, true)
					if err != nil {
						t.Fatal(err)
					}
					for i := range b.Bytes() {
						b.Bytes()[i] = 0x5a
					}
					before := bytes.Clone(b.Bytes())
					valid := (size == 1 || size == 2 || size == 4 || size == 8) && off >= 0 && off%size == 0 && off <= length-size
					if valid {
						b.Store(off, size, 0x33)
						if b.Load(off, size) != 0x33 {
							t.Fatal("valid access failed")
						}
						for i, v := range b.Bytes() {
							if (i < off || i >= off+size) && v != before[i] {
								t.Fatal("adjacent byte changed")
							}
						}
						return
					}
					b.Store(off, size, 1)
					if b.Load(off, size) != 0 || b.RMW(off, size, OpAdd, 1) != 0 || b.CompareExchange(off, size, 0, 1) != 0 {
						t.Fatal("invalid access returned data")
					}
					if !bytes.Equal(before, b.Bytes()) {
						t.Fatal("invalid access changed live bytes")
					}
					if !b.GrowTo(32) {
						t.Fatal("grow failed")
					}
					for _, v := range b.Bytes()[length:] {
						if v != 0 {
							t.Fatal("invalid access wrote reserved bytes")
						}
					}
				})
			}
		}
	}
}
