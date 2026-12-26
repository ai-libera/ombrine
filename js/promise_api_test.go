package js

import "testing"

func TestPromiseThenAndReactNoObservableLookups(t *testing.T) {
	rt := New()
	_, err := rt.RunScript("patch.js", `
		globalThis.ctorHits = 0;
		globalThis.speciesHits = 0;
		Object.defineProperty(Promise.prototype, 'constructor', {
			configurable: true,
			get() { globalThis.ctorHits++; return Promise; }
		});
		Object.defineProperty(Promise, Symbol.species, {
			configurable: true,
			get() { globalThis.speciesHits++; return Promise; }
		});
	`)
	if err != nil {
		t.Fatalf("patch.js: %v", err)
	}

	var unhandled int
	rt.SetUnhandledRejectionHandler(func(*Object, Value) { unhandled++ })

	// PromiseThen: fulfillment transformation + rejection pass-through + rejection recovery.
	p, resolve, _ := rt.NewPromise()
	beforeNative := rt.NativeFunctionCount()
	d1 := rt.PromiseThen(p, func(v Value) (Value, error) {
		return Number(v.Float() * 2), nil
	}, nil)
	d2 := rt.PromiseThen(d1, func(v Value) (Value, error) {
		return Undefined, rt.NewError(TypeError, "boom-%g", v.Float())
	}, nil)
	d3 := rt.PromiseThen(d2, nil, func(v Value) (Value, error) {
		s, err := rt.ToString(v)
		if err != nil {
			return Undefined, err
		}
		return String("caught:" + s), nil
	})
	resolve(Number(21))

	// PromiseReact: result-less reaction and unhandled-rejection suppression.
	var gotVal string
	rt.PromiseReact(d3, func(v Value) error {
		gotVal = v.StringValue()
		return nil
	}, nil)

	// MarkPromiseHandled suppresses unhandled rejection without queuing reactions.
	pRej, _, reject := rt.NewPromise()
	reject(String("ignored"))
	rt.MarkPromiseHandled(pRej)

	afterNative := rt.NativeFunctionCount()
	if afterNative != beforeNative {
		t.Fatalf("PromiseThen/PromiseReact/MarkPromiseHandled allocated %d native function(s)", afterNative-beforeNative)
	}

	if err := rt.RunJobsErr(); err != nil {
		t.Fatalf("RunJobsErr: %v", err)
	}
	if gotVal != "caught:TypeError: boom-42" {
		t.Fatalf("gotVal = %q, want %q", gotVal, "caught:TypeError: boom-42")
	}
	if unhandled != 0 {
		t.Fatalf("unhandled = %d, want 0", unhandled)
	}

	v, err := rt.RunScript("check.js", `ctorHits + "," + speciesHits`)
	if err != nil {
		t.Fatalf("check.js: %v", err)
	}
	if v.StringValue() != "0,0" {
		t.Fatalf("observable hits = %q, want 0,0", v.StringValue())
	}

	// Non-promise arguments are safe no-ops / nil.
	obj := rt.NewObject()
	if rt.PromiseThen(obj, nil, nil) != nil || rt.PromiseThen(nil, nil, nil) != nil {
		t.Fatal("PromiseThen on non-promise returned non-nil")
	}
	rt.PromiseReact(obj, nil, nil)
	rt.PromiseReact(nil, nil, nil)
	rt.MarkPromiseHandled(obj)
	rt.MarkPromiseHandled(nil)
}
