// Command securitycheck runs the executable evidence for the security frontier.
// This is a developer tool; it is never imported by the browser.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

type manifest struct {
	Version   int        `json:"version"`
	Contracts []contract `json:"contracts"`
}
type contract struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Impact    string    `json:"impact"`
	Invariant string    `json:"invariant"`
	Paths     []string  `json:"paths"`
	Tests     []testRef `json:"tests"`
}
type testRef struct {
	Package string   `json:"package"`
	Name    string   `json:"name"`
	GOOS    []string `json:"goos,omitempty"`
	Suite   string   `json:"suite,omitempty"`
}

func (t testRef) key() string { return t.Package + "/" + t.Name }
func (t testRef) suite() string {
	if t.Suite == "" {
		return "core"
	}
	return t.Suite
}
func (t testRef) applicable(goos string) bool {
	if len(t.GOOS) == 0 {
		return true
	}
	for _, s := range t.GOOS {
		if s == goos {
			return true
		}
	}
	return false
}

type evidence struct {
	Package string   `json:"package"`
	Name    string   `json:"name"`
	Status  string   `json:"status"`
	Skips   []string `json:"skipped_subtests,omitempty"`
}
type report struct {
	Toolchain   string     `json:"toolchain"`
	GeneratedAt string     `json:"generated_at"`
	Timeout     string     `json:"package_timeout"`
	Parallelism int        `json:"package_parallelism"`
	Version     int        `json:"version"`
	GOOS        string     `json:"goos"`
	GOARCH      string     `json:"goarch"`
	Suite       string     `json:"suite"`
	Race        bool       `json:"race"`
	Contracts   []string   `json:"contracts"`
	Evidence    []evidence `json:"evidence"`
	Excluded    []testRef  `json:"excluded"`
	Passed      bool       `json:"passed"`
	Error       string     `json:"error,omitempty"`
}

var identifier = regexp.MustCompile(`^[A-Z]+-[0-9]+$`)
var testName = regexp.MustCompile(`^(Test|Fuzz)[A-Z0-9_][A-Za-z0-9_]*$`)

func localPath(root, path string) (string, error) {
	if path == "" || filepath.IsAbs(path) || strings.Contains(path, "\\") {
		return "", fmt.Errorf("invalid repository path %q", path)
	}
	clean := filepath.Clean(path)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path escapes repository: %q", path)
	}
	return filepath.Join(root, clean), nil
}

func readManifest(root, path string) (manifest, error) {
	var m manifest
	f, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil {
		return m, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return m, errors.New("manifest contains trailing data")
	}
	if m.Version != 1 || len(m.Contracts) == 0 {
		return m, errors.New("manifest needs version 1 and nonempty contracts")
	}
	ids := map[string]bool{}
	tests := map[string]map[string]bool{}
	refs := map[string]testRef{}
	for _, c := range m.Contracts {
		if !identifier.MatchString(c.ID) || ids[c.ID] {
			return m, fmt.Errorf("invalid or duplicate contract ID %q", c.ID)
		}
		ids[c.ID] = true
		if c.Title == "" || c.Invariant == "" || len(c.Paths) == 0 || len(c.Tests) == 0 {
			return m, fmt.Errorf("%s: title, invariant, paths and tests are required", c.ID)
		}
		if c.Impact != "P1" && c.Impact != "P2" && c.Impact != "P3" {
			return m, fmt.Errorf("%s: invalid impact", c.ID)
		}
		for _, p := range c.Paths {
			full, err := localPath(root, p)
			if err != nil {
				return m, err
			}
			if _, err := os.Stat(full); err != nil {
				return m, fmt.Errorf("%s: enforcement path %s: %w", c.ID, p, err)
			}
		}
		seen := map[string]bool{}
		for _, ref := range c.Tests {
			if !strings.HasPrefix(ref.Package, "./") || strings.Contains(ref.Package, "...") || !testName.MatchString(ref.Name) {
				return m, fmt.Errorf("%s: use an exact local package and top-level Test/Fuzz name: %+v", c.ID, ref)
			}
			if ref.suite() != "core" && ref.suite() != "native" {
				return m, fmt.Errorf("%s: unknown suite %q", c.ID, ref.Suite)
			}
			if seen[ref.key()] {
				return m, fmt.Errorf("%s: duplicate test %s", c.ID, ref.key())
			}
			seen[ref.key()] = true
			if old, ok := refs[ref.key()]; ok && (old.suite() != ref.suite() || strings.Join(old.GOOS, ",") != strings.Join(ref.GOOS, ",")) {
				return m, fmt.Errorf("inconsistent platform/suite for %s", ref.key())
			}
			refs[ref.key()] = ref
			for _, goos := range ref.GOOS {
				if !slices.Contains(strings.Fields("aix android darwin dragonfly freebsd illumos ios js linux netbsd openbsd plan9 solaris wasip1 windows"), goos) {
					return m, fmt.Errorf("%s: unknown GOOS %q", c.ID, goos)
				}
			}
			if tests[ref.Package] == nil {
				dir, err := localPath(root, ref.Package)
				if err != nil {
					return m, err
				}
				found, err := declaredTests(dir)
				if err != nil {
					return m, err
				}
				tests[ref.Package] = found
			}
			if !tests[ref.Package][ref.Name] {
				return m, fmt.Errorf("%s: missing test declaration %s", c.ID, ref.key())
			}
		}
	}
	return m, nil
}

// Read all source variants. Execution below verifies availability for the actual
// platform/build and verifies that selected tests pass, rather than trusting -run.
func declaredTests(dir string) (map[string]bool, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, file := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			return nil, err
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if ok && fn.Recv == nil && testName.MatchString(fn.Name.Name) {
				out[fn.Name.Name] = true
			}
		}
	}
	return out, nil
}

type testEvent struct {
	Action  string
	Package string
	Test    string
	Output  string
}

// collect requires positive evidence for each selected top-level test and rejects
// skipped subtests too. A successful go test exit alone is not sufficient.
func collect(r io.Reader, refs []testRef, log io.Writer) ([]evidence, error) {
	states := make(map[string]*evidence, len(refs))
	for _, ref := range refs {
		states["browser/"+strings.TrimPrefix(ref.Package, "./")+"/"+ref.Name] = &evidence{Package: ref.Package, Name: ref.Name, Status: "missing"}
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 16<<20)
	var parseErr error
	for scanner.Scan() {
		var ev testEvent
		if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
			fmt.Fprintln(log, scanner.Text())
			if parseErr == nil {
				parseErr = fmt.Errorf("invalid go test JSON: %w", err)
			}
			continue
		}
		if ev.Action == "output" || ev.Action == "build-output" {
			fmt.Fprint(log, ev.Output)
		}
		top, _, sub := strings.Cut(ev.Test, "/")
		e := states[ev.Package+"/"+top]
		if e == nil {
			continue
		}
		switch ev.Action {
		case "run":
			if !sub {
				e.Status = "running"
			}
		case "skip":
			if sub {
				e.Skips = append(e.Skips, ev.Test)
			} else {
				e.Status = "skip"
			}
		case "fail":
			e.Status = "fail"
		case "pass":
			if !sub && e.Status != "fail" {
				e.Status = "pass"
			}
		}
	}
	if err := scanner.Err(); err != nil {
		parseErr = err
		// Drain output even after a broken/oversized event so the go process
		// cannot block forever writing to a pipe that we stopped reading.
		_, _ = io.Copy(io.Discard, r)
	}
	result := make([]evidence, 0, len(refs))
	for _, ref := range refs {
		result = append(result, *states["browser/"+strings.TrimPrefix(ref.Package, "./")+"/"+ref.Name])
	}
	return result, parseErr
}

func evidenceOK(items []evidence) bool {
	if len(items) == 0 {
		return false
	}
	for _, e := range items {
		if e.Status != "pass" || len(e.Skips) > 0 {
			return false
		}
	}
	return true
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "securitycheck:", err)
		os.Exit(1)
	}
}

func run() error {
	manifestPath := flag.String("manifest", "docs/frontier/security-contracts.json", "manifest relative to repository root")
	root := flag.String("root", ".", "repository root")
	check := flag.Bool("check", false, "validate references without running tests (not passing evidence)")
	list := flag.Bool("list", false, "list selected contracts and tests without running")
	id := flag.String("id", ".*", "regular expression selecting contract IDs")
	suite := flag.String("suite", "core", "core, native, or all; native requires the documented host setup")
	race := flag.Bool("race", false, "run selected tests with Go's race detector (requires CGO_ENABLED=1)")
	timeout := flag.Duration("timeout", 10*time.Minute, "go test timeout per package")
	parallel := flag.Int("p", 2, "maximum parallel test packages")
	logPath := flag.String("log", "", "write test output to this file (default: temporary file)")
	output := flag.String("report", "", "write JSON evidence, including exclusions and failures")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if *suite != "core" && *suite != "native" && *suite != "all" {
		return errors.New("suite must be core, native, or all")
	}
	if *parallel < 1 || *timeout <= 0 {
		return errors.New("p and timeout must be positive")
	}
	selector, err := regexp.Compile(*id)
	if err != nil {
		return err
	}
	absRoot, err := filepath.Abs(*root)
	if err != nil {
		return err
	}
	path, err := localPath(absRoot, *manifestPath)
	if err != nil {
		return err
	}
	m, err := readManifest(absRoot, path)
	if err != nil {
		return err
	}
	rep := report{Toolchain: runtime.Version(), GeneratedAt: time.Now().UTC().Format(time.RFC3339), Timeout: timeout.String(), Parallelism: *parallel, Version: 1, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, Suite: *suite, Race: *race}
	unique := map[string]testRef{}
	excluded := map[string]bool{}
	for _, c := range m.Contracts {
		if !selector.MatchString(c.ID) {
			continue
		}
		rep.Contracts = append(rep.Contracts, c.ID)
		if *list {
			fmt.Printf("%s [%s] %s\n", c.ID, c.Impact, c.Title)
		}
		for _, ref := range c.Tests {
			active := ref.applicable(runtime.GOOS) && (*suite == "all" || ref.suite() == *suite)
			if active {
				unique[ref.key()] = ref
			} else if !excluded[ref.key()] {
				rep.Excluded = append(rep.Excluded, ref)
				excluded[ref.key()] = true
			}
			if *list {
				fmt.Printf("  %s suite=%s selected=%t\n", ref.key(), ref.suite(), active)
			}
		}
	}
	if len(rep.Contracts) == 0 {
		return errors.New("no contracts selected")
	}
	refs := make([]testRef, 0, len(unique))
	for _, ref := range unique {
		refs = append(refs, ref)
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].Package != refs[j].Package {
			return refs[i].Package < refs[j].Package
		}
		return refs[i].Name < refs[j].Name
	})
	if *check || *list {
		fmt.Printf("Validated %d contracts; %d selected tests, %d excluded (no tests executed).\n", len(rep.Contracts), len(refs), len(rep.Excluded))
		return nil
	}
	if len(refs) == 0 {
		return errors.New("no tests applicable to the selected suite/platform")
	}
	packages := groupTests(refs)
	fmt.Printf("Running %d tests in %d packages (%s, %s/%s); %d tests explicitly excluded.\n", len(refs), len(packages), *suite, runtime.GOOS, runtime.GOARCH, len(rep.Excluded))
	var log *os.File
	if *logPath == "" {
		log, err = os.CreateTemp("", "securitycheck-*.log")
	} else {
		log, err = os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	}
	if err != nil {
		return err
	}
	defer log.Close()
	fmt.Printf("Test output: %s\n", log.Name())
	// Keep each package's selection independent and merge in manifest key order.
	results := make([][]evidence, len(packages))
	errs := make([]error, len(packages))
	slots := make(chan struct{}, min(*parallel, len(packages)))
	var wg sync.WaitGroup
	for i, group := range packages {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			results[i], errs[i] = runPackage(absRoot, group, *timeout, *race, log)
			if errs[i] != nil {
				errs[i] = fmt.Errorf("%s: %w", group[0].Package, errs[i])
			}
		})
	}
	wg.Wait()
	for _, items := range results {
		rep.Evidence = append(rep.Evidence, items...)
	}
	if err := errors.Join(errs...); err != nil {
		rep.Error = err.Error()
	} else if !evidenceOK(rep.Evidence) {
		rep.Error = "required tests were absent, failed or skipped"
	} else {
		rep.Passed = true
	}
	for _, e := range rep.Evidence {
		if e.Status != "pass" || len(e.Skips) > 0 {
			fmt.Printf("%s/%s: %s (skipped subtests: %v)\n", e.Package, e.Name, e.Status, e.Skips)
		}
	}
	if *output != "" {
		b, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(*output, append(b, '\n'), 0600); err != nil {
			return err
		}
	}
	if !rep.Passed {
		return fmt.Errorf("%s; see %s", rep.Error, log.Name())
	}
	fmt.Printf("PASS: %d required tests; %d excluded tests are not passing evidence.\n", len(refs), len(rep.Excluded))
	return nil
}

// groupTests takes references sorted by package, then name.
func groupTests(refs []testRef) [][]testRef {
	var groups [][]testRef
	for len(refs) > 0 {
		n := 1
		for n < len(refs) && refs[n].Package == refs[0].Package {
			n++
		}
		groups = append(groups, refs[:n])
		refs = refs[n:]
	}
	return groups
}

func runPackage(root string, refs []testRef, timeout time.Duration, race bool, log *os.File) ([]evidence, error) {
	names := make([]string, len(refs))
	for i, ref := range refs {
		names[i] = ref.Name
	}
	args := []string{"test", "-json", "-count=1", "-p=1", "-timeout=" + timeout.String(), "-run=^(" + strings.Join(names, "|") + ")$"}
	if race {
		args = append(args, "-race")
	}
	cmd := exec.Command("go", append(args, refs[0].Package)...)
	cmd.Dir = root
	cmd.Stderr = log
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	items, err := collect(stdout, refs, log)
	return items, errors.Join(err, cmd.Wait())
}
