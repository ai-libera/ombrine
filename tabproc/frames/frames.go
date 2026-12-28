package frames

import (
	"browser/tabproc/wire"
	"errors"
	"image"
	"os"
	"sync"
)

var ErrInvalid = errors.New("frames: invalid frame")

type Slot struct{ Off, Size int64 }
type Layout struct {
	W, H, Stride int
	Slots        [2]Slot
}

func Plan(size int64, w, h int) (Layout, error) {
	if w <= 0 || h <= 0 || w > 16384 || h > 16384 {
		return Layout{}, ErrInvalid
	}
	n := int64(w) * int64(h) * 4
	page := int64(os.Getpagesize())
	aligned := (n + page - 1) / page * page
	if size < aligned+n {
		return Layout{}, ErrInvalid
	}
	return Layout{w, h, w * 4, [2]Slot{{0, n}, {aligned, n}}}, nil
}
func (l Layout) Encode(w *wire.Writer) {
	w.U32(uint32(l.W))
	w.U32(uint32(l.H))
	w.U32(uint32(l.Stride))
	for _, s := range l.Slots {
		w.I64(s.Off)
		w.I64(s.Size)
	}
}
func DecodeLayout(r *wire.Reader, size int64) (Layout, error) {
	l := Layout{W: int(r.U32()), H: int(r.U32()), Stride: int(r.U32())}
	for i := range l.Slots {
		l.Slots[i] = Slot{r.I64(), r.I64()}
	}
	p, e := Plan(size, l.W, l.H)
	if e != nil || l != p || r.Done() != nil {
		return Layout{}, ErrInvalid
	}
	return l, nil
}

type Announce struct {
	Slot   int
	Gen    uint64
	Damage image.Rectangle
}

func (a Announce) Encode(w *wire.Writer) {
	w.U8(uint8(a.Slot))
	w.U64(a.Gen)
	w.I64(int64(a.Damage.Min.X))
	w.I64(int64(a.Damage.Min.Y))
	w.I64(int64(a.Damage.Max.X))
	w.I64(int64(a.Damage.Max.Y))
}
func DecodeAnnounce(r *wire.Reader) (Announce, error) {
	a := Announce{Slot: int(r.U8()), Gen: r.U64()}
	v := [4]int64{r.I64(), r.I64(), r.I64(), r.I64()}
	for _, n := range v {
		if n < 0 || n > 16384 {
			return Announce{}, ErrInvalid
		}
	}
	a.Damage = image.Rect(int(v[0]), int(v[1]), int(v[2]), int(v[3]))
	if a.Slot > 1 || a.Gen == 0 || v[0] > v[2] || v[1] > v[3] || r.Done() != nil {
		return Announce{}, ErrInvalid
	}
	return a, nil
}
func valid(shm []byte, l Layout) bool {
	p, e := Plan(int64(len(shm)), l.W, l.H)
	return e == nil && p == l
}

type Producer struct {
	mu      sync.Mutex
	shm     []byte
	l       Layout
	gen     uint64
	busy    [2]uint64
	pending [2]image.Rectangle
	damage  image.Rectangle
}

func NewProducer(shm []byte, l Layout) *Producer {
	p := &Producer{shm: shm, l: l}
	p.pending = [2]image.Rectangle{image.Rect(0, 0, l.W, l.H), image.Rect(0, 0, l.W, l.H)}
	return p
}
func (p *Producer) Publish(img *image.RGBA, dirty image.Rectangle) (Announce, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !valid(p.shm, p.l) || img == nil || p.gen == ^uint64(0) {
		return Announce{}, false
	}
	bounds := image.Rect(0, 0, p.l.W, p.l.H)
	if !bounds.In(img.Rect) || img.Stride < 4*p.l.W {
		return Announce{}, false
	}
	dirty = dirty.Intersect(bounds)
	if p.gen == 0 {
		dirty = bounds
	}
	p.damage = p.damage.Union(dirty)
	for i := range p.pending {
		p.pending[i] = p.pending[i].Union(dirty)
	}
	slot := -1
	for i, g := range p.busy {
		if g == 0 {
			slot = i
			break
		}
	}
	if slot < 0 {
		return Announce{}, false
	}
	d := p.pending[slot]
	s := p.l.Slots[slot]
	for y := d.Min.Y; y < d.Max.Y; y++ {
		src := img.PixOffset(d.Min.X, y)
		n := d.Dx() * 4
		if src < 0 || src > len(img.Pix)-n {
			return Announce{}, false
		}
	}
	for y := d.Min.Y; y < d.Max.Y; y++ {
		src := img.PixOffset(d.Min.X, y)
		dst := int(s.Off) + y*p.l.Stride + d.Min.X*4
		copy(p.shm[dst:dst+d.Dx()*4], img.Pix[src:src+d.Dx()*4])
	}
	p.gen++
	p.busy[slot] = p.gen
	p.pending[slot] = image.Rectangle{}
	a := Announce{slot, p.gen, p.damage}
	p.damage = image.Rectangle{}
	return a, true
}
func (p *Producer) Ack(slot int, gen uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if slot >= 0 && slot < 2 && p.busy[slot] == gen {
		p.busy[slot] = 0
	}
}
func (p *Producer) Release() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.busy[0] != 0 || p.busy[1] != 0 {
		return
	}
	release(p.shm)
	b := image.Rect(0, 0, p.l.W, p.l.H)
	p.pending = [2]image.Rectangle{b, b}
	p.damage = b
}

type Consumer struct {
	mu   sync.Mutex
	shm  []byte
	l    Layout
	gen  uint64
	busy [2]uint64
}

func NewConsumer(shm []byte, l Layout) *Consumer { return &Consumer{shm: shm, l: l} }
func (c *Consumer) Accept(a Announce) ([]byte, image.Rectangle, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := image.Rect(0, 0, c.l.W, c.l.H)
	if !valid(c.shm, c.l) || a.Slot < 0 || a.Slot > 1 || a.Gen <= c.gen || c.busy[a.Slot] != 0 || a.Damage.Min.X < 0 || a.Damage.Min.Y < 0 || a.Damage.Max.X > c.l.W || a.Damage.Max.Y > c.l.H || a.Damage.Max.X < a.Damage.Min.X || a.Damage.Max.Y < a.Damage.Min.Y || !a.Damage.In(b) {
		return nil, image.Rectangle{}, ErrInvalid
	}
	c.gen = a.Gen
	c.busy[a.Slot] = a.Gen
	s := c.l.Slots[a.Slot]
	return c.shm[int(s.Off):int(s.Off+s.Size)], a.Damage, nil
}
func (c *Consumer) Release(slot int) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if slot < 0 || slot > 1 {
		return 0
	}
	g := c.busy[slot]
	c.busy[slot] = 0
	return g
}
