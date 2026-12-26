package css

import (
	"testing"
	"unsafe"
)

func TestInvalidationSetSize(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("64-bit layout")
	}
	if sz := unsafe.Sizeof(InvalidationSet{}); sz > 48 {
		t.Errorf("unsafe.Sizeof(InvalidationSet{}) = %d, want <= 48", sz)
	}
	if sz := unsafe.Sizeof(FeatureFilter{}); sz > 8 {
		t.Errorf("unsafe.Sizeof(FeatureFilter{}) = %d, want <= 8", sz)
	}
}

func TestFeatureFilterIsolation(t *testing.T) {
	// Ensure copying/merging invalidation sets and RuleSubjects does not
	// alias mutable FeatureFilter maps between unrelated selectors.
	s := ParseStylesheet(`
		.a .target { color: red; }
		.b .target { color: blue; }
		.a .other { color: green; }
		.p1:has(.x) .u { color: red; }
		.p2:has(.y) .v { color: blue; }
		.s1 ~ .t1 { color: red; }
		.s2 + .t2 { color: blue; }
		.c1 > * { color: red; }
		.c2 * { color: blue; }
	`, "", OriginAuthor)

	rf := NewRuleFeatureSet()
	rf.AddSheet(s)

	setA := rf.ForClass("a")
	setB := rf.ForClass("b")
	if setA == nil || setB == nil {
		t.Fatal("missing class sets")
	}
	if !setA.Desc.HasClass("target") || !setA.Desc.HasClass("other") {
		t.Errorf(".a desc should have target and other")
	}
	if !setB.Desc.HasClass("target") || setB.Desc.HasClass("other") {
		t.Errorf(".b desc leaked .other: HasClass(other)=%v", setB.Desc.HasClass("other"))
	}

	c1 := rf.ForClass("c1")
	c2 := rf.ForClass("c2")
	if !c1.Desc.All() || c1.Desc.MaxDepth() != 1 {
		t.Errorf(".c1 desc All=%v MaxDepth=%d, want true, 1", c1.Desc.All(), c1.Desc.MaxDepth())
	}
	if !c2.Desc.All() || c2.Desc.MaxDepth() != 0 {
		t.Errorf(".c2 desc All=%v MaxDepth=%d, want true, 0", c2.Desc.All(), c2.Desc.MaxDepth())
	}

	s1 := rf.ForClass("s1")
	s2 := rf.ForClass("s2")
	if s1.SibMax != SibAll || !s1.Sib.HasClass("t1") || s1.Sib.HasClass("t2") {
		t.Errorf(".s1 sib wrong: max=%d t1=%v t2=%v", s1.SibMax, s1.Sib.HasClass("t1"), s1.Sib.HasClass("t2"))
	}
	if s2.SibMax != 1 || !s2.Sib.HasClass("t2") || s2.Sib.HasClass("t1") {
		t.Errorf(".s2 sib wrong: max=%d t2=%v t1=%v", s2.SibMax, s2.Sib.HasClass("t2"), s2.Sib.HasClass("t1"))
	}

	// Merging two RuleSubjects must not mutate the source filter.
	rs1, ok1 := RuleSubjectsOf(s.Rules[:1])
	rs2, ok2 := RuleSubjectsOf(s.Rules[2:3])
	if !ok1 || !ok2 {
		t.Fatal("RuleSubjectsOf failed")
	}
	rs1.Merge(&rs2)
	if !rs1.Subj.HasClass("target") || !rs1.Subj.HasClass("other") {
		t.Errorf("merged RuleSubjects missing classes")
	}
	if rs2.Subj.HasClass("target") {
		t.Errorf("source RuleSubjects mutated by Merge")
	}
}
