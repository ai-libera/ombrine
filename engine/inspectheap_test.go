package engine

import (
	"strings"
	"testing"
)

func TestInspectHeapBuffers(t *testing.T) {
	t.Parallel()
	target := loadPage(t, `<script>
	const buffers=[];
	for (let i=0; i<6; i++) buffers.push(new Uint8Array(256*1024));
	var session={packet:new ArrayBuffer(23)};
	let reads=0;
	Object.defineProperty(globalThis,"expensive",{get(){reads++;},enumerable:true});
	</script>`)
	tp := newInspectPage(t, fakeInspectHost{"t": {page: target.Page}}, "tab=t&view=memory")
	waitText(t, tp, "memory", "Heap snapshot")
	snapshot := func() { ipAct(tp, formWith("op", "memory"), nil, "cmd=heap") }
	if strings.Contains(docText(tp), "Buffer paths") {
		t.Fatal("buffer paths without an explicit request")
	}
	snapshot()
	waitText(t, tp, "sample", "Buffer paths")
	text := docText(tp)
	for _, want := range []string{"buffers[5] → Uint8Array → 256 KiB", "globalThis.session.packet → ArrayBuffer → 23 B", "Sample from selected globals"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in snapshot %q", want, text)
		}
	}
	wantJS(t, target, `(buffers.length=0,session.packet=null,reads)`, "0")
	if !strings.Contains(docText(tp), "buffers[5]") {
		t.Fatal("existing snapshot changed with the page")
	}
	snapshot()
	waitText(t, tp, "refresh", "No buffers in this sample.")
	ipAct(tp, formWith("op", "memory"), nil, "cmd=clear")
	if strings.Contains(docText(tp), "Buffer paths") || strings.Contains(tp.url(), "buffers") {
		t.Fatal("buffer paths persisted after clear")
	}
}
