package js

import (
	"testing"
	"time"
)

func TestIteratorConcat(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("concat.js", `
		var out = [];
		out.push(Iterator.concat.name, Iterator.concat.length);
		out.push(JSON.stringify([...Iterator.concat()]));
		out.push(JSON.stringify([...Iterator.concat([1, 2], new Set([3, 4]), (function*(){ yield 5; })())]));
		var h = Iterator.concat([10, 20], [30]);
		out.push(h instanceof Iterator);
		out.push(JSON.stringify(h.map(x => x + 1).take(2).toArray()));

		// Arguments are validated eagerly (@@iterator read upfront), but iterators
		// are opened lazily one by one.
		var log = [];
		function makeIt(name, vals) {
			return {
				get [Symbol.iterator]() {
					log.push("get:" + name);
					return function() {
						log.push("open:" + name);
						var i = 0;
						return {
							next() {
								if (i < vals.length) return { value: vals[i++], done: false };
								return { value: undefined, done: true };
							},
							return() {
								log.push("close:" + name);
								return { value: undefined, done: true };
							}
						};
					};
				}
			};
		}
		var c = Iterator.concat(makeIt("a", [1, 2]), makeIt("b", [3, 4]));
		log.push("created");
		log.push("v:" + c.next().value);
		log.push("ret:" + c.return().done);
		log.push("after:" + c.next().done);
		out.push(log.join(";"));

		// Calling return() on a suspended-start helper (before the first next())
		// must complete immediately without opening or closing any iterable.
		var log0 = [];
		function makeIt0(name) {
			return {
				get [Symbol.iterator]() {
					log0.push("get:" + name);
					return function() {
						log0.push("open:" + name);
						return {
							next() { return { value: 1, done: false }; },
							return() { log0.push("close:" + name); return { value: undefined, done: true }; }
						};
					};
				}
			};
		}
		var c0 = Iterator.concat(makeIt0("x"), makeIt0("y"));
		var r0 = c0.return();
		var n0 = c0.next();
		var rEmpty = Iterator.concat().return();
		out.push(log0.join(";") + ":" + r0.done + "," + (r0.value === undefined) + "," + n0.done + "," + rEmpty.done);

		// Primitives (including strings) and non-iterables throw TypeError.
		for (var bad of ["abc", 1, null, undefined, {}, { [Symbol.iterator]: 42 }]) {
			try { Iterator.concat(bad); out.push("ok"); } catch (e) { out.push(e.name); }
		}
		out.join("|");
	`)
	if err != nil {
		t.Fatalf("concat.js: %v", err)
	}
	want := "concat|0|[]|[1,2,3,4,5]|true|[11,21]|get:a;get:b;created;open:a;v:1;close:a;ret:true;after:true|get:x;get:y:true,true,true,true|TypeError|TypeError|TypeError|TypeError|TypeError|TypeError"
	if v.StringValue() != want {
		t.Fatalf("got  %q\nwant %q", v.StringValue(), want)
	}

	// Re-entrancy throws TypeError.
	v, err = rt.RunScript("reenter.js", `
		var it;
		var src = {
			[Symbol.iterator]() {
				return {
					next() { return it.next(); }
				};
			}
		};
		it = Iterator.concat(src);
		try { it.next(); "ok"; } catch (e) { e.name; }
	`)
	if err != nil {
		t.Fatalf("reenter.js: %v", err)
	}
	if v.StringValue() != "TypeError" {
		t.Fatalf("reenter = %q, want TypeError", v.StringValue())
	}

	// Interruptible on an infinite iterable.
	rt2 := New()
	rt2.SetTimeLimit(100 * time.Millisecond)
	_, err = rt2.RunScript("inf.js", `
		var inf = { [Symbol.iterator]() { return { next() { return { value: 1, done: false }; } }; } };
		Iterator.concat(inf).forEach(() => {});
	`)
	if !IsInterrupted(err) {
		t.Fatalf("infinite concat: got %v, want InterruptedError", err)
	}
}
