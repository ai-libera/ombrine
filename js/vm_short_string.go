package js

type shortJoins [512]*jsString

// The one-byte append path has its own smaller table. For larger suffixes
// wait for some repetition before reserving space. Store only independent
// immutable results and verify both operands, including after a collision.
func (vm *vm) shortConcat(a, b *jsString) *jsString {
	n, m := a.n, b.n
	if n == 0 || m < 2 || n+m > 48 || !a.ascii || !b.ascii || a.left != nil || b.left != nil {
		return concatStrings(a, b)
	}
	if vm.textJoins == nil {
		if vm.textWarm < 32 {
			vm.textWarm++
			return concatStrings(a, b)
		}
		rt := vm.rt
		if !rt.canChargeFast(allocShortJoins) {
			return concatStrings(a, b)
		}
		rt.alloc(allocShortJoins)
		vm.textJoins = new(shortJoins)
	}
	k := uint32(n)<<26 ^ uint32(m)<<20 ^ uint32(a.s[n-1])<<13 ^ uint32(b.s[0])<<7 ^ uint32(b.s[m-1])
	k ^= uint32(a.s[n/2])<<6 ^ uint32(b.s[m/2])<<10
	slot := &vm.textJoins[k*0x9e3779b9>>23]
	if v := *slot; v != nil && v.n == n+m && v.s[:n] == a.s && v.s[n:] == b.s {
		return v
	}
	v := newFlatStringKnown(a.s+b.s, n+m, true)
	*slot = v
	return v
}
