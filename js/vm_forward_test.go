package js

import (
	"slices"
	"testing"
)

func TestForwardArguments(t *testing.T) {
	rt := New()
	values, err := rt.RunScript("wrapper", `
		function Wrap() { this.init.apply(this, arguments) }
		Wrap.prototype.init = function(a,b) { this.x = a }
		;[Wrap, new Wrap(1,2), Wrap.prototype.init]
	`)
	if err != nil {
		t.Fatal(err)
	}
	items := values.obj().elems
	fn, receiver, target := items[0].obj(), items[1], items[2].obj()
	m := rt.vm
	m.frames = []frame{{fn: fn, code: fn.fn.code, this: receiver, newTarget: fn.Value(), construct: true, base: 1, argc: 2, lb: 3}}
	m.stack = make([]Value, 32)
	m.stack[0], m.stack[1], m.stack[2] = fn.Value(), receiver, receiver
	m.sp, rt.callDepth = 4, 1
	rt.mem.trigger = rt.mem.alloc + 2*allocObject
	f := &m.frames[0]
	miss := func(why string) {
		t.Helper()
		frame, stack, charge := *f, slices.Clone(m.stack), rt.mem.alloc
		if ok, err := m.forwardArguments(f); ok || err != nil || len(m.frames) != 1 || *f != frame ||
			rt.callDepth != 1 || m.sp != 4 || !slices.Equal(m.stack, stack) || rt.mem.alloc != charge {
			t.Fatalf("miss changed state for %s", why)
		}
	}
	rt.Interrupt("pause")
	miss("interrupt")
	rt.ClearInterrupt()
	limit := rt.maxCallDepth
	rt.maxCallDepth = 1
	miss("depth")
	rt.maxCallDepth = limit
	m.stack = m.stack[:7]
	miss("stack")
	m.stack = m.stack[:32]
	rt.mem.trigger = rt.mem.alloc
	miss("memory poll")
	rt.mem.trigger = rt.mem.alloc + 2*allocObject
	f.argsObj = receiver.obj()
	miss("materialized arguments")
	f.argsObj = nil
	m.stack[1] = empty
	miss("empty value")
	m.stack[1] = receiver
	// Only the two actuals and their receiver and target fit. Setup
	// grows both slices, so the wrapper must be reloaded by index.
	m.stack = m.stack[:8:8]
	if ok, err := m.forwardArguments(f); !ok || err != nil || len(m.frames) != 2 {
		t.Fatalf("no forwarding for wrapper %v, error %v", f.code.code, err)
	}
	w, child := &m.frames[0], &m.frames[1]
	if rt.callDepth != 2 || w.pc != 15 || w.argsObj != nil || !w.construct || w.newTarget != fn.Value() ||
		child.fn != target || child.this != receiver || child.pc != 0 || child.ret != 4 || child.base != 6 ||
		child.argc != 2 || child.construct || child.newTarget != Undefined || m.sp != 8 ||
		m.stack[6] != receiver || m.stack[7] != receiver {
		t.Fatal("wrong continuation or forwarded arguments")
	}
	m.stack[6] = Int(8)
	if m.stack[1] != receiver || m.stack[7] != receiver {
		t.Fatal("argument slots aliased")
	}
}

func TestForwardArgumentsObservable(t *testing.T) {
	_, err := New().RunScript("wrappers", `
		function check(ok) { if (!ok) throw Error("bad forwarding") }
		function Wrap() { this.init.apply(this, arguments) }
		const shared = {value: 1}, p = Wrap.prototype;
		p.init = function target(a, b) {
		    check(new.target === undefined && target.caller === Wrap);
		    check(a === b && arguments.length === 5 && Object.is(arguments[2], -0));
		    check(Number.isNaN(arguments[3]) && arguments[4] === undefined);
		    arguments[0] = 9;
		    check(Wrap.arguments[0] === shared && Wrap.arguments.length === 5);
		    this.result = b;
		    return {};
		};
		for (let i=0; i<10; i++) check(new Wrap(shared, shared, -0, NaN, undefined).result === shared);
		const receiver = Object.create(p);
		p.init = function () { this.count = arguments.length };
		for (let n of [0,1,256,257]) {
		    check(Wrap.apply(receiver, Array(n)) === undefined);
		    check(receiver.count === n);
		}
		let log = "";
		function next(v) { log += v; check(this === receiver) }
		Object.defineProperty(p, "init", {configurable: true, get() { log += "m"; return next }});
		Object.defineProperty(next, "apply", {configurable: true, get() { log += "a"; return Function.prototype.apply }});
		Wrap.call(receiver, "v");
		check(log === "mav");
		Object.defineProperty(p, "init", {configurable: true, writable: true, value: next});
		Object.defineProperty(next, "apply", {configurable: true, value: function(self, list) {
		    check(this === next && self === receiver && list.callee === Wrap && list.length === 1);
		    log += list[0];
		}});
		Wrap.call(receiver, "x");
		delete next.apply;
		p.init = new Proxy(next, {apply(fn, self, list) { log += "p"; return Reflect.apply(fn, self, list) }});
		Wrap.call(receiver, "y");
		check(log === "mavxpy");
		const sentinel = {};
		p.init = function() { throw sentinel };
		let caught;
		try { Wrap.call(receiver) } catch (e) { caught = e }
		check(caught === sentinel);
		function Mapped(a) { a = 17; this.init.apply(this, arguments) }
		p.init = function(v) { this.result = v };
		Mapped.call(receiver, 2);
		check(receiver.result === 17);
	`)
	if err != nil {
		t.Fatal(err)
	}
}
