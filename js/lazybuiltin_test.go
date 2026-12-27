package js

import (
	"runtime"
	"testing"
	"unsafe"
)

func TestLazyDateFields(t *testing.T) {
	rt := New()
	before := rt.NativeFunctionCount()
	_, err := rt.RunScript("date", `
		const p=Date.prototype, keys=Object.getOwnPropertyNames(p).join();
		const d=Object.getOwnPropertyDescriptor(p,"setUTCFullYear");
		const date=new Date(0);
		date.setUTCFullYear(2001);
		if(d.value!==p.setUTCFullYear || !d.configurable || !d.writable ||
		   d.enumerable || d.value.length!==3 || date.getUTCFullYear()!==2001 ||
		   keys!==Object.getOwnPropertyNames(p).join()) throw Error("date");
	`)
	if err != nil {
		t.Fatal(err)
	}
	if n := rt.NativeFunctionCount() - before; n != 2 {
		t.Fatalf("created %d functions, want two on demand", n)
	}
}

func BenchmarkNewRuntime(b *testing.B) {
	for b.Loop() {
		New()
	}
}

func TestLazyDateMatchingBuiltin(t *testing.T) {
	a, b := New(), New()
	if _, err := b.RunScript("delete", "delete Date.prototype.getUTCMonth"); err != nil {
		t.Fatal(err)
	}
	v, err := a.RunScript("get", "Date.prototype.getUTCMonth")
	if err != nil {
		t.Fatal(err)
	}
	f := b.MatchingBuiltin(a, v.Object())
	if f == nil || f.fn.fast != fastDateGetUTCMonth || a.MatchingBuiltin(b, f) != v.Object() {
		t.Fatal("lost pristine Date method")
	}
}

func TestLazyBuiltinMethods(t *testing.T) {
	for _, tc := range []struct {
		owner, name string
	}{
		{"Intl.NumberFormat.prototype", "formatToParts"},
		{"Intl.Locale.prototype", "maximize"},
		{"DataView.prototype", "getUint32"},
		{"ArrayBuffer.prototype", "slice"},
	} {
		t.Run(tc.owner+"."+tc.name, func(t *testing.T) {
			a, b := New(), New()
			before := a.NativeFunctionCount()
			v, err := a.RunScript("read", `
				const p = `+tc.owner+`, key = "`+tc.name+`";
				const names = Reflect.ownKeys(p);
				const f = p[key], d = Object.getOwnPropertyDescriptor(p, key);
				if (d.value !== f || !d.writable || d.enumerable || !d.configurable ||
					f.name !== key || p[key] !== f || names.indexOf(key) !== Reflect.ownKeys(p).indexOf(key))
					throw Error("descriptor");
				f
			`)
			if err != nil {
				t.Fatal(err)
			}
			if n := a.NativeFunctionCount() - before; n != 1 {
				t.Errorf("created %d functions, want one on demand", n)
			}
			if _, err := b.RunScript("replace", tc.owner+"."+tc.name+" = 42"); err != nil {
				t.Fatal(err)
			}
			f := b.MatchingBuiltin(a, v.Object())
			if f == nil || a.MatchingBuiltin(b, f) != v.Object() || a.MatchingBuiltin(a, f) != nil {
				t.Fatal("lost pristine method or accepted wrong source")
			}
			got, err := b.RunScript("check", tc.owner+"."+tc.name+" === 42")
			if err != nil || !b.ToBoolean(got) {
				t.Fatal("matching changed replacement", err)
			}
		})
	}
}

func TestLazyBuiltinIntegrity(t *testing.T) {
	rt := New()
	_, err := rt.RunScript("integrity", `
		const p = Date.prototype;
		Object.freeze(p);
		const d = Object.getOwnPropertyDescriptor(p, "getUTCMonth");
		if (d.writable || d.configurable || d.value !== p.getUTCMonth ||
			new Date(0).getUTCMonth() !== 0 ||
			Date.prototype.toGMTString !== Date.prototype.toUTCString) throw Error("freeze");
	`)
	if err != nil {
		t.Fatal(err)
	}
}

func BenchmarkLazyBuiltinHot(b *testing.B) {
	for _, tc := range []struct {
		name, setup, expr string
	}{
		{"Date", "new Date(0)", "x.getUTCFullYear()"},
		{"Intl", "new Intl.PluralRules('en')", "x.select(i)"},
		{"TypedArray", "new Uint8Array(8)", "x.at(1)"},
		{"DataView", "new DataView(new ArrayBuffer(8))", "x.getUint32(0)"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			rt := New()
			f, err := rt.RunScript("hot", "const x="+tc.setup+"; (function(){for(let i=0;i<1000;i++){"+tc.expr+"}})")
			if err != nil {
				b.Fatal(err)
			}
			if _, err := rt.Call(f, Undefined); err != nil {
				b.Fatal(err)
			}
			for b.Loop() {
				if _, err := rt.Call(f, Undefined); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Keep several runtimes alive across collections to separate retained heap
// from the transient allocations included in BenchmarkNewRuntime.
func TestLazyBuiltinHeap(t *testing.T) {
	New()
	heap := func() int64 {
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before := heap()
	var realms [16]*Runtime
	for i := range realms {
		realms[i] = New()
	}
	retained := (heap() - before) / int64(len(realms))
	runtime.KeepAlive(realms)
	t.Logf("retained %d bytes, %d natives, estimate %d bytes", retained,
		realms[0].NativeFunctionCount(), realms[0].MeasureMemory())
}

func TestLazyBuiltinSlotAccounting(t *testing.T) {
	rt := New()
	if len(rt.lazyBuiltins) == 0 {
		t.Fatal("no lazy builtins")
	}
	w := memWalker{seen: map[uintptr]struct{}{}}
	w.val(accessorVal(LazyProperty(rt.lazyBuiltins[0])))
	// Only the slot's interface box is charged, never the record itself.
	if w.total != int64(unsafe.Sizeof(any(nil))) {
		t.Fatalf("charged %d extra bytes for a method already counted through the runtime", w.total)
	}
}

func TestLazyBuiltinDirectCache(t *testing.T) {
	rt := New()
	f, err := rt.RunScript("direct", "(function(d) { return d.getUTCMonth() })")
	if err != nil {
		t.Fatal(err)
	}
	d, err := rt.RunScript("date", "new Date(0)")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := rt.Call(f, Undefined, d); err != nil {
			t.Fatal(err)
		}
	}
	for _, ic := range f.Object().fn.code.ics {
		if ic.holder == rt.dateProto {
			return
		}
	}
	t.Fatal("repeated lookup did not cache the direct prototype method")
}
