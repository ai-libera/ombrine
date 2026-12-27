package webapi_test

import (
	"testing"

	"browser/webapi/webapitest"
)

func TestDisconnectedLazyMedia(t *testing.T) {
	e := webapitest.New(t, "<body></body>")
	e.Run(mediaLog + `
 var v=document.createElement("video");
 track(v,"v");
 v.loading="lazy";
 v.src="data:,invalid";
 `)
	e.Advance(0)
	e.Expect("v.currentSrc + log.join()", "")
	e.Run("v.removeAttribute('loading')")
	waitJS(t, e, "log.some(x=>x.startsWith('v:loadstart:'))")
}

func TestLazyMediaVisibility(t *testing.T) {
	for _, tc := range []struct{ name, style, action string }{
		{"scroll", "margin-top:3000px", "scrollTo(0,3000)"},
		{"clip", "height:10px;overflow:hidden;padding:0", "v.parentNode.style.overflow='visible'"},
		{"play", "margin-top:3000px", "v.play().catch(()=>{})"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := webapitest.New(t, "<body><div style='"+tc.style+"'><video muted loading=lazy style='display:block;width:100px;height:80px;margin-top:30px'></video></div>")
			e.Run(mediaLog + `
				var v=document.querySelector("video");
				track(v,"v");
				v.src="data:,invalid";
			`)
			e.Frame()
			e.Advance(0)
			e.Expect("v.currentSrc + log.join()", "")
			e.Run(tc.action)
			e.Frame()
			waitJS(t, e, "log.some(x=>x.startsWith('v:loadstart:'))")
		})
	}
}
