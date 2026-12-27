package js

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func debugPreviewNamed(t *testing.T, rows []DebugPreview, name string) *DebugPreview {
	t.Helper()
	for i := range rows {
		if rows[i].Name == name {
			return &rows[i]
		}
	}
	t.Fatalf("no preview for %q in %+v", name, rows)
	return nil
}

func checkDebugPreview(t *testing.T, rows []DebugPreview, depth int) int {
	t.Helper()
	count := len(rows)
	for _, row := range rows {
		if depth > 3 || len(row.Children) > 12 || len(row.Name) > 128 || len(row.Value) > 128 ||
			!utf8.ValidString(row.Name) || !utf8.ValidString(row.Value) {
			t.Fatalf("unbounded preview: depth=%d children=%d bytes=%d/%d", depth, len(row.Children), len(row.Name), len(row.Value))
		}
		count += checkDebugPreview(t, row.Children, depth+1)
	}
	return count
}

func TestDebugPreviews(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("preview.js", `let reads=0;
const trap=()=>{reads++; throw "unexpected call"};
const proxy=new Proxy({}, {get:trap, ownKeys:trap, getOwnPropertyDescriptor:trap, getPrototypeOf:trap});
const target=Object.create({inherited:1});
target.ink={array:[1,, "blue"]};
target.loop=target;
target.proxy=proxy;
target.removed=42;
delete target.removed;
target[Symbol("no")]=0;
Object.defineProperty(target, "computed", {get:trap,enumerable:true});
Object.defineProperty(target, "hidden", {value:"secret"});
target;`)
	if err != nil {
		t.Fatal(err)
	}
	proxy, err := rt.RunScript("ref.js", "proxy")
	if err != nil {
		t.Fatal(err)
	}
	rows := rt.DebugPreviews([]Value{String("skip"), v, Undefined, proxy})
	if len(rows) != 2 || rows[0].Name != "1" || rows[1].Name != "3" || rows[1].Value != "Proxy" || rows[1].Children != nil {
		t.Fatalf("arguments: %+v", rows)
	}
	children := rows[0].Children
	if len(children) != 4 || debugPreviewNamed(t, children, "computed").Value != "[Accessor]" ||
		debugPreviewNamed(t, children, "loop").Value != "[Circular]" || debugPreviewNamed(t, children, "proxy").Children != nil {
		t.Fatalf("properties: %+v", children)
	}
	if _, err := rt.RunScript("edit.js", `if(reads!==0) throw reads; target.ink.array[2]="changed";`); err != nil {
		t.Fatal(err)
	}
	array := debugPreviewNamed(t, debugPreviewNamed(t, children, "ink").Children, "array")
	if array.Value != "Array(3)" || len(array.Children) != 2 ||
		debugPreviewNamed(t, array.Children, "0").Value != "1" || debugPreviewNamed(t, array.Children, "2").Value != `"blue"` {
		t.Fatalf("array snapshot: %+v", array)
	}
}

func TestDebugPreviewLazyAndHost(t *testing.T) {
	rt := New()
	count := 0
	o := rt.NewObject()
	o.DefineLazyMethod("method", &lazyTestProp{rt: rt, n: &count}, true, true, true)
	o.DefineLazyAccessor("lazy", &lazyTestProp{rt: rt, n: &count, accessor: true}, true, true)
	o.DefineAccessor("getter", rt.NewFunction("get", 0, func(*Runtime, Value, []Value) (Value, error) {
		count++
		return Undefined, nil
	}), nil, true, true)
	host := rt.NewObject()
	host.SetHost(struct{}{})
	host.DefineDataProperty("private", String("private"), true, true, true)
	rows := rt.DebugPreviews([]Value{o.Value(), host.Value()})
	if count != 0 || len(rows) != 2 || len(rows[0].Children) != 3 || rows[1].Children != nil {
		t.Fatalf("resolved %d: %+v", count, rows)
	}
	for _, child := range rows[0].Children {
		if child.Value != "[Accessor]" || child.Children != nil {
			t.Fatalf("accessor exposed: %+v", child)
		}
	}
}

func TestDebugPreviewLimits(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("limits.js", `const root={};
root["界".repeat(8192)]="z".repeat(8192);
root.escaped="\x00".repeat(120);
const sparse=[];
sparse[4294967294]=7;
root.sparse=sparse;
const mostlyHidden={};
for(let i=0;i<1000;i++) Object.defineProperty(mostlyHidden, "hidden"+i, {value:i});
mostlyHidden.late="beyond the scan limit";
root.hidden=mostlyHidden;
root.deep={a:{b:{c:{d:4}}}};
for(let i=0;i<1000;i++) root["visible"+i]=i;
root;`)
	if err != nil {
		t.Fatal(err)
	}
	args := make([]Value, 1000)
	for i := range args {
		args[i] = v
	}
	rows := rt.DebugPreviews(args)
	if n := checkDebugPreview(t, rows, 0); n != 64 {
		t.Fatalf("shared node limit: %d", n)
	}
	props := rows[0].Children
	if len(props) != 12 || !strings.HasSuffix(props[0].Name, "…") || props[0].Value != "String(…)" ||
		!strings.HasSuffix(debugPreviewNamed(t, props, "escaped").Value, "…") ||
		!strings.HasPrefix(debugPreviewNamed(t, props, "sparse").Value, "Array(4294967295)") ||
		debugPreviewNamed(t, props, "hidden").Children != nil {
		t.Fatalf("limits: %+v", props)
	}
}

func TestDebugPreviewFrames(t *testing.T) {
	const src = `function recurse(arg,n) {
  if(n) return recurse(arg,n-1);
  debugger;
  return arg.ink.red;
}
if(recurse({ink:{red:42}},20)!==42) throw "changed";`
	rt := New()
	s := new(DebugSession)
	armDebugPoints(t, rt, s, DebugBreakpoint{})
	done := runLiveScript(t, rt, s, src)
	step := livePause(t, s, done)
	total := 0
	for _, frame := range step.Frames {
		total += checkDebugPreview(t, frame.Previews, 0)
	}
	if !s.IsPaused() || len(step.Frames) != 12 || total != 32 {
		t.Fatalf("frames=%d nodes=%d paused=%t", len(step.Frames), total, s.IsPaused())
	}
	red := func(f DebugFrame) *DebugPreview {
		arg := debugPreviewNamed(t, f.Previews, "arg")
		ink := debugPreviewNamed(t, arg.Children, "ink")
		return debugPreviewNamed(t, ink.Children, "red")
	}
	red(step.Frames[0]).Value = "changed"
	red(step.Frames[1]).Name = "changed"
	second, _ := s.Paused()
	if red(second.Frames[0]).Value != "42" || red(second.Frames[1]).Value != "42" {
		t.Fatal("snapshot aliased across reads")
	}
	if !s.Continue("resume") || s.IsPaused() {
		t.Fatal("pause did not clear")
	}
	if err := liveResult(t, done); err != nil {
		t.Fatal(err)
	}
}

func TestDebugObservePromise(t *testing.T) {
	for _, already := range []bool{false, true} {
		for _, fulfilled := range []bool{false, true} {
			rt := New()
			reads, calls, unhandled := 0, 0, 0
			rt.SetUnhandledRejectionHandler(func(*Object, Value) { unhandled++ })
			p, resolve, reject := rt.NewPromise()
			probe := rt.NewFunction("get", 0, func(*Runtime, Value, []Value) (Value, error) {
				reads++
				return Undefined, nil
			})
			p.DefineAccessor("then", probe, nil, true, true)
			p.DefineAccessor("constructor", probe, nil, true, true)
			settle := reject
			if fulfilled {
				settle = resolve
			}
			if already {
				settle(Int(42))
			}
			if !rt.DebugObservePromise(p, func(ok bool, v Value) {
				calls++
				if ok != fulfilled || v != Int(42) {
					t.Errorf("settlement = %t, %v", ok, v)
				}
			}) {
				t.Fatal("native promise rejected")
			}
			settle(Int(42))
			if calls != 0 {
				t.Fatal("synchronous promise callback")
			}
			if err := rt.RunJobsErr(); err != nil {
				t.Fatal(err)
			}
			if calls != 1 || reads != 0 || unhandled != 0 {
				t.Fatalf("settled=%t fulfilled=%t: %d callbacks, %d reads, %d unhandled", already, fulfilled, calls, reads, unhandled)
			}
		}
	}
}

func TestDebugObservePromiseOnly(t *testing.T) {
	rt := New()
	cb := func(bool, Value) { t.Error("unexpected reaction") }
	if rt.DebugObservePromise(nil, cb) {
		t.Fatal("nil promise")
	}
	v, err := rt.RunScript("proxy.js", `let hits=0;
const thenable={get then(){hits++}};
new Proxy(Promise.resolve(1),{get(){hits++}});`)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := rt.RunScript("name.js", "thenable")
	if err != nil {
		t.Fatal(err)
	}
	if rt.DebugObservePromise(v.Object(), cb) || rt.DebugObservePromise(obj.Object(), cb) {
		t.Fatal("accepted a proxy or thenable")
	}
	unhandled := 0
	rt.SetUnhandledRejectionHandler(func(*Object, Value) { unhandled++ })
	p, _, reject := rt.NewPromise()
	if rt.DebugObservePromise(p, nil) {
		t.Fatal("nil callback")
	}
	reject(Int(7))
	if err := rt.RunJobsErr(); err != nil {
		t.Fatal(err)
	}
	if hits, err := rt.RunScript("check.js", "hits"); err != nil || hits != Int(0) || unhandled != 1 {
		t.Fatalf("unexpected reads=%v, unhandled=%d, error=%v", hits, unhandled, err)
	}
}
