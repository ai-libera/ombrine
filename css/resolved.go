package css

import "sort"

// SerializeShorthand serializes the shorthand property name from the
// values of its longhands (keyed by longhand name), the way
// ComputedStyle.GetPropertyValue does for shorthands. It lets callers
// (getComputedStyle) substitute resolved longhand values first. It
// returns "" when name is not a shorthand or the values cannot be
// represented by it.
func SerializeShorthand(name string, longhands map[string]string) string {
	d := lookupProp(name)
	if d == nil || !d.isShorthand() {
		return ""
	}
	return serializeComputedShorthand(d.name, longhands, nil)
}

// ComputedLonghands returns the public longhands with computed storage,
// including logical properties backed by a physical longhand.
func ComputedLonghands() []string {
	ensureInit()
	var names []string
	for _, d := range propTable[1:] {
		if d.isShorthand() || internalProps[d.name] {
			continue
		}
		if d.ignored {
			ld := logicalDefs[d.id]
			if ld == nil || propTable[ld.phys[0]].ignored {
				continue
			}
		}
		names = append(names, d.name)
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := names[i], names[j]
		if (a[0] == '-') != (b[0] == '-') {
			return b[0] == '-'
		}
		return a < b
	})
	return names
}
