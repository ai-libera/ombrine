package engine

import (
	"runtime"
	"testing"
)

func TestMobileFontScale(t *testing.T) {
	tp := loadPage(t, `<style>body{font:16px sans-serif}#d{width:100px;font:-apple-system-body}</style><div id=d>Text</div>`)
	tp.Eval("var initialDPR=devicePixelRatio")
	q := `[getComputedStyle(document.body).fontSize,getComputedStyle(d).fontSize,getComputedStyle(d).width,devicePixelRatio===initialDPR]`
	tp.SetMediaPrefs(MediaPrefs{FontScale: 2})
	tp.idle()
	if runtime.GOOS == "ios" {
		wantJS(t, tp, q, `["16px","34px","100px",true]`)
	} else {
		wantJS(t, tp, q, `["32px","32px","100px",true]`)
	}
	tp.SetMediaPrefs(MediaPrefs{})
	tp.idle()
	wantJS(t, tp, "getComputedStyle(document.body).fontSize", `"16px"`)
}
