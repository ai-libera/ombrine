//go:build unix

package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeReleaseFixture(t *testing.T, dir string, includeNotices bool, buildInfo string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Create a minimal .tar.gz archive
	tgzPath := filepath.Join(dir, "ombrine-0.1.0-linux-amd64.tar.gz")
	tf, err := os.Create(tgzPath)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(tf)
	tw := tar.NewWriter(gw)
	type entry struct{ name, body string }
	files := []entry{{"ombrine", "bin"}}
	if includeNotices {
		files = []entry{
			{"LICENSE", "Apache-2.0"},
			{"THIRD_PARTY_NOTICES.md", "notices"},
			{"ombrine", "bin"},
		}
	}
	for _, e := range files {
		hdr := &tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), ModTime: time.Unix(0, 0)}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := tf.Close(); err != nil {
		t.Fatal(err)
	}

	// Create a minimal .zip archive
	zipPath := filepath.Join(dir, "ombrine-0.1.0-windows-amd64.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	for _, e := range files {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zf.Close(); err != nil {
		t.Fatal(err)
	}

	// BUILDINFO.txt
	biPath := filepath.Join(dir, "BUILDINFO.txt")
	if err := os.WriteFile(biPath, []byte(buildInfo), 0o644); err != nil {
		t.Fatal(err)
	}

	// SHA256SUMS (sorted)
	names := []string{
		"BUILDINFO.txt",
		"ombrine-0.1.0-linux-amd64.tar.gz",
		"ombrine-0.1.0-windows-amd64.zip",
	}
	var sums strings.Builder
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.Sum256(b)
		sums.WriteString(hex.EncodeToString(h[:]) + "  " + n + "\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(sums.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runReleaseVerify(t *testing.T, args ...string) (string, error) {
	t.Helper()
	script := filepath.Join("..", "..", "scripts", "release.sh")
	log, err := os.CreateTemp(t.TempDir(), "verify")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	proc, err := os.StartProcess("/bin/sh", append([]string{"sh", script, "verify"}, args...), &os.ProcAttr{
		Files: []*os.File{os.Stdin, log, log},
	})
	if err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(15*time.Second, func() { proc.Kill() })
	defer timer.Stop()
	state, err := proc.Wait()
	if err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(log.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !state.Success() {
		return string(out), fmt.Errorf("verify: %s", state)
	}
	return string(out), nil
}

func TestReleaseScriptVerify(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "a")
	dirB := filepath.Join(t.TempDir(), "b")
	writeReleaseFixture(t, dirA, true, "Ombrine 0.1.0 release build\n")
	writeReleaseFixture(t, dirB, true, "Ombrine 0.1.0 release build\n")

	if out, err := runReleaseVerify(t, dirA); err != nil {
		t.Fatalf("verify single dir failed: %v\n%s", err, out)
	}
	if out, err := runReleaseVerify(t, dirA, dirB); err != nil {
		t.Fatalf("verify identical dirs failed: %v\n%s", err, out)
	}

	// Different BUILDINFO.txt must fail cross-dir reproducibility verification.
	dirDiff := filepath.Join(t.TempDir(), "diff")
	writeReleaseFixture(t, dirDiff, true, "Ombrine 0.1.0 release build (different)\n")
	if out, err := runReleaseVerify(t, dirA, dirDiff); err == nil {
		t.Fatalf("expected verify to fail on differing BUILDINFO.txt, got:\n%s", out)
	}

	// Archive missing LICENSE / THIRD_PARTY_NOTICES.md must fail.
	dirNoLic := filepath.Join(t.TempDir(), "nolic")
	writeReleaseFixture(t, dirNoLic, false, "Ombrine 0.1.0 release build\n")
	if out, err := runReleaseVerify(t, dirNoLic); err == nil {
		t.Fatalf("expected verify to fail when archive lacks licence files, got:\n%s", out)
	}

	if err := os.WriteFile(filepath.Join(dirB, "BUILDINFO.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := runReleaseVerify(t, dirB); err == nil {
		t.Fatalf("accepted stale checksum: %s", out)
	}

	// Stray un-checksummed file at top level must fail.
	if err := os.WriteFile(filepath.Join(dirA, "extra.bin"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := runReleaseVerify(t, dirA); err == nil {
		t.Fatalf("expected verify to fail on un-checksummed top-level file, got:\n%s", out)
	}
}

func TestReleaseVerifyNeedsZipReader(t *testing.T) {
	dir := t.TempDir()
	writeReleaseFixture(t, dir, true, "fixture")
	// Supply the verifier's other utilities without unzip or python3.
	bin := t.TempDir()
	for _, name := range strings.Fields("sha256sum shasum cmp awk wc tr grep tar gzip") {
		for _, path := range filepath.SplitList(os.Getenv("PATH")) {
			src := filepath.Join(path, name)
			if _, err := os.Stat(src); err == nil && filepath.IsAbs(src) {
				if err := os.Symlink(src, filepath.Join(bin, name)); err != nil {
					t.Fatal(err)
				}
				break
			}
		}
	}
	t.Setenv("PATH", bin)
	if out, err := runReleaseVerify(t, dir); err == nil || !strings.Contains(out, "requires unzip or python3") {
		t.Fatalf("missing ZIP reader: got %v, %s", err, out)
	}
}
