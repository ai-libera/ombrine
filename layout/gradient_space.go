package layout

import (
	"image/color"
	"math"
	"sort"

	"browser/css"
	"browser/gfx"
)

// Reduce the phase before counting periods. At huge offsets adding one
// to a floating-point period index may leave it unchanged.
func gradientPeriods(first, period float64) (float64, int) {
	start := math.Mod(first, period)
	if start > 0 {
		start -= period
	}
	// Callers discard periods <= 1e-6.
	return start, max(1, int(math.Ceil((1-start)/period)))
}

// Calculate both sides of each seam identically to keep offsets ordered.
func repeatPosition(start, period float64, k int, pos float64) float64 {
	if pos == period {
		return start + float64(k+1)*period
	}
	return min(start+float64(k)*period+pos, start+float64(k+1)*period)
}

const maxGradSpaceSamples = 2048

type gradientInterval struct {
	a, b     float64
	span     css.ColorSpan
	exponent float64
}

func hintExponent(a, b, hint float64) float64 {
	if math.IsNaN(hint) {
		return 1
	}
	// Normalization can round an interior hint onto either endpoint.
	h := (hint - a) / (b - a)
	switch {
	case !(h > 0):
		return 0
	case h >= 1:
		return math.Inf(1)
	}
	return math.Log(.5) / math.Log(h)
}

// sampleGradient keeps both sides of discontinuities and interpolates
// before clipping, including when a transition hint lies outside the box.
func sampleGradient(ss []resolvedStop, repeating bool, space, hue string) []gfx.GradientStop {
	first, last := ss[0], ss[len(ss)-1]
	period, start, count := 0.0, 0.0, 1
	if repeating {
		period = last.pos - first.pos
		if !(period > 1e-6) || math.IsInf(period, 0) {
			return []gfx.GradientStop{{Color: nrgba(last.col)}}
		}
		start, count = gradientPeriods(first.pos, period)
		for i := range ss {
			ss[i].pos -= first.pos
		}
	}
	// Fold hints into the preceding color. CSS limits the list to 512
	// entries (up to 1024 colors after double positions are expanded).
	segs := make([]gradientInterval, 0, len(ss)-1)
	a, hint := ss[0], math.NaN()
	for _, b := range ss[1:] {
		if b.hint {
			hint = b.pos
			continue
		}
		segs = append(segs, gradientInterval{a.pos, b.pos, css.NewColorSpan(a.col, b.col, space, hue), hintExponent(a.pos, b.pos, hint)})
		a, hint = b, math.NaN()
	}
	if len(segs) == 0 {
		return []gfx.GradientStop{{Color: nrgba(first.col)}}
	}
	var out []gfx.GradientStop
	push := func(x float64, c color.NRGBA) {
		if n := len(out); n > 0 && out[n-1].Offset == x && out[n-1].Color == c {
			return
		}
		out = append(out, gfx.GradientStop{Offset: x, Color: c})
	}
	// Reserve four stops for constant extensions and three per interval.
	// If even the endpoints don't fit, sample the entire domain uniformly
	// instead of truncating the repeats and leaving a solid tail.
	budget := (maxGradSpaceSamples - 4) / len(segs) / count
	if budget < 3 {
		for i := 0; i < maxGradSpaceSamples; i++ {
			x := float64(i) / (maxGradSpaceSamples - 1)
			u := x
			if repeating {
				u = math.Mod(x-start, period)
				if x == 1 && u == 0 {
					u = period
				}
			}
			j := sort.Search(len(segs), func(j int) bool { return segs[j].b >= u })
			// Preserve the padded edge even when sampling uniformly.
			if !repeating && x == 1 {
				for j+1 < len(segs) && segs[j+1].b == 1 {
					j++
				}
				if j < len(segs) && segs[j].a == 1 && segs[j].b == 1 {
					push(x, nrgba(segs[j].span.At(1)))
					continue
				}
			}
			if j == len(segs) {
				push(x, nrgba(last.col))
				continue
			}
			s := segs[j]
			if !repeating && u < first.pos {
				push(x, nrgba(first.col))
				continue
			}
			if u <= s.a {
				push(x, nrgba(s.span.At(0)))
				continue
			}
			t := (u - s.a) / (s.b - s.a)
			push(x, nrgba(s.span.At(math.Pow(t, s.exponent))))
		}
		return out
	}
	if !repeating && first.pos > 0 {
		push(0, nrgba(first.col))
		push(min(1, first.pos), nrgba(first.col))
	}
	for k := 0; k < count; k++ {
		for _, s := range segs {
			a, b := s.a, s.b
			if repeating {
				a = repeatPosition(start, period, k, a)
				b = repeatPosition(start, period, k, b)
			}
			// A final hard stop supplies the color outside a radial gradient.
			// A new repeat at the same position would introduce a seam.
			if b < 0 || a > 1 || a == 1 && (repeating || b > 1) {
				continue
			}
			if a == b {
				push(a, nrgba(s.span.At(0)))
				push(b, nrgba(s.span.At(1)))
				continue
			}
			lo, hi := max(0, a), min(1, b)
			if s.exponent == 0 || math.IsInf(s.exponent, 1) {
				// Coincident hints require a jump at the endpoint.
				c0, c1 := nrgba(s.span.At(0)), nrgba(s.span.At(1))
				if s.exponent == 0 {
					if lo == a {
						push(lo, c0)
					}
					push(lo, c1)
					push(hi, c1)
				} else {
					push(lo, c0)
					push(hi, c0)
					if hi == b {
						push(hi, c1)
					}
				}
				continue
			}
			steps := min(budget-1, max(16, int(math.Ceil((hi-lo)*256))))
			for i := 0; i <= steps; i++ {
				x := lo + (hi-lo)*float64(i)/float64(steps)
				if i == steps {
					x = hi
				}
				t := (x - a) / (b - a)
				push(x, nrgba(s.span.At(math.Pow(t, s.exponent))))
			}
		}
	}
	if !repeating && last.pos < 1 {
		push(max(0, last.pos), nrgba(last.col))
		push(1, nrgba(last.col))
	}
	return out
}
