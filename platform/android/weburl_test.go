//go:build linux || ios

package android

import "testing"

func TestWebURL(t *testing.T) {
	for in, want := range map[string]bool{
		"https://example.com/a?b": true,
		"http://x.org":            true,
		"javascript:alert(1)":     false,
		"file:///etc/passwd":      false,
		"https://u:p@x.org/":      false,
		"https:///nohost":         false,
		"https://a b.org":         false,
	} {
		if _, ok := webURL(in); ok != want {
			t.Errorf("webURL(%q) = %v", in, ok)
		}
	}
}
