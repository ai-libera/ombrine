package gfx

import "image"

// FillMaskPatch paints a device-space alpha mask into dst, repeating the
// column and row at seam to fill the extra space. The caller must keep
// mask immutable through Flush. Vector sinks need the original geometry.
func (c *Canvas) FillMaskPatch(mask *image.Alpha, seam image.Point, dst image.Rectangle, paint Paint) bool {
	if c.vec != nil || mask == nil || !seam.In(mask.Rect) || dst.Empty() ||
		dst.Dx() < mask.Rect.Dx() || dst.Dy() < mask.Rect.Dy() {
		return false
	}
	if c.rec != nil {
		pt := c.recPaint(paint)
		c.recDraw(func(c *Canvas) { c.FillMaskPatch(mask, seam, dst, pt) }, dst, false,
			c.rec.bufBytes(mask, len(mask.Pix))+paintBytes(paint))
		return true
	}
	c.paint(coverage{bounds: dst, emit: func(box image.Rectangle, fn spanFunc) {
		box = box.Intersect(dst)
		if box.Empty() {
			return
		}
		// Expand only the clipped scanline. All middle rows share it.
		offset := dst.Min.Sub(mask.Rect.Min)
		start := seam.Add(offset)
		extra := dst.Size().Sub(mask.Rect.Size())
		left := max(0, min(box.Dx(), start.X-box.Min.X))
		right := max(left, min(box.Dx(), start.X+extra.X+1-box.Min.X))
		row := c.ringRow(box.Dx())
		last := -1
		for y := box.Min.Y; y < box.Max.Y; y++ {
			if c.shouldStop(len(row)) {
				return
			}
			sy := y - offset.Y - min(extra.Y, max(0, y-start.Y))
			pos := mask.PixOffset(mask.Rect.Min.X, sy)
			if pos != last {
				last = pos
				src := mask.Pix[pos : pos+mask.Rect.Dx()]
				x := box.Min.X - dst.Min.X
				if left > 0 {
					copy(row[:left], src[x:])
				}
				mid := src[seam.X-mask.Rect.Min.X]
				for i := left; i < right; i++ {
					row[i] = mid
				}
				if right < len(row) {
					copy(row[right:], src[x+right-extra.X:])
				}
			}
			fn(y, box.Min.X, row)
		}
	}}, paint)
	return true
}
