package js

import (
	"strings"
	"testing"
)

func TestShortConcat(t *testing.T) {
	rt := New()
	vm := rt.vm
	concat := func(a, b string) *jsString {
		t.Helper()
		v := vm.appendString(newFlatString(a), newFlatString(b))
		if v.s != a+b || v.n != len(a+b) || v.nb != v.n || !v.ascii || v.left != nil {
			t.Fatalf("%q + %q", a, b)
		}
		return v
	}
	for i := 0; i < 32; i++ {
		concat("abcde", "wxyz")
	}
	if vm.textJoins != nil {
		t.Fatal("cold allocation")
	}
	trigger := rt.mem.trigger
	rt.mem.trigger = rt.mem.alloc
	concat("abcde", "wxyz")
	if vm.textJoins != nil {
		t.Fatal("allocation under pressure")
	}
	rt.mem.trigger = trigger
	first := concat("abcde", "wxyz")
	if vm.textJoins == nil || first != concat("abcde", "wxyz") {
		t.Fatal("no hit")
	}
	if first == concat("aacde", "wxyz") || first.s != "abcdewxyz" {
		t.Fatal("prefix collision")
	}
	if concat("abcde", "wxyz") == concat("abcde", "wayz") || first.s != "abcdewxyz" {
		t.Fatal("suffix collision")
	}
	concat(strings.Repeat("x", 46), "yz")
	for _, pair := range [][2]*jsString{
		{newStringFromUnits([]uint16{0xd800}), newStringFromUnits([]uint16{0xdc00, 64})},
		{newFlatString("à"), newFlatString("bc")},
		{emptyString, newFlatString("abc")},
		{newFlatString("abc"), emptyString},
		{newFlatString(strings.Repeat("a", 47)), newFlatString("bc")},
		{concatStrings(newFlatString(strings.Repeat("a", 80)), newFlatString("bc")), newFlatString("xy")},
	} {
		a, b := pair[0], pair[1]
		got, want := vm.appendString(a, b), concatStrings(a, b)
		if got.n != want.n || got.flat() != want.flat() {
			t.Fatal("bad concat fallback")
		}
	}
	vm.resetIfIdle()
	if vm.textWarm != 0 || vm.textJoins != nil {
		t.Fatal("retained across entries")
	}
}
