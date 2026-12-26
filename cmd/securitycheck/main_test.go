package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEvidenceRequiresEveryTestToPass(t *testing.T) {
	refs := []testRef{{Package: "./sample", Name: "TestBoundary"}}
	cases := []struct {
		name, events string
		want         bool
	}{
		{"pass", `{"Action":"run","Package":"browser/sample","Test":"TestBoundary"}
{"Action":"pass","Package":"browser/sample","Test":"TestBoundary"}`, true},
		{"no_tests", `{"Action":"pass","Package":"browser/sample"}`, false},
		{"wrong_package", `{"Action":"pass","Package":"browser/elsewhere","Test":"TestBoundary"}`, false},
		{"wrong_test", `{"Action":"pass","Package":"browser/sample","Test":"TestBoundaryOther"}`, false},
		{"skip", `{"Action":"skip","Package":"browser/sample","Test":"TestBoundary"}`, false},
		{"subtest_skip", `{"Action":"skip","Package":"browser/sample","Test":"TestBoundary/native"}
{"Action":"pass","Package":"browser/sample","Test":"TestBoundary"}`, false},
		{"subtest_failure", `{"Action":"fail","Package":"browser/sample","Test":"TestBoundary/deny"}
{"Action":"pass","Package":"browser/sample","Test":"TestBoundary"}`, false},
		{"unfinished", `{"Action":"run","Package":"browser/sample","Test":"TestBoundary"}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := collect(strings.NewReader(tc.events), refs, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if evidenceOK(got) != tc.want {
				t.Fatalf("evidenceOK(%+v) = %t, want %t", got, evidenceOK(got), tc.want)
			}
		})
	}
	if evidenceOK(nil) {
		t.Fatal("empty evidence passed")
	}
}

func TestMalformedEvidenceFails(t *testing.T) {
	refs := []testRef{{Package: "./sample", Name: "TestBoundary"}}
	_, err := collect(strings.NewReader("not JSON\n"), refs, io.Discard)
	if err == nil {
		t.Fatal("accepted malformed event stream")
	}
}

func manifestFixture(t *testing.T) (string, manifest) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "sample"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"boundary.go":      "package sample\n",
		"boundary_test.go": "package sample\nimport \"testing\"\nfunc TestBoundary(t *testing.T) {}\n",
	} {
		if err := os.WriteFile(filepath.Join(root, "sample", name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root, manifest{Version: 1, Contracts: []contract{{ID: "AUTH-01", Title: "boundary", Impact: "P2", Invariant: "deny other origins", Paths: []string{"sample/boundary.go"}, Tests: []testRef{{Package: "./sample", Name: "TestBoundary"}}}}}
}

func TestManifestRejectsStaleAndAmbiguousReferences(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(*manifest)
		valid bool
	}{
		{"valid", func(m *manifest) {}, true},
		{"missing_test", func(m *manifest) { m.Contracts[0].Tests[0].Name = "TestRemoved" }, false},
		{"regex_is_not_a_test", func(m *manifest) { m.Contracts[0].Tests[0].Name = "TestBoundary.*" }, false},
		{"missing_source", func(m *manifest) { m.Contracts[0].Paths = []string{"sample/removed.go"} }, false},
		{"escaping_source", func(m *manifest) { m.Contracts[0].Paths = []string{"../outside"} }, false},
		{"escaping_package", func(m *manifest) { m.Contracts[0].Tests[0].Package = "./../outside" }, false},
		{"wildcard_package", func(m *manifest) { m.Contracts[0].Tests[0].Package = "./sample/..." }, false},
		{"no_tests", func(m *manifest) { m.Contracts[0].Tests = nil }, false},
		{"no_contracts", func(m *manifest) { m.Contracts = nil }, false},
		{"duplicate_id", func(m *manifest) { m.Contracts = append(m.Contracts, m.Contracts[0]) }, false},
		{"duplicate_test", func(m *manifest) { m.Contracts[0].Tests = append(m.Contracts[0].Tests, m.Contracts[0].Tests[0]) }, false},
		{"unknown_suite", func(m *manifest) { m.Contracts[0].Tests[0].Suite = "optional" }, false},
		{"unknown_platform", func(m *manifest) { m.Contracts[0].Tests[0].GOOS = []string{"linuz"} }, false},
		{"combined_platforms", func(m *manifest) { m.Contracts[0].Tests[0].GOOS = []string{"linux netbsd"} }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, m := manifestFixture(t)
			tc.edit(&m)
			b, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "manifest.json")
			if err := os.WriteFile(path, b, 0600); err != nil {
				t.Fatal(err)
			}
			_, err = readManifest(root, path)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%t, error=%v", tc.valid, err)
			}
		})
	}
}

func TestPlatformAndSuiteAreExplicit(t *testing.T) {
	portable := testRef{Package: "./sample", Name: "TestBoundary"}
	if portable.suite() != "core" || !portable.applicable("linux") || !portable.applicable("windows") {
		t.Fatal("portable default changed")
	}
	native := testRef{Package: "./sample", Name: "TestBoundary", Suite: "native", GOOS: []string{"linux", "darwin"}}
	if native.suite() != "native" || native.applicable("windows") || !native.applicable("linux") {
		t.Fatal("native platform filter changed")
	}
}

// Keep the evidence index checked by ordinary go test as well as the CI gate.
func TestRepositoryManifest(t *testing.T) {
	root := filepath.Join("..", "..")
	if _, err := readManifest(root, filepath.Join(root, "docs", "frontier", "security-contracts.json")); err != nil {
		t.Fatal(err)
	}
}

func TestOversizedEvidenceIsDrained(t *testing.T) {
	r := strings.NewReader(strings.Repeat("x", 17<<20) + "\nremaining output\n")
	if _, err := collect(r, nil, io.Discard); err == nil {
		t.Fatal("oversized event accepted")
	}
	if r.Len() != 0 {
		t.Fatalf("left %d bytes unread", r.Len())
	}
}

func TestBuildDiagnostics(t *testing.T) {
	var log strings.Builder
	_, err := collect(strings.NewReader("{\"Action\":\"build-output\",\"Output\":\"compile error\\n\"}\nraw error\n"), nil, &log)
	if err == nil || log.String() != "compile error\nraw error\n" {
		t.Fatalf("error %v, log %q", err, log.String())
	}
}

func TestPackageSelection(t *testing.T) {
	root, m := manifestFixture(t)
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module browser\n"), 0600); err != nil {
		t.Fatal(err)
	}
	refs := append(m.Contracts[0].Tests, testRef{Package: "./second", Name: "TestOther"})
	if err := os.Mkdir(filepath.Join(root, "second"), 0700); err != nil {
		t.Fatal(err)
	}
	src := `package second
import "testing"
func TestOther(t *testing.T) {}
func TestBoundary(t *testing.T) { t.Fatal("unselected test ran") }
`
	if err := os.WriteFile(filepath.Join(root, "second", "other_test.go"), []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	groups := groupTests(refs)
	if len(groups) != 2 {
		t.Fatalf("groups: %v", groups)
	}
	for _, group := range groups {
		items, err := runPackage(root, group, time.Minute, false, os.Stderr)
		if err != nil || !evidenceOK(items) {
			t.Fatalf("%v: %v", items, err)
		}
	}
}
