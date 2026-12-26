//go:build !windows

package download

import (
	"os"
	"path/filepath"
	"testing"

	"browser/internal/iosenv"
)

func TestIOSDownloadDir(t *testing.T) {
	defer iosenv.SetActiveForTest(true)()
	home := t.TempDir()
	t.Setenv("HOME", home)
	base := filepath.Join(home, "Library", "Application Support")
	for _, data := range []string{"", filepath.Join(base, "Custom")} {
		iosenv.Configure(data, "", "", 0, 0)
		if data == "" {
			data = filepath.Join(base, "Ombrine")
		}
		m := &Manager{cfg: Config{ProtectedDirs: []string{filepath.Join(data, "profile"), filepath.Join(home, "Library", "Caches")}}}
		dir := m.DownloadDir()
		if want := filepath.Join(data, "Downloads"); dir != want {
			t.Errorf("download directory = %q, want %q", dir, want)
			continue
		}
		target, err := m.prepareDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.CreateTemp(target, "*.crdownload")
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
}
