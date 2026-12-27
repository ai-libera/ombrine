package flex

import (
	"testing"

	"browser/css"
	"browser/layout/fc"
)

func TestColumnPostFlexRatio(t *testing.T) {
	for _, tt := range []struct {
		name string
		mod  func(*css.ComputedStyle)
		want float64
	}{
		{"natural", func(*css.ComputedStyle) {}, 70},
		{"max", func(s *css.ComputedStyle) { s.MaxWidth = css.Px(35) }, 45},
		{"fixed", width(22), 32},
		{"border", func(s *css.ComputedStyle) {
			s.BoxSizing = css.BoxSizingBorderBox
			s.AspectRatio = css.AspectRatio{Ratio: 2, W: 2, H: 1}
		}, 80},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := container(100, 40, dir(css.FlexDirectionColumn), alignItems(css.AlignKeywordFlexStart))
			f := &replacedFake{*newFake(16, 16, 8, flex(1, 1, css.Px(0)), tt.mod)}
			f.ratio = 2
			f.cs.PaddingLeft, f.cs.PaddingTop = css.Px(10), css.Px(10)
			Layout(c, []fc.Item{f})
			checkBox(t, "image", &f.fake, 0, 0, tt.want, 40)
		})
	}
}
