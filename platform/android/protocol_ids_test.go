package android

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Include extension dispatch sites as well as the base wire tables.
func TestProtocolMessageIDsUnique(t *testing.T) {
	cases := []struct {
		name    string
		files   []string
		pattern string
	}{
		{"Go", []string{"wire.go", "accessibility.go", "location.go"}, `(?m)^\s*([sg][A-Z]\w*)\s*=\s*(\d+)`},
		{"Java", []string{"../../android/shell/src/org/ombrine/browser/Wire.java", "../../android/shell/src/org/ombrine/browser/Shell.java", "../../android/shell/src/org/ombrine/browser/Locations.java"}, `([SG]_[A-Z_]+)\s*=\s*(\d+)|case (1[01][0-9]|120):|shell.send\((2[0-9]),`},
		{"Swift", []string{"../../ios/shell/Sources/Wire.swift", "../../ios/shell/Sources/Shell.swift", "../../ios/shell/Sources/Locations.swift", "../../ios/shell/Sources/Accessibility.swift"}, `static let ([sg][A-Z]\w*): UInt32 = (\d+)|case (119|120):|send\(type: (2[0-9]),`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			seen := map[int]string{}
			re := regexp.MustCompile(c.pattern)
			for _, path := range c.files {
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				for _, m := range re.FindAllStringSubmatch(string(b), -1) {
					value := ""
					for i := 2; i < len(m); i++ {
						if m[i] != "" {
							value = m[i]
						}
					}
					id, err := strconv.Atoi(value)
					if err != nil {
						t.Fatal(m)
					}
					label := filepath.Base(path) + ":" + strings.TrimSpace(m[0])
					if old, ok := seen[id]; ok && old != label {
						t.Errorf("duplicate message ID %d: %s and %s", id, old, label)
					}
					seen[id] = label
				}
			}
			for _, id := range []int{26, 27, 28, 120, 121} {
				if seen[id] == "" {
					t.Errorf("missing allocated message ID %d", id)
				}
			}
		})
	}
}
