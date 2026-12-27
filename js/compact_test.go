package js

import (
	"math"
	"math/big"
	"runtime"
	"testing"
	"unsafe"
)

func TestCompactValue(t *testing.T) {
	if n := unsafe.Sizeof(Value{}); n > 24 {
		t.Errorf("Value occupies %d bytes", n)
	}
	rt := New()
	vals := []Value{String("alive"), rt.NewObject().Value(), BigInt(big.NewInt(42)), symVal(NewSymbol("s")), Number(math.Copysign(0, -1)), Number(math.NaN())}
	runtime.GC()
	if vals[0].Export() != "alive" || vals[1].Object().proto != rt.objectProto || vals[2].big().Int64() != 42 || vals[3].sym().desc.flat() != "s" || !math.Signbit(vals[4].Float()) || !math.IsNaN(vals[5].Float()) {
		t.Fatal("payload lost")
	}
}

// A host can supply a lazy record with a non-comparable dynamic type.
type lazySlice []*Object

func (p lazySlice) ResolveLazy() (*Object, *Object) { return p[0], nil }

func TestLazySlotIdentity(t *testing.T) {
	rt := New()
	o := rt.NewObject()
	fn := rt.NewFunction("f", 0, func(*Runtime, Value, []Value) (Value, error) { return Undefined, nil })
	o.DefineLazyMethod("f", lazySlice{fn}, true, true, true)
	if v, ok := o.getOwnDataNoSide(wkey("f")); !ok || v.Object() != fn {
		t.Fatal("lazy method failed to resolve")
	}
}
