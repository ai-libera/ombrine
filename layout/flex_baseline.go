package layout

// ColumnBaseline maps a vertical root's logical line baseline back to
// physical x. Vertical-lr lines have already been mirrored by layoutVertical.
func (it *item) ColumnBaseline(last bool) (width, x float64, ok bool) {
	b := it.b
	if b.vert != vertLR && b.vert != vertRL {
		return 0, 0, false
	}
	baseline := firstBaselineMode
	if last {
		baseline = lastBaselineMode
	}
	y, ok := baseline(b, true)
	if !ok {
		return b.W, b.W / 2, true
	}
	return b.W, b.W - b.border.Right - b.padding.Right - y, true
}
