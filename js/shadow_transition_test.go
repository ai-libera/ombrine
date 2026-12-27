package js

import "testing"

func TestShadowTransition(t *testing.T) {
	rt := New()
	key := wkey("x")
	proto := rt.NewObject()
	proto.addSlot(key, pWritable|pConfigurable, Int(7))
	proto.ensureDict() // descriptor changes on the same shape bump its version
	fresh := func() *Object { return newObjectSlots(rt.emptyShape, proto, 2) }
	var ic propIC
	a, b := fresh(), fresh()
	if err := rt.vm.putPropSlow(a, key, Int(1), &ic, true); err != nil || ic.trans == nil {
		t.Fatalf("no transition for writable inherited data, err=%v", err)
	}
	if !putPropTrans(b, &ic, Int(2)) || b.shape != a.shape || b.shape.props[0].flags != pDefault ||
		b.slots[0] != Int(2) || proto.slots[0] != Int(7) {
		t.Fatal("expected a fresh own data property and unchanged prototype")
	}
	c := fresh()
	proto.setSlotFlags(0, pConfigurable)
	if putPropTrans(c, &ic, Int(3)) || c.shape != rt.emptyShape || len(c.slots) != 0 {
		t.Fatal("stale descriptor version allowed a shadow write")
	}
}

func TestShadowTransitionOrdinarySet(t *testing.T) {
	_, err := New().RunScript("shadow", `
		"use strict";
		function put(o, v) { o.x = v }
		function fresh() { return Object.create(p) }
		function check(b) { if (!b) throw Error("wrong assignment") }
		function rejected(o) {
			try { put(o, 9) } catch (e) {
				check(e instanceof TypeError && !Object.hasOwn(o, "x"));
				return
			}
			throw Error("assignment succeeded")
		}
		const p = {x: 1};
		for (let i=0; i<32; i++) {
			const o = fresh();
			if (i & 1) o.other = 2;
			put(o, i);
			const d = Object.getOwnPropertyDescriptor(o, "x");
			check(d.value === i && d.writable && d.enumerable && d.configurable && p.x === 1)
		}
		rejected(Object.preventExtensions(fresh()));
		Object.defineProperty(p, "x", {writable: false});
		rejected(fresh());
		let seen = 0, target;
		Object.defineProperty(p, "x", {set(v) { seen += v; target = this }});
		for (let i=0; i<2; i++) {
			const o = fresh();
			if (i) o.other = 1;
			put(o, 3);
			check(target === o && !Object.hasOwn(o, "x"))
		}
		check(seen === 6)
	`)
	if err != nil {
		t.Fatal(err)
	}
}
