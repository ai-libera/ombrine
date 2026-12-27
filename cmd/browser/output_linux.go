package main

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
)

type outputDir struct{ *os.File }

func openOutputRoot(volume string) (outputDir, error) {
	f, err := os.Open(volume)
	return outputDir{f}, err
}

func (d outputDir) child(name string) (outputDir, error) {
	fd, err := syscall.Openat(int(d.Fd()), name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	runtime.KeepAlive(d)
	if err != nil {
		return outputDir{}, fmt.Errorf("%w: %s: %w", ErrUnsafeOutput, name, err)
	}
	return outputDir{os.NewFile(uintptr(fd), name)}, nil
}

func (d outputDir) mkdir(name string) error {
	err := syscall.Mkdirat(int(d.Fd()), name, 0o755)
	runtime.KeepAlive(d)
	return err
}

func (d outputDir) open(name string) (*os.File, error) {
	// Never block on a FIFO or acquire a controlling terminal.
	fd, err := syscall.Openat(int(d.Fd()), name, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0o644)
	runtime.KeepAlive(d)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrUnsafeOutput, name, err)
	}
	return os.NewFile(uintptr(fd), name), nil
}

func outputRegular(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Sys().(*syscall.Stat_t).Nlink == 1
}

func outputMarkPath(f *os.File, path string) string {
	return fmt.Sprintf("/proc/self/fd/%d", f.Fd())
}
