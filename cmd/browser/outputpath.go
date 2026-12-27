package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"browser/platform/shell"
	"browser/profile"
)

// Headless output path safety (EMBED-03): keep operator-supplied and
// page-derived output paths away from privileged browser directories
// (the active profile, default profile, and disk cache) and refuse to
// follow symlinks or write to special files.

// ErrPrivilegedOutput is returned when a headless output path resolves
// inside a browser profile or cache directory.
var ErrPrivilegedOutput = errors.New("refusing to write output inside browser profile or cache directory")

// ErrUnsafeOutput is returned when a headless output path is a symlink
// or non-regular file.
var ErrUnsafeOutput = errors.New("refusing to write output through a symlink or non-regular file")

// privilegedOutputDirs returns the canonical paths of directories that
// headless output flags (-o, -print-to-pdf, -save-page) must never write
// into.
func privilegedOutputDirs(prof *profile.Profile) []string {
	var dirs []string
	add := func(d string) {
		if d == "" {
			return
		}
		if abs, err := filepath.Abs(d); err == nil {
			d = abs
		}
		dirs = append(dirs, filepath.Clean(d))
		if real, err := filepath.EvalSymlinks(d); err == nil && real != d {
			dirs = append(dirs, filepath.Clean(real))
		}
	}
	if prof != nil && !prof.InMemory() {
		add(prof.Dir())
	}
	if d, err := profile.DefaultDir(); err == nil {
		add(d)
	}
	if d, err := profile.DefaultCacheDir(); err == nil {
		add(d)
	}
	return dirs
}

func pathWithinDir(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// checkOutputPath validates that path does not target a symlink, a
// non-regular file, or any privileged browser profile/cache directory
// (even through a symlinked parent directory).
func checkOutputPath(path string, prof *profile.Profile) (string, error) {
	if path == "" {
		return "", errors.New("empty output path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	// Resolve existing ancestor symlinks to find the real destination dir.
	parent := filepath.Dir(abs)
	resolvedParent := parent
	if rp, err := filepath.EvalSymlinks(parent); err == nil {
		resolvedParent = rp
	}
	resolved := filepath.Join(resolvedParent, filepath.Base(abs))
	for _, priv := range privilegedOutputDirs(prof) {
		if pathWithinDir(abs, priv) || pathWithinDir(resolved, priv) {
			return "", fmt.Errorf("%w: %s", ErrPrivilegedOutput, path)
		}
	}
	if fi, err := os.Lstat(abs); err == nil {
		if !fi.Mode().IsRegular() {
			return "", fmt.Errorf("%w: %s", ErrUnsafeOutput, path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return abs, nil
}

// Keep each ancestor pinned until its child is open.
func outputParent(abs string) (outputDir, error) {
	volume := filepath.VolumeName(abs) + string(filepath.Separator)
	d, err := openOutputRoot(volume)
	if err != nil {
		return outputDir{}, err
	}
	for part := range strings.SplitSeq(strings.TrimPrefix(filepath.Dir(abs), volume), string(filepath.Separator)) {
		if part == "" {
			continue
		}
		next, err := d.child(part)
		d.Close()
		if err != nil {
			return outputDir{}, err
		}
		d = next
	}
	return d, nil
}

func (d outputDir) create(name string) (*os.File, error) {
	if !filepath.IsLocal(name) || name != filepath.Base(name) || name == "." {
		return nil, ErrUnsafeOutput
	}
	f, err := d.open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !outputRegular(info) {
		err = ErrUnsafeOutput
	}
	if err == nil {
		err = f.Truncate(0)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func safeCreateOutputFile(path string, prof *profile.Profile) (*os.File, error) {
	abs, err := checkOutputPath(path, prof)
	if err != nil {
		return nil, err
	}
	d, err := outputParent(abs)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return d.create(filepath.Base(abs))
}

func safeWriteOutputFile(path string, data []byte, prof *profile.Profile, pageURL string) error {
	f, err := safeCreateOutputFile(path, prof)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	if werr == nil {
		markHeadlessWebOutput(outputMarkPath(f, path), pageURL)
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

func makeOutputDirectory(path string, prof *profile.Profile) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	for _, priv := range privilegedOutputDirs(prof) {
		if pathWithinDir(abs, priv) {
			return ErrPrivilegedOutput
		}
	}
	d, err := outputParent(abs)
	if err != nil {
		return err
	}
	defer d.Close()
	name := filepath.Base(abs)
	if err := d.mkdir(name); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	child, err := d.child(name)
	if err != nil {
		return err
	}
	return child.Close()
}

// markHeadlessWebOutput best-effort applies OS Mark of the Web to files
// saved from web content by headless -print-to-pdf or -save-page.
func markHeadlessWebOutput(path, pageURL string) {
	switch {
	case strings.HasPrefix(pageURL, "http:"), strings.HasPrefix(pageURL, "https:"):
		_ = shell.MarkFromWeb(path, pageURL, "")
	case strings.HasPrefix(pageURL, "blob:"), strings.HasPrefix(pageURL, "data:"):
		_ = shell.MarkFromWeb(path, "", "")
	}
}
