package js

import "testing"

func TestDebugCaller(t *testing.T) {
	rt := New()
	var calls []DebugLocation
	fn := rt.NewFunction("record", 0, func(rt *Runtime, _ Value, _ []Value) (Value, error) {
		calls = append(calls, rt.DebugCaller())
		return Undefined, nil
	})
	rt.Global().DefineDataProperty("record", fn.Value(), true, false, true)
	const name = "press.js"
	const text = `function press() {
  record();
  eval("record()");
}
press();`
	rt.ExpectDebugBytecode(name, text)
	if _, err := rt.RunScript(name, text); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RunScript(name, "record()"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 3 || calls[0].SourceID != DebugSourceID(name, text) || calls[0].Line != 2 || calls[0].Column < 1 {
		t.Fatalf("caller mismatch: %+v", calls)
	}
	if calls[1] != (DebugLocation{}) || calls[2] != (DebugLocation{}) || rt.DebugCaller() != (DebugLocation{}) {
		t.Fatalf("unregistered or inactive script attributed: %+v", calls)
	}
}

func TestDebugEntryProfiler(t *testing.T) {
	rt := New()
	const name = "events.js"
	const text = `
function press() {
  return 42;
}
press`
	rt.ExpectDebugBytecode(name, text)
	fn, err := rt.RunScript(name, text)
	if err != nil {
		t.Fatal(err)
	}
	var entries []DebugLocation
	rt.SetEntryProfiler(func(name string) func() {
		if name == "press" {
			entries = append(entries, rt.DebugEntry())
		}
		return nil
	})
	if _, err := rt.Call(fn, Undefined); err != nil {
		t.Fatal(err)
	}
	other, err := rt.RunScript(name, "function press() { return 1; } press")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Call(other, Undefined); err != nil {
		t.Fatal(err)
	}
	rt.SetEntryProfiler(nil)
	if _, err := rt.Call(fn, Undefined); err != nil {
		t.Fatal(err)
	}
	want := DebugLocation{SourceID: DebugSourceID(name, text), Line: 2, Column: 1}
	if len(entries) != 2 || entries[0] != want || entries[1] != (DebugLocation{}) || rt.DebugEntry() != (DebugLocation{}) {
		t.Fatalf("entry locations: %+v", entries)
	}
}
