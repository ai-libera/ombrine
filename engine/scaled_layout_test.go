package engine

import (
	"strings"
	"testing"
)

func TestScaledInternalLines(t *testing.T) {
	for _, css := range []string{internalMobileCSS, settingsLayoutCSS, ntpCSS} {
		for _, fixed := range []string{"line-height:24px", "line-height:22px", "line-height:16px"} {
			if strings.Contains(css, fixed) {
				t.Errorf("fixed text spacing %s", fixed)
			}
		}
	}
}

func TestScaledTileLineBox(t *testing.T) {
	tp := loadPage(t, "<style>"+ntpCSS+"</style>"+`<div class="tile"><span class="t" id="caption">First<br>Second</span></div>`)
	for _, f := range []float64{1, 1.3, 2} {
		tp.SetMediaPrefs(MediaPrefs{FontScale: f})
		tp.idle()
		wantJS(t, tp, `(function(){let c=getComputedStyle(document.getElementById("caption"));return parseFloat(c.lineHeight)>=1.2*parseFloat(c.fontSize)})()`, "true")
	}
}
