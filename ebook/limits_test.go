package ebook

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"runtime"
	"strings"
	"testing"
)

func TestBookXML(t *testing.T) {
	eq := strings.Repeat("=", 400)
	files := sample()
	files["O/a.xhtml"] = "<html><body><!--<p " + eq + "--><?demo " + eq + "?><pre>" + eq + "</pre><p><![CDATA[<a " + eq + "]]></p><p title='>" + eq + "'>ok</p></body></html>"
	if b, e := Parse(pack(files), false); e != nil || strings.Count(b.Content, eq) != 2 {
		t.Errorf("missing text, error %v", e)
	}
	for _, tail := range []string{"", "/>"} {
		if _, e := new(budget).parse([]byte("<a title='>'" + strings.Repeat(" x='1'", 300) + tail)); e == nil {
			t.Error("accepted excess attributes")
		}
	}
}

func TestBookAllocations(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		limit         uint64
	}{
		{"titles", "<description>" + strings.Repeat("<book-title>", 40) + strings.Repeat("x", 1<<20) + strings.Repeat("</book-title>", 40) + "</description>", 24 << 20},
		{"binary", "<binary>" + strings.Repeat("A ", 2<<20) + "</binary>", 48 << 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte("<FictionBook>" + tc.content + "<body>Text</body></FictionBook>")
			var start, end runtime.MemStats
			runtime.ReadMemStats(&start)
			book, err := Parse(data, true)
			if err != nil || !strings.Contains(book.Content, "Text") {
				t.Fatal("lost body", err)
			}
			runtime.ReadMemStats(&end)
			n := end.TotalAlloc - start.TotalAlloc
			t.Logf("allocated %d bytes", n)
			if n > tc.limit {
				t.Errorf("allocated %d bytes, limit %d", n, tc.limit)
			}
		})
	}
}

func TestBookImageLimits(t *testing.T) {
	var buf bytes.Buffer
	if e := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); e != nil {
		t.Fatal(e)
	}
	raw := buf.Bytes()
	// Insert an animation control chunk after IHDR.
	chunk := make([]byte, 20)
	binary.BigEndian.PutUint32(chunk, 8)
	copy(chunk[4:], "acTL")
	binary.BigEndian.PutUint32(chunk[8:], 2)
	binary.BigEndian.PutUint32(chunk[16:], crc32.ChecksumIEEE(chunk[4:16]))
	anim := bytes.Join([][]byte{raw[:33], chunk, raw[33:]}, nil)
	b := builder{images: map[string]string{}}
	b.image("animated", anim)
	b.image("large", append(bytes.Clone(raw), make([]byte, 2<<20)...))
	b.pixels = 11999997
	b.image("pixels", raw)
	b.pixels = 12000000
	b.image("full", raw)
	b.pixels = 0
	b.encoded = 5 << 20
	b.image("bytes", raw)
	if len(b.images) != 0 {
		for name := range b.images {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestBookOutlineLimit(t *testing.T) {
	title := strings.Repeat("&amp;", 500)
	data := "<FictionBook><body>" + strings.Repeat("<section><title>"+title+"</title></section>", 150) + "</body></FictionBook>"
	b, e := Parse([]byte(data), true)
	if e != nil || len(b.Outline) < 250<<10 || len(b.Outline) > 256<<10 || !strings.HasSuffix(b.Outline, "</a>\n") {
		t.Fatalf("outline %d, %v", len(b.Outline), e)
	}
}

func TestBookFormatting(t *testing.T) {
	files := sample()
	files["a.css"] = "/* start */ .verse{FONT-STYLE:ITALIC}.verse{text-align:center}"
	files["O/b.xhtml"] = "<html><body><p>A <cite>book</cite>.</p></body></html>"
	b, e := Parse(pack(files), false)
	if e != nil || !strings.Contains(b.Content, "font-style:italic;text-align:center;") || !strings.Contains(b.Content, "A <cite>book</cite>.") {
		t.Fatal(b.Content, e)
	}
}

func TestBookDirectoryLimits(t *testing.T) {
	files := map[string]string{}
	for i := range maxEntries + 1 {
		files[fmt.Sprint(i)] = ""
	}
	if directory(pack(files)) {
		t.Error("too many entries")
	}
	data := pack(map[string]string{"a": "", "b": ""})
	binary.LittleEndian.PutUint16(data[len(data)-12:], 1)
	if directory(data) {
		t.Error("false entry count")
	}
	files = map[string]string{}
	for i := range 6 {
		files[fmt.Sprint(i)] = ""
	}
	data = pack(files)
	for j := int(binary.LittleEndian.Uint32(data[len(data)-6:])); j < len(data)-22; j += 47 {
		binary.LittleEndian.PutUint32(data[j+20:], 50000)
		binary.LittleEndian.PutUint32(data[j+24:], maxEntry)
	}
	if _, e := openArchive(data); e == nil {
		t.Error("expanded total")
	}
}
