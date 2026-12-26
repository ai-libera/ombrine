package js

import (
	"strings"
	"testing"
	"time"
)

func TestStringSearchBudget(t *testing.T) {
	rt := New()
	rt.SetMemoryLimit(0)
	if _, err := rt.RunScript("setup", `var s = "\u00e9".repeat(4 << 20); s.indexOf("\u00e9")`); err != nil {
		t.Fatal(err)
	}
	rt.SetMemoryLimit(24 << 20)
	for _, src := range []string{`s.indexOf(s)`, `(s+"x".repeat(128)).lastIndexOf(s)`, `s.includes(s)`, `s.split(s)`, `s.replace(s,"")`, `s.replaceAll(s,"")`} {
		v, err := rt.RunScript("search", src)
		if !IsInterrupted(err) {
			t.Errorf("%s returned %v, %v, want memory interruption", src, v, err)
		}
	}
}

func TestStringSearchConversionBudget(t *testing.T) {
	for _, src := range []string{`s.indexOf("z")`, `s.endsWith("z")`, `/z/.test(s)`, `s.split(/z/)`} {
		rt := New()
		s := newFlatString(strings.Repeat("é", 2<<20))
		if err := rt.Global().Set(rt, "s", strVal(s)); err != nil {
			t.Fatal(err)
		}
		rt.SetMemoryLimit(3 << 20)
		_, err := rt.RunScript("search", src)
		if !IsInterrupted(err) || s.u != nil {
			t.Errorf("%s: err=%v, converted=%v", src, err, s.u != nil)
		}
	}
}

func TestStringSearchInterrupt(t *testing.T) {
	rt := New()
	fn, err := rt.RunScript("setup", "String.prototype.indexOf")
	if err != nil {
		t.Fatal(err)
	}
	s := newFlatString(strings.Repeat("é", 8<<20))
	s.units()
	for _, needle := range []*jsString{s, newFlatString("z")} {
		// Call the native directly so the VM cannot deliver the interrupt
		// on the instruction after the search.
		done := make(chan struct{})
		timer := time.AfterFunc(100*time.Microsecond, func() { rt.Interrupt("stop"); close(done) })
		_, err := fn.obj().fn.native(rt, strVal(s), []Value{strVal(needle)}, nil)
		if !timer.Stop() {
			<-done
		}
		rt.ClearInterrupt()
		if !IsInterrupted(err) {
			t.Errorf("needle length %d: %v", needle.n, err)
		}
	}
}

func TestStringSearchBoundaries(t *testing.T) {
	rt := New()
	v, err := rt.RunScript("search", `
 let ok=true;
 for(let c of ["a","é","😀"]) {
  for(let n of [1,32,33,65537]) {
   let p=c.repeat(n)+"b", x="x".repeat(65535), s=x+p+x+p+"!";
   ok &&= s.indexOf(p)===x.length && s.lastIndexOf(p)===2*x.length+p.length &&
    s.lastIndexOf(p, x.length+1)===x.length && s.startsWith(p,x.length) &&
    s.endsWith(p,s.length-1) && s.split(p).join("-")===x+"-"+x+"-!" &&
    s.replaceAll(p,"_")===x+"_"+x+"_!";
  }
 }
 ok && "😀".includes("\ude00") && "😀".startsWith("\ud83d") && "😀".endsWith("\ude00")
 `)
	if err != nil || v != valTrue {
		t.Fatalf("got %v, %v", v, err)
	}
}

func BenchmarkStringSearchShort(b *testing.B) {
	rt := New()
	fn, err := rt.RunScript("setup", "String.prototype.indexOf")
	if err != nil {
		b.Fatal(err)
	}
	for _, c := range []string{"a", "é"} {
		s := newFlatString(strings.Repeat(c, 256) + "end")
		s.units()
		args := []Value{String("end")}
		b.Run(c, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_, err := fn.obj().fn.native(rt, strVal(s), args, nil)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestStringSearchReuse(t *testing.T) {
	rt := New()
	s := newFlatString(strings.Repeat("é", 256))
	sub := newFlatString(strings.Repeat("é", 64))
	s.units()
	sub.units()
	var scan stringSearch
	start := rt.mem.inflight
	for _, pos := range []int{0, 64, 128, 192} {
		i, err := scan.find(rt, s, sub, pos, s.n, false)
		if err != nil || i != pos {
			t.Fatalf("from %d: %d, %v", pos, i, err)
		}
		if got := rt.mem.inflight - start; got != 256 {
			t.Fatalf("reserved %d bytes", got)
		}
	}
	scan.release(rt)
	if rt.mem.inflight != start {
		t.Fatal("scratch charge retained")
	}
}

func TestStringSearchRope(t *testing.T) {
	rt := New()
	// Cross the byte chunk boundary inside a supplementary character,
	// and the rope seam between the two halves of another.
	a := newFlatString(strings.Repeat("a", searchChunk-1) + "😀\xed\xa0\xbd")
	b := newFlatString("\xed\xb8\x80" + strings.Repeat("b", 100))
	s := concatStrings(a, b)
	want := newFlatString("😀😀")
	i, err := rt.searchString(s, want, 0, s.n, false)
	if err != nil || i != searchChunk-1 {
		t.Fatalf("index %d, %v", i, err)
	}
}
