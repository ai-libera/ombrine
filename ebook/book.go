package ebook

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"html"
	"net/url"
	"strings"

	"browser/imagecodec"
)

// Book contains display metadata and safe HTML for the viewer.
type Book struct {
	Title, Author, Outline, Content string
}

type builder struct {
	Book
	budget
	a                              archive
	body, toc                      strings.Builder
	images                         map[string]string
	styles                         map[string]map[string]string
	pixels, encoded, rules, probes int
	fb                             bool
}

func Parse(data []byte, fb2 bool) (Book, error) {
	if len(data) > maxFile {
		return Book{}, errBook
	}
	b := builder{fb: fb2, images: map[string]string{}, styles: map[string]map[string]string{}}
	var e error
	if fb2 {
		e = b.fiction(data)
	} else {
		e = b.epub(data)
	}
	if e != nil || b.body.Len() == 0 || b.body.Len() > 12<<20 || b.toc.Len() > 256<<10 || len(b.Title)+len(b.Author) > 8192 {
		return Book{}, errBook
	}
	b.Content = b.body.String()
	b.Outline = b.toc.String()
	return b.Book, nil
}

func (b *builder) document(name string) (*node, error) {
	raw, e := b.a.read(name)
	if e != nil {
		return nil, e
	}
	return b.parse(raw)
}

func has(s, key string) bool {
	for v := range strings.FieldsSeq(s) {
		if v == key {
			return true
		}
	}
	return false
}

func (b *builder) epub(data []byte) error {
	a, e := openArchive(data)
	if e != nil {
		return e
	}
	b.a = a
	root, e := b.document("META-INF/container.xml")
	if e != nil {
		return e
	}
	var opf string
	root.walk(func(n *node) {
		if n.tag == "rootfile" && opf == "" {
			opf, _ = resolve("", n.attr("full-path"))
		}
	})
	pkg, e := b.document(opf)
	if e != nil || pkg.tag != "package" {
		return errBook
	}
	items := map[string]string{}
	var spine []string
	var nav, ncx, cover, coverID string
	pkg.walk(func(n *node) {
		switch n.tag {
		case "title":
			if b.Title == "" {
				b.Title = b.label(n, 8192)
			}
		case "creator":
			if b.Author == "" {
				b.Author = b.label(n, 8192)
			}
		case "meta":
			if n.attr("name") == "cover" {
				coverID = n.attr("content")
			}
		case "item":
			name, _ := resolve(opf, n.attr("href"))
			items[n.attr("id")] = name
			if has(n.attr("properties"), "nav") {
				nav = name
			}
			if has(n.attr("properties"), "cover-image") {
				cover = name
			}
			if n.attr("media-type") == "application/x-dtbncx+xml" {
				ncx = name
			}
		case "itemref":
			spine = append(spine, n.attr("idref"))
		}
	})
	if len(spine) == 0 || len(spine) > 512 {
		return errBook
	}
	if cover == "" && coverID != "" {
		cover = items[coverID]
	}
	if cover != "" {
		b.picture(cover, "")
	}
	if nav != "" {
		b.navigation(nav, false)
	}
	if b.toc.Len() == 0 && ncx != "" {
		b.navigation(ncx, true)
	}
	fallback := b.toc.Len() == 0
	seen := map[string]bool{}
	for i, id := range spine {
		name := items[id]
		if name == "" || seen[name] {
			return errBook
		}
		seen[name] = true
		doc, e := b.document(name)
		if e != nil || doc.tag != "html" {
			return errBook
		}
		title := fmt.Sprint(i + 1)
		styles := map[string]string{}
		for _, c := range doc.children {
			if c.tag == "head" {
				c.walk(func(n *node) {
					switch n.tag {
					case "title":
						title = b.label(n, 1024)
					case "style":
						b.addRules(styles, b.label(n, 256<<10))
					case "link":
						if has(n.attr("rel"), "stylesheet") {
							s, _ := resolve(name, n.attr("href"))
							b.sheet(styles, s)
						}
					}
				})
			}
		}
		if fallback {
			b.entry(name, "", title)
		}
		for _, c := range doc.children {
			if c.tag == "body" {
				b.body.WriteString(`<section id="` + anchor(name, "") + `">`)
				b.render(c, name, styles)
				b.body.WriteString("</section>")
			}
		}
	}
	return nil
}

// Fragment names are local to a spine member, even for repeated IDs.
func anchor(name, id string) string {
	sum := sha256.Sum256([]byte(name + "\x00" + id))
	return fmt.Sprintf("bk%x", sum[:12])
}

func (b *builder) entry(name, id, title string) {
	if name == "" || title == "" || len(title) > 1024 || b.toc.Len() >= 256<<10 {
		return
	}
	entry := `<a href="#` + anchor(name, id) + `">` + html.EscapeString(title) + "</a>\n"
	if len(entry) <= 256<<10-b.toc.Len() {
		b.toc.WriteString(entry)
	}
}

func (b *builder) navigation(name string, ncx bool) {
	doc, e := b.document(name)
	if e != nil {
		return
	}
	var toc *node
	doc.walk(func(n *node) {
		if ncx && n.tag == "navMap" || !ncx && n.tag == "nav" && has(n.attr("type"), "toc") {
			toc = n
		}
	})
	if toc == nil {
		return
	}
	toc.walk(func(n *node) {
		if !ncx && n.tag == "a" {
			dest, id := resolve(name, n.attr("href"))
			b.entry(dest, id, b.label(n, 1024))
		}
		if ncx && n.tag == "navPoint" {
			var label, ref string
			for _, c := range n.children {
				if c.tag == "navLabel" {
					label = b.label(c, 1024)
				}
				if c.tag == "content" {
					ref = c.attr("src")
				}
			}
			dest, id := resolve(name, ref)
			b.entry(dest, id, label)
		}
	})
}

func (b *builder) fiction(data []byte) error {
	doc, e := b.parse(data)
	if e != nil || doc.tag != "FictionBook" {
		return errBook
	}
	var cover string
	for _, c := range doc.children {
		switch c.tag {
		case "description":
			c.walk(func(n *node) {
				switch n.tag {
				case "book-title":
					b.Title = b.label(n, 8192)
				case "author":
					if b.Author == "" {
						var author strings.Builder
						for _, v := range n.children {
							if v.tag == "first-name" || v.tag == "last-name" || v.tag == "nickname" {
								part := b.label(v, 8192)
								if part == "" {
									continue
								}
								if author.Len()+len(part)+1 > 8192 {
									break
								}
								if author.Len() > 0 {
									author.WriteByte(' ')
								}
								author.WriteString(part)
							}
						}
						b.Author = author.String()
					}
				case "coverpage":
					n.walk(func(v *node) {
						if v.tag == "image" {
							cover = v.attr("href")
						}
					})
				}
			})
		case "binary":
			if raw := binaryImage(c); raw != nil {
				b.image("#"+c.attr("id"), raw)
			}
		}
	}
	if cover != "" {
		b.picture(cover, "")
	}
	for _, c := range doc.children {
		if c.tag == "body" {
			b.render(c, "book", nil)
		}
	}
	return nil
}

func binaryImage(n *node) []byte {
	var data []byte
	if !n.collect(func(text string) bool {
		for i := 0; i < len(text); i++ {
			switch text[i] {
			case ' ', '\r', '\n', '\t':
				continue
			}
			if len(data) >= 3<<20 {
				return false
			}
			data = append(data, text[i])
		}
		return true
	}) || len(data) == 0 {
		return nil
	}
	size, e := base64.StdEncoding.Decode(data, data)
	if e != nil {
		return nil
	}
	return data[:size]
}

// PNG and APNG share a format name. Check chunk boundaries so compressed
// pixel data containing the same four letters cannot hide a still image.
func animatedPNG(raw []byte) bool {
	for i := 8; i <= len(raw)-12; {
		if string(raw[i+4:i+8]) == "acTL" {
			return true
		}
		size := binary.BigEndian.Uint32(raw[i:])
		if size > uint32(len(raw)-i-12) {
			break
		}
		i += int(size) + 12
	}
	return false
}

// Only single-frame raster decoders; bound both decoded area and the
// encoded data retained by the generated document.
func (b *builder) image(name string, raw []byte) {
	if len(raw) > 2<<20 || b.encoded+len(raw) > 5<<20 {
		return
	}
	remaining := 12000000 - b.pixels
	if remaining <= 0 || b.probes >= maxEntries {
		return
	}
	switch imagecodec.Sniff(raw) {
	case imagecodec.FormatPNG:
		if animatedPNG(raw) {
			return
		}
	case imagecodec.FormatJPEG:
	default:
		return
	}
	b.probes++
	cfg, format, e := imagecodec.DecodeConfig(bytes.NewReader(raw), imagecodec.Limits{MaxWidth: 4096, MaxHeight: 4096, MaxPixels: int64(remaining), MaxInputBytes: 2 << 20})
	if e != nil {
		return
	}
	b.pixels += cfg.Width * cfg.Height
	b.encoded += len(raw)
	b.images[name] = "data:image/" + format + ";base64," + base64.StdEncoding.EncodeToString(raw)
}

// Escape in chunks so a single long text node cannot expand far past
// the document limit. Escaping replaces only single-byte ASCII characters.
func (b *builder) text(s string) {
	for len(s) > 0 && b.body.Len() <= 12<<20 {
		n := min(len(s), 32<<10)
		b.body.WriteString(html.EscapeString(s[:n]))
		s = s[n:]
	}
}

func (b *builder) picture(name, alt string) {
	if _, ok := b.images[name]; !ok && !b.fb {
		b.images[name] = ""
		if f := b.a[name]; f != nil && f.UncompressedSize64 <= 2<<20 {
			if raw, e := b.a.read(name); e == nil {
				b.image(name, raw)
			}
		}
	}
	if src := b.images[name]; src != "" {
		b.body.WriteString(`<img src="`)
		b.body.WriteString(src)
		b.body.WriteString(`" alt="`)
		b.text(alt)
		b.body.WriteString(`">`)
	} else {
		b.text(alt)
	}
}

func (b *builder) render(n *node, base string, styles map[string]string) {
	out := &b.body
	if out.Len() > 12<<20 {
		return
	}
	tag := n.tag
	switch tag {
	case "":
		b.text(n.text)
		return
	case "script", "style", "iframe", "object", "svg", "math", "form", "button", "textarea", "select", "head", "binary":
		return
	case "img", "image":
		src := n.attr("href")
		if !b.fb {
			src, _ = resolve(base, n.attr("src"))
		}
		b.picture(src, n.attr("alt"))
		return
	case "title":
		if b.fb {
			tag = "h2"
		} else {
			return
		}
	case "subtitle":
		tag = "h3"
	case "emphasis":
		tag = "em"
	case "v":
		tag = "p"
	case "empty-line", "br":
		out.WriteString("<br>")
		return
	case "cite", "q", "abbr", "u", "s", "del", "ins", "ruby", "rt", "mark", "time":
	case "a", "div", "section", "p", "span", "em", "i", "b", "strong", "small", "sup", "sub", "h1", "h2", "h3", "h4", "h5", "h6", "ol", "ul", "li", "blockquote", "pre", "code", "figure", "figcaption":
	default:
		tag = "div"
	}
	id := n.attr("id")
	if b.fb && tag == "section" {
		if id == "" {
			id = fmt.Sprintf("section-%d", out.Len())
		}
		for _, c := range n.children {
			if c.tag == "title" {
				b.entry(base, id, b.label(c, 1024))
				break
			}
		}
	}
	out.WriteString("<" + tag)
	if id != "" {
		out.WriteString(` id="` + anchor(base, id) + `"`)
	}
	if tag == "a" {
		ref := n.attr("href")
		if len(ref) <= 2048 {
			if dest, frag := resolve(base, ref); dest != "" {
				out.WriteString(` href="#` + anchor(dest, frag) + `"`)
			} else if u, e := url.Parse(ref); e == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil {
				out.WriteString(` rel="noreferrer" href="` + html.EscapeString(u.String()) + `"`)
			}
		}
	}
	if style := formatting(n, styles); style != "" {
		out.WriteString(` style="` + style + `"`)
	}
	out.WriteString(">")
	for _, c := range n.children {
		b.render(c, base, styles)
	}
	out.WriteString("</" + tag + ">")
}
