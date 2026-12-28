package frames

import (
	"browser/tabproc/wire"
	"bytes"
	"image"
	"testing"
)

func FuzzDecodeLayout(f *testing.F) {
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) { DecodeLayout(wire.NewReader(b), 1<<20) })
}
func FuzzDecodeAnnounce(f *testing.F) {
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) { DecodeAnnounce(wire.NewReader(b)) })
}
func TestFrames(t *testing.T) {
	l, e := Plan(1<<20, 32, 32)
	if e != nil {
		t.Fatal(e)
	}
	mem := make([]byte, 1<<20)
	p := NewProducer(mem, l)
	c := NewConsumer(mem, l)
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for i := 0; i < 100; i++ {
		img.Pix[i] = byte(i)
		a, ok := p.Publish(img, img.Rect)
		if !ok {
			t.Fatal("publish")
		}
		b, _, e := c.Accept(a)
		if e != nil || !bytes.Equal(b, img.Pix) {
			t.Fatal("pixels", e)
		}
		p.Ack(a.Slot, c.Release(a.Slot))
	}
}
func TestSlots(t *testing.T) {
	l, _ := Plan(1<<20, 8, 8)
	mem := make([]byte, 1<<20)
	p := NewProducer(mem, l)
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	a, ok := p.Publish(img, img.Rect)
	if !ok {
		t.Fatal("first")
	}
	b, ok := p.Publish(img, img.Rect)
	if !ok {
		t.Fatal("second")
	}
	if _, ok = p.Publish(img, img.Rect); ok {
		t.Fatal("busy")
	}
	p.Ack(a.Slot, a.Gen+1)
	if _, ok = p.Publish(img, img.Rect); ok {
		t.Fatal("stale ack")
	}
	p.Ack(b.Slot, b.Gen)
	if _, ok = p.Publish(img, img.Rect); !ok {
		t.Fatal("ack")
	}
	c := NewConsumer(mem, l)
	for _, v := range []Announce{{Slot: -1, Gen: 1}, {Slot: 2, Gen: 1}, {Gen: 0}, {Gen: 1, Damage: image.Rect(-1, 0, 1, 1)}, {Gen: 1, Damage: image.Rect(0, 0, 9, 9)}} {
		if _, _, e := c.Accept(v); e == nil {
			t.Fatal("accepted", v)
		}
	}
}
func TestDamageSequence(t *testing.T) {
	l, _ := Plan(1<<20, 16, 16)
	mem := make([]byte, 1<<20)
	p := NewProducer(mem, l)
	c := NewConsumer(mem, l)
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	var seed uint32 = 42
	for i := 0; i < 200; i++ {
		seed = 1664525*seed + 1013904223
		x := int(seed % 16)
		seed = 1664525*seed + 1013904223
		y := int(seed % 16)
		off := img.PixOffset(x, y)
		img.Pix[off] = byte(i)
		a, ok := p.Publish(img, image.Rect(x, y, x+1, y+1))
		if !ok {
			t.Fatal("publish")
		}
		pix, _, e := c.Accept(a)
		if e != nil || !bytes.Equal(pix, img.Pix) {
			t.Fatal(i, e)
		}
		p.Ack(a.Slot, c.Release(a.Slot))
	}
}
