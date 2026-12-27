package engine

import "testing"

func TestFrameMediaAfterResize(t *testing.T) {
	t.Parallel()
	s := newServer(t, map[string]string{
		"/": `<!doctype html><iframe src="/child" style="width:0;height:0"></iframe>
<script>
onload = function() {
  const f = document.querySelector("iframe"), d = f.contentDocument;
  const style = d.defaultView.getComputedStyle(d.body);
  const values = [style.textTransform];
  f.style.width = f.style.height = "100px";
  values.push(style.textTransform);
  f.style.width = f.style.height = "0";
  values.push(style.textTransform);
  console.log(values.join());
};
</script>`,
		"/child": `<!doctype html><style>
@media (min-width: 1em) and (min-height: 1em) { body { text-transform: uppercase } }
</style><body>`,
	})
	tp := newWebPage(t)
	tp.load(s.URL + "/")
	if got := logsJoined(tp); got != "none,uppercase,none" {
		t.Fatalf("computed styles during resize: %q", got)
	}
}
