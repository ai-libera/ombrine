package main

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestNoCgoOutsideIOS enforces the repository-wide cgo policy: only
// cmd/browser/ios.go (build tag ios) may import "C". It walks every .go
// file in the repository regardless of build tags so a stray import "C"
// on any OS or architecture fails on every platform.
func TestNoCgoOutsideIOS(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Skip("repository root not found")
	}
	const allowed = "cmd/browser/ios.go"
	foundAllowed := false
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "testdata" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			t.Errorf("parse %s: %v", rel, err)
			return nil
		}
		importsC := false
		for _, imp := range f.Imports {
			if v, err := strconv.Unquote(imp.Path.Value); err == nil && v == "C" {
				importsC = true
				break
			}
		}
		if importsC {
			if rel == allowed {
				foundAllowed = true
				raw, rerr := os.ReadFile(path)
				if rerr != nil || !strings.HasPrefix(string(raw), "//go:build ios\n") {
					t.Errorf("%s imports \"C\" but does not start with //go:build ios", rel)
				}
			} else {
				t.Errorf("%s imports \"C\" (only %s may import \"C\")", rel, allowed)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !foundAllowed {
		t.Errorf("expected %s to exist and import \"C\"", allowed)
	}
}

// TestIOSDepsClean verifies that GOOS=ios builds of cmd/browser (both
// arm64 device and amd64 simulator) never pull in macOS-only code
// (platform/darwin, purego, VideoToolbox, Seatbelt, Linux GPU/VA-API)
// and never compile any os.StartProcess call (no helper processes on
// iOS). It also confirms platform/android is linked as the iOS backend.
func TestIOSDepsClean(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Skip("repository root not found")
	}
	forbiddenPrefixes := []string{
		"os/exec",
		"github.com/ebitengine/purego",
		"browser/platform/darwin",
		"browser/media/codec/video/hw/vt",
		"browser/platform/vaapi",
		"browser/platform/gpu/gles",
	}
	isForbidden := func(imp string) bool {
		for _, p := range forbiddenPrefixes {
			if imp == p || strings.HasPrefix(imp, p+"/") {
				return true
			}
		}
		return false
	}
	tagSets := [][]string{nil, {"nogpu"}}
	for _, goarch := range []string{"arm64", "amd64"} {
		for _, tags := range tagSets {
			ctx := build.Default
			ctx.GOOS = "ios"
			ctx.GOARCH = goarch
			ctx.CgoEnabled = true
			ctx.BuildTags = tags
			seen := map[string]bool{}
			var walk func(path, from string)
			walk = func(path, from string) {
				if seen[path] {
					return
				}
				if isForbidden(path) {
					t.Errorf("ios/%s (tags=%v): cmd/browser imports forbidden package %s (via %s)", goarch, tags, path, from)
					seen[path] = true
					return
				}
				if path != "browser" && !strings.HasPrefix(path, "browser/") {
					return
				}
				seen[path] = true
				relDir := strings.TrimPrefix(strings.TrimPrefix(path, "browser"), "/")
				dir := filepath.Join(root, filepath.FromSlash(relDir))
				pkg, err := ctx.ImportDir(dir, 0)
				if err != nil {
					t.Errorf("ios/%s (tags=%v): %s: %v", goarch, tags, path, err)
					return
				}
				// Check every compiled Go and cgo file for process spawning.
				allFiles := append(append([]string(nil), pkg.GoFiles...), pkg.CgoFiles...)
				for _, f := range allFiles {
					if usesStartProcess(t, filepath.Join(dir, f)) {
						t.Errorf("ios/%s (tags=%v): %s/%s spawns a process (no helper processes on iOS)", goarch, tags, relDir, f)
					}
				}
				for _, imp := range pkg.Imports {
					walk(imp, path)
				}
			}
			walk("browser/cmd/browser", "")
			if len(seen) < 50 {
				t.Fatalf("ios/%s (tags=%v): only %d packages walked", goarch, tags, len(seen))
			}
			if !seen["browser/platform/android"] {
				t.Errorf("ios/%s (tags=%v): cmd/browser did not import browser/platform/android", goarch, tags)
			}
			if !seen["browser/internal/iosenv"] {
				t.Errorf("ios/%s (tags=%v): cmd/browser did not import browser/internal/iosenv", goarch, tags)
			}
		}
	}
}

func usesStartProcess(t *testing.T, path string) bool {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	osNames := map[string]bool{}
	syscallNames := map[string]bool{}
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		name := ""
		if imp.Name != nil {
			name = imp.Name.Name
		}
		switch p {
		case "os":
			if name == "" {
				name = "os"
			}
			if name != "_" {
				osNames[name] = true
			}
		case "syscall":
			if name == "" {
				name = "syscall"
			}
			if name != "_" {
				syscallNames[name] = true
			}
		}
	}
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok {
				if osNames[id.Name] && sel.Sel.Name == "StartProcess" {
					found = true
					return false
				}
				if syscallNames[id.Name] && sel.Sel.Name == "ForkExec" {
					found = true
					return false
				}
			}
		}
		return true
	})
	return found
}

// TestIOSExportsHardened reproduces Finding 3: every cgo //export function
// in cmd/browser/ios.go must recover panics before crossing the C/Swift
// boundary, and C string reads must be length-bounded (C.strnlen +
// C.GoStringN, never unbounded C.GoString).
func TestIOSExportsHardened(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "cmd", "browser", "ios.go")
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	exports := 0
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Doc == nil {
			continue
		}
		isExport := false
		for _, c := range fn.Doc.List {
			if strings.HasPrefix(c.Text, "//export ") {
				isExport = true
				break
			}
		}
		if !isExport {
			continue
		}
		exports++
		hasDeferRecover := false
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			ds, ok := n.(*ast.DeferStmt)
			if !ok {
				return true
			}
			ast.Inspect(ds, func(m ast.Node) bool {
				call, ok := m.(*ast.CallExpr)
				if !ok {
					return true
				}
				if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "recover" {
					hasDeferRecover = true
					return false
				}
				return true
			})
			return !hasDeferRecover
		})
		if !hasDeferRecover {
			t.Errorf("cmd/browser/ios.go: exported function %s lacks defer recover()", fn.Name.Name)
		}
	}
	if exports != 3 {
		t.Errorf("cmd/browser/ios.go: found %d //export functions, want 3", exports)
	}

	// Verify no unbounded C.GoString calls and that strnlen + GoStringN are used.
	hasUnbounded := false
	hasStrnlen := false
	hasGoStringN := false
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || id.Name != "C" {
			return true
		}
		switch sel.Sel.Name {
		case "GoString":
			hasUnbounded = true
		case "strnlen":
			hasStrnlen = true
		case "GoStringN":
			hasGoStringN = true
		}
		return true
	})
	if hasUnbounded {
		t.Errorf("cmd/browser/ios.go calls unbounded C.GoString")
	}
	if !hasStrnlen || !hasGoStringN {
		t.Errorf("cmd/browser/ios.go must bound C string reads with C.strnlen and C.GoStringN (strnlen=%v, GoStringN=%v)", hasStrnlen, hasGoStringN)
	}
}
