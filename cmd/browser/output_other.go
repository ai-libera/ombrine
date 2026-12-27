//go:build !linux

package main

import (
	"errors"
	"os"
)

type outputDir struct{ *os.Root }

func openOutputRoot(volume string) (outputDir, error) {
	r, err := os.OpenRoot(volume)
	return outputDir{r}, err
}

// Root confines lookup to the pinned directory. Verify identity as
// Root permits relative symlinks within it.
func (d outputDir) child(name string) (outputDir, error) {
	before, err := d.Lstat(name)
	if err != nil {
		return outputDir{}, err
	}
	if !before.IsDir() {
		return outputDir{}, ErrUnsafeOutput
	}
	r, err := d.OpenRoot(name)
	if err != nil {
		return outputDir{}, err
	}
	after, err := r.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		r.Close()
		return outputDir{}, ErrUnsafeOutput
	}
	return outputDir{r}, nil
}

func (d outputDir) mkdir(name string) error {
	return d.Mkdir(name, 0o755)
}

func (d outputDir) open(name string) (*os.File, error) {
	before, err := d.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return d.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	}
	if err != nil {
		return nil, err
	}
	if !outputRegular(before) {
		return nil, ErrUnsafeOutput
	}
	f, err := d.OpenFile(name, os.O_WRONLY|outputFlags, 0)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) {
		f.Close()
		return nil, ErrUnsafeOutput
	}
	return f, nil
}

func outputMarkPath(f *os.File, path string) string { return path }
