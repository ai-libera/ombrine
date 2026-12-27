package js

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDebugHeapBuffers(t *testing.T) {
	rt := New()
	if _, err := rt.RunScript("demo.js", `
		const buffers = [];
		for (let i=0; i<6; i++) buffers.push(new Uint8Array(256*1024));
		var store = {nested: {words: new Uint16Array(new ArrayBuffer(72), 8, 3)}};
		globalThis.packet = new ArrayBuffer(47);
		store.loop = store;
	`); err != nil {
		t.Fatal(err)
	}
	before := rt.MemoryUsage()
	h := rt.DebugHeap()
	if len(h.Buffers) != 8 || !slices.Contains(h.Buffers, HeapBuffer{"buffers[5]", "Uint8Array", 256 << 10}) ||
		!slices.Contains(h.Buffers, HeapBuffer{"globalThis.store.nested.words", "Uint16Array", 6}) ||
		!slices.Contains(h.Buffers, HeapBuffer{"globalThis.packet", "ArrayBuffer", 47}) {
		t.Fatalf("unexpected paths: %+v", h.Buffers)
	}
	if before != rt.MemoryUsage() || h.Arrays == 0 || h.Bytes <= 0 {
		t.Fatal("snapshot changed accounting or lost the summary")
	}
	if _, err := rt.RunScript("remove.js", `buffers.pop(); store.nested = null; delete globalThis.packet;`); err != nil {
		t.Fatal(err)
	}
	if after := rt.DebugHeap(); len(after.Buffers) != 5 || len(h.Buffers) != 8 {
		t.Fatalf("snapshots changed: %+v %+v", h.Buffers, after.Buffers)
	}
}

func TestDebugHeapBuffersInert(t *testing.T) {
	rt := New()
	if _, err := rt.RunScript("trap.js", `
		let reads=0;
		const trap=()=>{reads++; throw "unexpected call"};
		const proxy=new Proxy({bytes:new ArrayBuffer(50)}, {get:trap,ownKeys:trap,getPrototypeOf:trap,getOwnPropertyDescriptor:trap});
		const user = {get bytes() {trap()}, inner: proxy};
		Object.defineProperty(globalThis, "trapProp", {enumerable:true, get:trap});
		const inherited = Object.create({raw:new ArrayBuffer(33)});
		const unsafe = {"</td>":new ArrayBuffer(25)};
		const longKey = {["x".repeat(30000)]:new Uint8Array(42)};
		const deep = {a:{b:{c:{d:{e:new ArrayBuffer(4)}}}}};
		const sparse = [];
		sparse[4294967294] = new Uint8Array(77);
	`); err != nil {
		t.Fatal(err)
	}
	count := 0
	rt.global.DefineLazyMethod("lazy", &lazyTestProp{rt: rt, n: &count}, true, true, true)
	host := rt.NewObject()
	host.SetHost(struct{}{})
	host.setOwn(wkey("bytes"), rt.NewArrayBuffer(make([]byte, 32)).Value(), pDefault)
	rt.global.setOwn(wkey("host"), host.Value(), pDefault)
	rt.global.setOwn(wkey("wasm"), rt.NewHostArrayBuffer(make([]byte, 18)).Value(), pDefault)
	ab := rt.NewArrayBuffer(make([]byte, 36))
	ab.DetachArrayBuffer()
	rt.global.setOwn(wkey("detached"), ab.Value(), pDefault)
	// Swapping a prototype must not allow traversal into another realm.
	other := New()
	foreign := other.NewObject()
	foreign.setOwn(wkey("data"), rt.NewArrayBuffer(make([]byte, 11)).Value(), pDefault)
	foreign.proto = rt.objectProto
	rt.global.setOwn(wkey("foreign"), foreign.Value(), pDefault)
	if paths := rt.DebugHeap().Buffers; count != 0 || len(paths) != 0 {
		t.Fatalf("resolved %d lazy values, unexpected paths %+v", count, paths)
	}
	if _, err := rt.RunScript("check.js", `if(reads!==0) throw reads`); err != nil {
		t.Fatal(err)
	}
}

func TestDebugHeapBufferLimits(t *testing.T) {
	rt := New()
	if _, err := rt.RunScript("large.js", `
		const a = Array.from({length:300},()=>new Uint8Array(1024));
		for(let i=0;i<1000;i++) globalThis["prop"+i]=new ArrayBuffer(1);
	`); err != nil {
		t.Fatal(err)
	}
	if paths := rt.heapBuffers(time.Now().Add(-time.Second)); len(paths) != 0 {
		t.Fatalf("walk after deadline: %+v", paths)
	}
	paths := rt.heapBuffers(time.Now().Add(time.Second))
	if len(paths) != heapPathLimit || !strings.HasPrefix(paths[0].Path, "a[") {
		t.Fatalf("paths: %+v", paths)
	}
	for _, code := range []string{
		// Slots, nodes, array prefix and ordinary global prefix, respectively.
		`const a=Array.from({length:64},()=>new Array(64).fill(0));const z=new ArrayBuffer(16)`,
		`const a=Array.from({length:6},()=>Array.from({length:63},()=>({})));const z=new ArrayBuffer(16)`,
		`const a=new Array(65).fill(0); a[64]=new ArrayBuffer(16)`,
		`var early=new ArrayBuffer(16); for(let i=0;i<300;i++) globalThis["later"+i]=0`,
	} {
		rt := New()
		if _, err := rt.RunScript("prefix.js", code); err != nil {
			t.Fatal(err)
		}
		if paths := rt.heapBuffers(time.Now().Add(time.Second)); len(paths) != 0 {
			t.Errorf("exceeded sample limits for %s: %+v", code, paths)
		}
	}
}
