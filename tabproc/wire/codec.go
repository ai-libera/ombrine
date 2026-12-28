package wire

import (
	"encoding/binary"
	"errors"
	"math"
)

// MaxMsg bounds an encoded message, header included. It stays below the
// default send buffer of a Linux socket (net.core.wmem_default, 208 KiB
// on most systems): a SOCK_SEQPACKET message must fit in it whole.
const MaxMsg = 128 << 10

type Kind uint16

const (
	FlagReply uint16 = 1 << iota
	FlagError
	FlagCancel
	FlagMore
	flagCredit
)

var ErrProtocol = errors.New("wire: protocol error")
var ErrClosed = errors.New("wire: closed")

type Msg struct {
	Kind    Kind
	Flags   uint16
	ID      uint64
	Payload []byte
}

func Encode(dst []byte, m Msg) ([]byte, error) {
	if len(m.Payload) > MaxMsg-12 || m.Flags & ^uint16(31) != 0 {
		return nil, ErrProtocol
	}
	dst = binary.LittleEndian.AppendUint16(dst, uint16(m.Kind))
	dst = binary.LittleEndian.AppendUint16(dst, m.Flags)
	dst = binary.LittleEndian.AppendUint64(dst, m.ID)
	return append(dst, m.Payload...), nil
}
func Decode(b []byte) (Msg, error) {
	if len(b) < 12 || len(b) > MaxMsg {
		return Msg{}, ErrProtocol
	}
	m := Msg{Kind: Kind(binary.LittleEndian.Uint16(b)), Flags: binary.LittleEndian.Uint16(b[2:]), ID: binary.LittleEndian.Uint64(b[4:]), Payload: b[12:]}
	if m.Flags & ^uint16(31) != 0 {
		return Msg{}, ErrProtocol
	}
	return m, nil
}

type Writer struct {
	b   []byte
	err error
}

func (w *Writer) put(b []byte) {
	if len(b) > MaxMsg-len(w.b) {
		w.err = ErrProtocol
	}
	if w.err == nil {
		w.b = append(w.b, b...)
	}
}
func (w *Writer) U8(v uint8)    { w.put([]byte{v}) }
func (w *Writer) U16(v uint16)  { w.put(binary.LittleEndian.AppendUint16(nil, v)) }
func (w *Writer) U32(v uint32)  { w.put(binary.LittleEndian.AppendUint32(nil, v)) }
func (w *Writer) U64(v uint64)  { w.put(binary.LittleEndian.AppendUint64(nil, v)) }
func (w *Writer) I64(v int64)   { w.U64(uint64(v)) }
func (w *Writer) F64(v float64) { w.U64(math.Float64bits(v)) }
func (w *Writer) Bool(v bool) {
	if v {
		w.U8(1)
	} else {
		w.U8(0)
	}
}
func (w *Writer) Bytes(b []byte) { w.put(binary.AppendUvarint(nil, uint64(len(b)))); w.put(b) }
func (w *Writer) Str(s string) {
	if len(s) > MaxMsg {
		w.err = ErrProtocol
		return
	}
	w.Bytes([]byte(s))
}
func (w *Writer) Out() []byte {
	if w.err != nil {
		return nil
	}
	return w.b
}

type Reader struct {
	b   []byte
	err error
}

func NewReader(b []byte) *Reader { return &Reader{b: b} }
func (r *Reader) take(n int) []byte {
	if r.err != nil || n < 0 || n > len(r.b) {
		r.err = ErrProtocol
		return make([]byte, 8)
	}
	b := r.b[:n]
	r.b = r.b[n:]
	return b
}
func (r *Reader) U8() uint8    { return r.take(1)[0] }
func (r *Reader) U16() uint16  { return binary.LittleEndian.Uint16(r.take(2)) }
func (r *Reader) U32() uint32  { return binary.LittleEndian.Uint32(r.take(4)) }
func (r *Reader) U64() uint64  { return binary.LittleEndian.Uint64(r.take(8)) }
func (r *Reader) I64() int64   { return int64(r.U64()) }
func (r *Reader) F64() float64 { return math.Float64frombits(r.U64()) }
func (r *Reader) Bool() bool {
	v := r.U8()
	if v > 1 {
		r.err = ErrProtocol
	}
	return v == 1
}
func (r *Reader) Count(max int) int {
	v, n := binary.Uvarint(r.b)
	if r.err != nil || n <= 0 || max < 0 || v > uint64(max) {
		r.err = ErrProtocol
		return 0
	}
	r.b = r.b[n:]
	return int(v)
}
func (r *Reader) Bytes(max int) []byte {
	n := r.Count(max)
	if r.err != nil {
		return nil
	}
	if n > len(r.b) {
		r.err = ErrProtocol
		return nil
	}
	return r.take(n)
}
func (r *Reader) Str(max int) string { return string(r.Bytes(max)) }
func (r *Reader) Done() error {
	if r.err != nil {
		return r.err
	}
	if len(r.b) != 0 {
		return ErrProtocol
	}
	return nil
}
