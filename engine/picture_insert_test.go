package engine

import "testing"

func TestPictureInsertionReload(t *testing.T) {
	t.Parallel()
	src, _ := pngDataURL(t, 10, 10)
	tp := newWebPage(t)
	tp.load("data:text/html,<img id=i src='" + src + "'><picture id=p></picture>")
	tp.idle()
	tp.Eval(`window.loads=0;
        var img=document.getElementById("i");
        img.onload=()=>window.loads++;
        document.getElementById("p").appendChild(img)`)
	tp.idle()
	if got := evalJS(tp, "window.loads"); got != "1" {
		t.Errorf("load events after insertion = %s", got)
	}
}
