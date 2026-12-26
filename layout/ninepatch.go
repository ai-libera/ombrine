package layout

import (
	"image"
	"math"

	"browser/gfx"
	"browser/internal/geom"
)

type patchKey struct {
	shadowKey
	outer geom.Rect // inset shadows only, relative to the compact mask
	size  image.Point
}

// Keep one whole device pixel between the two corners' blur footprints.
// Removing only integer distances preserves the far edges' subpixel phase.
// k already includes spread and device scale. The caller bounds all
// coordinates and radii before the integer conversions here.
func compactMask(k shadowKey, outer geom.Rect, full image.Point, pad int) (patchKey, image.Point, bool) {
	var rx, ry float64
	for _, r := range k.radii {
		rx = max(rx, r.X)
		ry = max(ry, r.Y)
	}
	seam := image.Pt(int(math.Ceil(k.fx+rx))+pad, int(math.Ceil(k.fy+ry))+pad)
	end := image.Pt(int(math.Floor(k.fx+k.w-rx))-pad, int(math.Floor(k.fy+k.h-ry))-pad)
	cut := end.Sub(seam).Sub(image.Pt(1, 1))
	if cut.X < 0 || cut.Y < 0 {
		return patchKey{}, image.Point{}, false
	}
	size := full.Sub(cut)
	if !seam.In(image.Rectangle{Max: size}) || int64(size.X)*int64(size.Y) > int64(min(shadowMaskMaxPx, 256<<10)) {
		return patchKey{}, image.Point{}, false
	}
	k.w -= float64(cut.X)
	k.h -= float64(cut.Y)
	if !outer.Empty() {
		outer.Max.X -= float64(cut.X)
		outer.Max.Y -= float64(cut.Y)
	}
	return patchKey{k, outer, size}, seam, true
}

func (k patchKey) render() *image.Alpha {
	path := roundRectPath(geom.RectXYWH(k.fx, k.fy, k.w, k.h), k.radii)
	rule := gfx.NonZero
	if !k.outer.Empty() {
		// Inverting after antialiasing can round half-covered pixels differently.
		ring := gfx.NewPath()
		ring.Rect(k.outer.Min.X, k.outer.Min.Y, k.outer.W(), k.outer.H())
		ring.Append(path, geom.Identity)
		path, rule = ring, gfx.EvenOdd
	}
	mask := gfx.RasterizeMask(path, geom.Identity, rule, image.Rectangle{Max: k.size})
	gfx.BlurAlpha(mask, k.sigma)
	return mask
}
