package ebook

import "strings"

// Keep publisher emphasis and alignment, leaving metrics and colours to
// the reader. Emit only literal property/value pairs from this vocabulary.
var allowed = map[string]string{
	"text-align":      "left center right justify start end",
	"font-style":      "normal italic oblique",
	"font-weight":     "normal bold 400 700",
	"text-decoration": "none underline line-through",
	"text-indent":     "0 1em 1.5em 2em",
}

func declarations(s string) string {
	if len(s) > 4096 {
		return ""
	}
	var out strings.Builder
	for decl := range strings.SplitSeq(strings.ToLower(s), ";") {
		key, value, _ := strings.Cut(decl, ":")
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if has(allowed[key], value) {
			out.WriteString(key + ":" + value + ";")
			if out.Len() > 256 {
				break
			}
		}
	}
	return out.String()
}

func mergeRule(dst map[string]string, key, value string) {
	if len(dst[key])+len(value) <= 512 {
		dst[key] += value
	}
}

func (b *builder) addRules(dst map[string]string, s string) {
	if len(s) > 256<<10 {
		return
	}
	for rule := range strings.SplitSeq(s, "}") {
		key, decl, ok := strings.Cut(rule, "{")
		key = strings.TrimSpace(key)
		for strings.HasPrefix(key, "/*") {
			_, rest, _ := strings.Cut(key, "*/")
			key = strings.TrimSpace(rest)
		}
		if key == "" || !ok || len(key) > 80 {
			continue
		}
		if b.rules >= 4096 {
			return
		}
		b.rules++
		mergeRule(dst, key, declarations(decl))
	}
}

func (b *builder) sheet(dst map[string]string, name string) {
	rules, ok := b.styles[name]
	if !ok {
		rules = map[string]string{}
		b.styles[name] = rules
		if f := b.a[name]; f != nil && f.UncompressedSize64 <= 256<<10 {
			if data, e := b.a.read(name); e == nil {
				b.addRules(rules, string(data))
			}
		}
	}
	for k, v := range rules {
		if b.rules >= 4096 {
			return
		}
		b.rules++
		mergeRule(dst, k, v)
	}
}

func formatting(n *node, styles map[string]string) string {
	s := styles[n.tag]
	for class := range strings.FieldsSeq(n.attr("class")) {
		if len(class) <= 80 {
			s += styles["."+class] + styles[n.tag+"."+class]
		}
		if len(s) > 512 {
			break
		}
	}
	return s + declarations(n.attr("style"))
}
