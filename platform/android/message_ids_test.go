package android

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestPhoneMessageIDs(t *testing.T) {
	// Match declarations, including comma-separated Java constants.
	for _, lang := range []struct{ name, pattern, decl string }{
		{"Go", "*.go", `(?m)^\s*(?:const\s+)?([sg][A-Z]\w*)\s*(?:uint32\s*)?=\s*(\d+)\b`},
		{"Java", "../../android/shell/src/org/ombrine/browser/Wire.java", `\b([SG]_[A-Z0-9_]+)\s*=\s*(\d+)\b`},
		{"Swift", "../../ios/shell/Sources/Wire.swift", `static\s+let\s+([sg][A-Z]\w*)\s*(?::\s*UInt32)?\s*=\s*(\d+)\b`},
	} {
		t.Run(lang.name, func(t *testing.T) {
			re := regexp.MustCompile(lang.decl)
			files, err := filepath.Glob(lang.pattern)
			if err != nil {
				t.Fatal(err)
			}
			seen := map[byte]map[int]string{'s': {}, 'g': {}}
			for _, file := range files {
				if strings.HasSuffix(file, "_test.go") {
					continue
				}
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				for _, m := range re.FindAllStringSubmatch(string(data), -1) {
					name := m[1]
					id, err := strconv.Atoi(m[2])
					if err != nil {
						t.Fatal(err)
					}
					dir := strings.ToLower(name)[0]
					if prev := seen[dir][id]; prev != "" {
						t.Errorf("%s and %s share message ID %d", prev, name, id)
					}
					seen[dir][id] = name
				}
			}
			for dir, first := range map[byte]int{'s': 1, 'g': 101} {
				last := 119
				if dir == 's' {
					last = 25
					if lang.name == "Swift" {
						last = 24
					}
				}
				for id := first; id <= last; id++ {
					if seen[dir][id] == "" {
						t.Errorf("missing %c message %d", dir, id)
					}
				}
			}
		})
	}
}
