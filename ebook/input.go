// Package ebook converts EPUB and FictionBook files to inert reader fragments.
package ebook

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"path"
	"strings"
)

var errBook = errors.New("invalid or oversized book")

const (
	maxFile     = 24 << 20
	maxEntry    = 8 << 20
	maxExpanded = 40 << 20
	maxEntries  = 2048
	maxDepth    = 48
)

type archive map[string]*zip.File

// Check the actual directory before zip.NewReader allocates one File per
// record. The EOCD count alone can wrap. Reject ZIP64 and split archives.
func directory(b []byte) bool {
	if len(b) < 22 {
		return false
	}
	end := len(b) - 22
	if string(b[end:end+4]) != "PK\x05\x06" {
		return false
	}
	le := binary.LittleEndian
	n := int(le.Uint16(b[end+10:]))
	size := le.Uint32(b[end+12:])
	if n == 0 || n > maxEntries || size > uint32(end) || le.Uint32(b[end+16:]) != uint32(end)-size || le.Uint32(b[end+4:]) != 0 {
		return false
	}
	i := end - int(size)
	for range n {
		if end-i < 46 || string(b[i:i+4]) != "PK\x01\x02" {
			return false
		}
		i += 46 + int(le.Uint16(b[i+28:])) + int(le.Uint16(b[i+30:])) + int(le.Uint16(b[i+32:]))
	}
	return i == end
}

func valid(name string) bool {
	return name != "." && len(name) <= 1024 && fs.ValidPath(name) && !strings.ContainsAny(name, "\\:\x00") && strings.Count(name, "/") < 32
}

func openArchive(data []byte) (archive, error) {
	if !directory(data) {
		return nil, errBook
	}
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil || len(z.File) > maxEntries {
		return nil, errBook
	}
	a := archive{}
	var total, compressed uint64
	for _, f := range z.File {
		name := strings.TrimSuffix(f.Name, "/")
		size, c := f.UncompressedSize64, f.CompressedSize64
		if !valid(name) || a[name] != nil || f.Flags&1 != 0 || (!f.Mode().IsRegular() && !f.Mode().IsDir()) || size > maxEntry || c > maxFile || size > 200*c+4096 {
			return nil, errBook
		}
		total += size
		compressed += c
		if total > maxExpanded || compressed > maxFile {
			return nil, errBook
		}
		a[name] = f
	}
	return a, nil
}

func (a archive) read(name string) ([]byte, error) {
	f := a[name]
	if f == nil || !f.Mode().IsRegular() {
		return nil, errBook
	}
	r, e := f.Open()
	if e != nil {
		return nil, e
	}
	defer r.Close()
	b, e := io.ReadAll(io.LimitReader(r, int64(f.UncompressedSize64)+1))
	if e != nil || uint64(len(b)) != f.UncompressedSize64 {
		return nil, errBook
	}
	return b, nil
}

// Resolve relative references (including ../ within the publication).
func resolve(base, ref string) (string, string) {
	if len(ref) > 2048 || strings.HasPrefix(ref, "/") {
		return "", ""
	}
	u, e := url.Parse(ref)
	if e != nil || u.IsAbs() || u.Host != "" || strings.HasPrefix(u.Path, "/") {
		return "", ""
	}
	if u.Path != "" {
		base = path.Join(path.Dir(base), u.Path)
	}
	if !valid(base) {
		return "", ""
	}
	return base, u.Fragment
}

type node struct {
	tag, text string
	attrs     []xml.Attr
	children  []*node
}

func (n *node) attr(key string) string {
	for _, a := range n.attrs {
		if a.Name.Local == key {
			return a.Value
		}
	}
	return ""
}
func (n *node) walk(fn func(*node)) {
	fn(n)
	for _, c := range n.children {
		c.walk(fn)
	}
}

// Stop at the first over-budget descendant, including nested metadata
// repeatedly visited by the outline and stylesheet collectors.
func (n *node) collect(add func(string) bool) bool {
	if !add(n.text) {
		return false
	}
	for _, c := range n.children {
		if !c.collect(add) {
			return false
		}
	}
	return true
}

type budget struct{ tokens, bytes, attrs, labelWork int }

func (l *budget) label(n *node, limit int) string {
	var s strings.Builder
	ok := n.collect(func(text string) bool {
		if len(text) > limit-s.Len() || len(text)+1 > (16<<20)-l.labelWork {
			return false
		}
		l.labelWork += len(text) + 1
		s.WriteString(text)
		return true
	})
	if !ok {
		return ""
	}
	return strings.TrimSpace(s.String())
}

// RawToken allocates the attribute slice before returning. Look only at
// the next start tag, respecting quoted values even on malformed input.
func tooManyAttrs(b []byte) bool {
	if len(b) < 2 || b[0] != '<' || b[1] == '!' || b[1] == '?' || b[1] == '/' {
		return false
	}
	var quote byte
	count := 0
	for _, c := range b[1:] {
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '>', '<':
			return false
		case '\'', '"':
			quote = c
		case '=':
			count++
			if count > 64 {
				return true
			}
		}
	}
	return false
}

// RawToken avoids namespace expansion. Check nesting here, never resolve
// external identifiers, and ignore declarations (including XHTML DTDs).
func (l *budget) parse(b []byte) (*node, error) {
	l.bytes += len(b)
	if l.bytes > 16<<20 {
		return nil, errBook
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Entity = xml.HTMLEntity
	root := &node{}
	stack := []*node{root}
	for {
		if tooManyAttrs(b[d.InputOffset():]) {
			return nil, errBook
		}
		t, e := d.RawToken()
		if e == io.EOF && len(stack) == 1 && len(root.children) == 1 {
			return root.children[0], nil
		}
		l.tokens++
		if e != nil || l.tokens > 180000 {
			return nil, errBook
		}
		p := stack[len(stack)-1]
		switch v := t.(type) {
		case xml.StartElement:
			l.attrs += len(v.Attr)
			if l.attrs > 180000 || len(stack) > maxDepth || len(v.Attr) > 64 || len(v.Name.Local) > 128 {
				return nil, errBook
			}
			n := &node{tag: v.Name.Local, attrs: v.Attr}
			p.children = append(p.children, n)
			stack = append(stack, n)
		case xml.EndElement:
			if p == root || p.tag != v.Name.Local {
				return nil, errBook
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if p == root && len(bytes.TrimSpace(v)) == 0 {
				continue
			}
			if p == root {
				return nil, errBook
			}
			p.children = append(p.children, &node{text: string(v)})
		}
	}
}
