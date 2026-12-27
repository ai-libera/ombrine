package ebook

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"io/fs"
	"strings"
	"testing"
)

func pack(files map[string]string) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, text := range files {
		h := &zip.FileHeader{Name: name, Method: zip.Store}
		if name == "link" {
			h.SetMode(fs.ModeSymlink | 0777)
		}
		if name == "bomb" {
			h.Method = zip.Deflate
		}
		f, e := w.CreateHeader(h)
		if e != nil {
			panic(e)
		}
		if _, e = f.Write([]byte(text)); e != nil {
			panic(e)
		}
	}
	if e := w.Close(); e != nil {
		panic(e)
	}
	return buf.Bytes()
}

func sample() map[string]string {
	return map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="O/package.opf"/></rootfiles></container>`,
		"O/package.opf": `<package><metadata><dc:title>Snow &amp; Sun</dc:title><dc:creator>June</dc:creator></metadata><manifest>
 <item id="b" href="b.xhtml"/><item id="a" href="a.xhtml"/>
 <item id="nav" properties="nav" href="nav.xhtml"/>
 <item id="toc" media-type="application/x-dtbncx+xml" href="toc.ncx"/>
 </manifest><spine toc="toc"><itemref idref="a"/><itemref idref="b"/></spine></package>`,
		"O/nav.xhtml": `<html><nav epub:type="toc"><a href="b.xhtml#sun">Sun</a></nav></html>`,
		"O/toc.ncx":   `<ncx><navMap><navPoint><navLabel><text>Morning</text></navLabel><content src="b.xhtml#sun"/></navPoint></navMap></ncx>`,
		"O/a.xhtml":   `<html><head><link rel="stylesheet" href="../a.css"/></head><body><p class="verse">Snow fell.</p><a href="b.xhtml#sun">Later</a></body></html>`,
		"a.css":       `.verse{text-align:center;background:url(https://example.invalid/x)}`,
		"O/b.xhtml":   `<html><body><p id="sun">The sun came out.</p></body></html>`,
	}
}

func TestSpineGolden(t *testing.T) {
	files := sample()
	for _, label := range []string{"Sun", "Morning"} {
		b, e := Parse(pack(files), false)
		if e != nil {
			t.Fatal(e)
		}
		id := anchor("O/b.xhtml", "sun")
		want := `<section id="` + anchor("O/a.xhtml", "") + `"><div><p style="text-align:center;">Snow fell.</p><a href="#` + id + `">Later</a></div></section><section id="` + anchor("O/b.xhtml", "") + `"><div><p id="` + id + `">The sun came out.</p></div></section>`
		if b.Title != "Snow & Sun" || b.Author != "June" || b.Content != want || b.Outline != `<a href="#`+id+`">`+label+"</a>\n" {
			t.Fatalf("%+v", b)
		}
		delete(files, "O/nav.xhtml")
	}
}

func TestFiction(t *testing.T) {
	var buf bytes.Buffer
	if e := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); e != nil {
		t.Fatal(e)
	}
	data := `<FictionBook><description><title-info><book-title>Snow</book-title></title-info></description><body><section><title><p>Night</p></title><image l:href="#sky"/><a l:href="#n">1</a></section></body><body name="notes"><section id="n"><p>A note.</p></section></body><binary id="sky">` + base64.StdEncoding.EncodeToString(buf.Bytes()) + `</binary></FictionBook>`
	b, e := Parse([]byte(data), true)
	if e != nil || b.Title != "Snow" || !strings.Contains(b.Content, "data:image/png;base64,") || !strings.Contains(b.Outline, "Night") || !strings.Contains(b.Content, "A note.") || strings.Count(b.Content, anchor("book", "n")) != 2 {
		t.Fatalf("%+v %v", b, e)
	}
}

func TestRejectArchive(t *testing.T) {
	for _, name := range []string{"../bad", "bad/../x", "/x", "C:/x", "a\\b", "link", "bomb", strings.Repeat("x/", 33) + "x"} {
		files := sample()
		files[name] = strings.Repeat("0", 256<<10)
		if _, e := Parse(pack(files), false); e == nil {
			t.Errorf("accepted %s", name)
		}
	}
	for _, ref := range []string{"../../x", "%2fetc", "//x", "%2e%2e/../x", "file:///etc"} {
		if s, _ := resolve("O/a", ref); s != "" {
			t.Errorf("accepted %s", ref)
		}
	}
	for _, s := range []string{strings.Repeat("<a>", 100) + strings.Repeat("</a>", 100), `<!DOCTYPE b [<!ENTITY x SYSTEM "file:///x">]><b>&x;</b>`} {
		if _, e := new(budget).parse([]byte(s)); e == nil {
			t.Fatal("accepted invalid XML")
		}
	}
}

func TestActiveContent(t *testing.T) {
	files := sample()
	files["O/b.xhtml"] = `<html><body><form><input/></form><script>bad()</script><a href="javascript:bad()">X</a><img src="https://example.invalid/y"/><div onclick="bad()" style="background:url(x)">Hello</div><a href="https://example.org/">Link</a></body></html>`
	b, e := Parse(pack(files), false)
	if e != nil || !strings.Contains(b.Content, `href="https://example.org/"`) {
		t.Fatal(b, e)
	}
	for _, s := range []string{"bad", "script", "form", "input", "example.invalid", "url(", "onclick"} {
		if strings.Contains(b.Content, s) {
			t.Error(s)
		}
	}
}

func FuzzEPUB(f *testing.F) {
	f.Add([]byte("PK\x03\x04"))
	f.Add(pack(sample()))
	f.Fuzz(func(t *testing.T, data []byte) { Parse(data, false) })
}

func FuzzFB2(f *testing.F) {
	f.Add([]byte("<FictionBook><body><section>Hello</section></body></FictionBook>"))
	f.Fuzz(func(t *testing.T, data []byte) { Parse(data, true) })
}

func BenchmarkOpen5MB(b *testing.B) {
	files := sample()
	files["O/a.xhtml"] = "<html><body>" + strings.Repeat("<p>"+strings.Repeat("Snow fell softly on the bay. ", 20)+"</p>", 8900) + "</body></html>"
	data := pack(files)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, e := Parse(data, false); e != nil {
			b.Fatal(e)
		}
	}
}
