package main

import (
	"encoding/json"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestExecutionFrontierArchitecture scans all platforms, including files excluded
// by this host's build tags. New native entry points require explicit review.
// This is an architectural tripwire, not a proof of runtime confinement.
func TestExecutionFrontierArchitecture(t *testing.T) {
	root := filepath.Join("..", "..")
	inventory, err := os.ReadFile(filepath.Join(root, "docs", "frontier", "security-unsafe.json"))
	if err != nil {
		t.Fatal(err)
	}
	var unsafePaths []string
	if err := json.Unmarshal(inventory, &unsafePaths); err != nil {
		t.Fatal(err)
	}
	unsafeAllowed := map[string]bool{}
	for _, path := range unsafePaths {
		if unsafeAllowed[path] {
			t.Errorf("duplicate unsafe inventory entry %q", path)
		}
		unsafeAllowed[path] = true
	}
	unsafeSeen := map[string]bool{}
	jsUnsafe := map[string]bool{
		"js/atomics.go": true, "js/builtins_json.go": true,
		"js/builtins_regexp.go": true, "js/codecache.go": true,
		"js/jsstring.go": true, "js/memacct.go": true,
		"js/object.go": true, "js/value.go": true, "js/vm_ops.go": true,
		"js/string_search.go": true,
	}
	importsByPackage := map[string][]string{}
	err = filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "testdata" || d.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			return err
		}
		imports := map[string]string{}
		interpreter := strings.HasPrefix(rel, "js/") || strings.HasPrefix(rel, "wasm/")
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			name := path.Base(p)
			if imp.Name != nil {
				name = imp.Name.Name
			}
			imports[name] = p
			if p == "unsafe" {
				unsafeSeen[rel] = true
				if !unsafeAllowed[rel] {
					t.Errorf("%s: unsafe import requires security-unsafe.json admission review", rel)
				}
			}
			pkg := "browser/" + filepath.ToSlash(filepath.Dir(rel))
			importsByPackage[pkg] = append(importsByPackage[pkg], p)
			if p == "unsafe" && frontierParser(rel) && rel != "css/scoping.go" && rel != "gfx/text/shapecache.go" && rel != "netload/locale_windows.go" {
				t.Errorf("%s: unreviewed parser unsafe import", rel)
			}
			if p == "os/exec" && !frontierDeveloperTool(rel) {
				t.Errorf("%s: external process execution import", rel)
			}
			if p == "github.com/ebitengine/purego" {
				raw, err := os.ReadFile(file)
				if err != nil {
					return err
				}
				line, _, _ := strings.Cut(string(raw), "\n")
				if !frontierNativeFile(rel, line) {
					t.Errorf("%s: FFI import outside platform or missing OS restriction", rel)
				}
			}
			if interpreter {
				if p == "unsafe" && !jsUnsafe[rel] {
					t.Errorf("%s: unreviewed interpreter unsafe import", rel)
				}
				if p == "syscall" || p == "syscall/js" || strings.HasPrefix(p, "github.com/") || strings.HasPrefix(p, "golang.org/x/sys") {
					t.Errorf("%s: interpreter native bridge %s", rel, p)
				}
				if strings.HasPrefix(p, "browser/") && !strings.HasPrefix(p, "browser/js/") && !strings.HasPrefix(p, "browser/wasm/") && p != "browser/internal/sharedmem" && p != "browser/internal/gctune" {
					t.Errorf("%s: interpreter privileged dependency %s", rel, p)
				}
			}
			if (p == "os" || p == "syscall") && name == "." {
				t.Errorf("%s: dot import hides process API", rel)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			s, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := s.X.(*ast.Ident)
			if !ok {
				return true
			}
			p := imports[id.Name]
			launch := p == "os" && s.Sel.Name == "StartProcess" || p == "syscall" && (s.Sel.Name == "Exec" || s.Sel.Name == "ForkExec" || s.Sel.Name == "StartProcess")
			if launch && !strings.HasPrefix(rel, "platform/helper/") {
				t.Errorf("%s: process API outside helper boundary", rel)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for path := range unsafeAllowed {
		if !unsafeSeen[path] {
			t.Errorf("stale unsafe inventory entry %q: remove it when removing the import", path)
		}
	}
	// Union of all platform source imports: a conservative graph that also
	// protects builds not available on the current host.
	seen := map[string]bool{}
	var visit func(string, string)
	visit = func(pkg, from string) {
		if seen[pkg] {
			return
		}
		seen[pkg] = true
		if frontierDeveloperTool(strings.TrimPrefix(pkg, "browser/") + "/") {
			t.Errorf("browser transitively imports developer tool %s via %s", pkg, from)
			return
		}
		for _, imp := range importsByPackage[pkg] {
			if strings.HasPrefix(imp, "browser/") {
				visit(imp, pkg)
			}
		}
	}
	visit("browser/cmd/browser", "")
	if len(seen) < 50 {
		t.Fatalf("only %d browser packages visited", len(seen))
	}
}

// Developer harnesses intentionally launch reference browsers or Go commands;
// they are not browser runtime packages. Keep these exceptions explicit.
func frontierDeveloperTool(path string) bool {
	for _, prefix := range []string{"cmd/securitycheck/", "cmd/rtcinterop/", "internal/oracle/", "internal/perfbench/", "internal/rtctest/", "internal/printoracle/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func frontierParser(path string) bool {
	for _, prefix := range []string{"html/", "css/", "xml/", "imagecodec/", "pdfread/", "pdffont/", "pdfrender/", "pdfform/", "gfx/text/", "netload/", "internal/whatwgurl/", "internal/urlpattern/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// Android also matches linux, and iOS matches darwin. Require an explicit
// exclusion in the leading build constraint even on OS-suffixed files.
func frontierNativeFile(rel, firstLine string) bool {
	var target, mobile string
	switch {
	case strings.HasPrefix(rel, "platform/darwin/"):
		target, mobile = "darwin", "ios"
	case strings.HasPrefix(rel, "platform/vaapi/"), strings.HasPrefix(rel, "platform/gpu/gles/"):
		target, mobile = "linux", "android"
	default:
		return false
	}
	expr, err := constraint.Parse(strings.TrimSpace(firstLine))
	if err != nil || !constraint.IsGoBuild(strings.TrimSpace(firstLine)) {
		return false
	}
	return requiresTag(expr, mobile, false) && (strings.HasSuffix(rel, "_"+target+".go") || requiresTag(expr, target, true))
}

// Accept a disjunction only when both alternatives require the tag.
func requiresTag(expr constraint.Expr, tag string, positive bool) bool {
	switch x := expr.(type) {
	case *constraint.TagExpr:
		return positive && x.Tag == tag
	case *constraint.NotExpr:
		t, ok := x.X.(*constraint.TagExpr)
		return !positive && ok && t.Tag == tag
	case *constraint.AndExpr:
		return requiresTag(x.X, tag, positive) || requiresTag(x.Y, tag, positive)
	case *constraint.OrExpr:
		return requiresTag(x.X, tag, positive) && requiresTag(x.Y, tag, positive)
	}
	return false
}

func TestFrontierNativeFile(t *testing.T) {
	for _, tc := range []struct {
		file, tags string
		want       bool
	}{
		{"vaapi/lib.go", "linux && !android", true},
		{"gpu/gles/lib_linux.go", "!android", true},
		{"darwin/vt/lib.go", "darwin && !ios", true},
		{"vaapi/lib.go", "", false},
		{"gpu/gles/lib.go", "(linux || windows) && !android", false},
		{"gpu/gles/lib_linux.go", "linux", false},
		{"darwin/lib_darwin.go", "!ios || debug", false},
		{"vaapi/lib.go", "darwin && !ios", false},
		{"gpu/lib_linux.go", "linux && !android", false},
	} {
		if got := frontierNativeFile("platform/"+tc.file, "//go:build "+tc.tags); got != tc.want {
			t.Errorf("%s (%s): got %v, want %v", tc.file, tc.tags, got, tc.want)
		}
	}
}
