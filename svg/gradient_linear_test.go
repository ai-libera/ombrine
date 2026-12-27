package svg

import (
	"image/color"
	"testing"
)

func TestGradientLinearRGB(t *testing.T) {
	for _, extra := range []string{"", `<stop offset="1" stop-color="red"/>`} {
		img := render(t, `<svg xmlns="http://www.w3.org/2000/svg" width="101" height="10">
 <linearGradient id="g" color-interpolation="linearRGB">
 <stop stop-color="black"/><stop offset="1" stop-color="white"/>`+extra+`
 </linearGradient><rect width="101" height="10" fill="url(#g)"/></svg>`, 0, 0)
		wantPx(t, img, 50, 5, color.NRGBA{188, 188, 188, 255}, 1)
	}
}
