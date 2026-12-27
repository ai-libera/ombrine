package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"browser/engine"
	"browser/netload"
	"browser/profile"
)

// EMBED-03: headless output paths refuse privileged browser directories
// (active profile, default profile, disk cache), symlinks, and non-regular
// files, while allowing ordinary destination paths.
func TestEmbed03OutputPathRestrictions(t *testing.T) {
	base := t.TempDir()
	profDir := filepath.Join(base, "myprof")
	prof, err := profile.Open(profile.Options{Dir: profDir})
	if err != nil {
		t.Fatal(err)
	}
	defer prof.Close()

	// 1. Direct write inside active profile directory is refused.
	if err := safeWriteOutputFile(filepath.Join(profDir, "out.png"), []byte("x"), prof, ""); !errors.Is(err, ErrPrivilegedOutput) {
		t.Fatalf("write into active profile = %v, want ErrPrivilegedOutput", err)
	}
	if err := safeWriteOutputFile(filepath.Join(profDir, "sub", "out.pdf"), []byte("x"), prof, ""); !errors.Is(err, ErrPrivilegedOutput) {
		t.Fatalf("write into active profile subdir = %v, want ErrPrivilegedOutput", err)
	}

	// 2. Direct write inside default profile directory (even with prof == nil) is refused.
	if defDir, err := profile.DefaultDir(); err == nil && defDir != "" {
		if err := safeWriteOutputFile(filepath.Join(defDir, "evil.png"), []byte("x"), nil, ""); !errors.Is(err, ErrPrivilegedOutput) {
			t.Fatalf("write into default profile dir = %v, want ErrPrivilegedOutput", err)
		}
	}

	// 3. Symlink file target and symlinked parent pointing into profile dir are refused.
	if runtime.GOOS != "windows" {
		realTarget := filepath.Join(base, "real.txt")
		if err := os.WriteFile(realTarget, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		linkFile := filepath.Join(base, "link.png")
		if err := os.Symlink(realTarget, linkFile); err != nil {
			t.Fatal(err)
		}
		if err := safeWriteOutputFile(linkFile, []byte("overwrite"), nil, ""); !errors.Is(err, ErrUnsafeOutput) {
			t.Fatalf("write through symlink file = %v, want ErrUnsafeOutput", err)
		}
		if b, _ := os.ReadFile(realTarget); string(b) != "keep" {
			t.Fatalf("symlink target was overwritten: %q", b)
		}

		linkDir := filepath.Join(base, "linkdir")
		if err := os.Symlink(profDir, linkDir); err != nil {
			t.Fatal(err)
		}
		if err := safeWriteOutputFile(filepath.Join(linkDir, "escape.png"), []byte("x"), prof, ""); !errors.Is(err, ErrPrivilegedOutput) {
			t.Fatalf("write via symlinked parent into profile = %v, want ErrPrivilegedOutput", err)
		}
	}

	// 4. Ordinary output file outside profile succeeds.
	okOut := filepath.Join(base, "shot.png")
	if err := safeWriteOutputFile(okOut, []byte("ok-bytes"), prof, ""); err != nil {
		t.Fatalf("ordinary output write failed: %v", err)
	}
	if b, _ := os.ReadFile(okOut); string(b) != "ok-bytes" {
		t.Fatalf("ordinary output content = %q, want ok-bytes", b)
	}
}

// EMBED-03: headless operation does not waive origin, certificate, dialog,
// permission, or download rules — absent UI is never approval.
func TestEmbed03HeadlessNoSilentApproval(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="payload.exe"`)
			w.Write([]byte("MZ-payload"))
		default:
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte(`<!doctype html><script>
				const res = [];
				res.push('confirm:' + confirm('allow?'));
				res.push('prompt:' + prompt('secret?'));
				res.push('notif:' + (typeof Notification !== 'undefined' ? Notification.permission : 'none'));
				document.title = res.join(',');
			</script>`))
		}
	}))
	defer srv.Close()

	// Untrusted self-signed TLS server: headless must fail closed.
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<!doctype html><title>secret-tls</title>`))
	}))
	defer tlsSrv.Close()

	// 1. Dialogs answer negatively and permissions are not granted without UI.
	p := engine.NewPage(engine.Config{
		Width: 800, Height: 600, Loader: netload.NewLoader(), ScriptingEnabled: true,
	})
	defer p.Close()
	p.Navigate(srv.URL + "/")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = p.WaitIdle(ctx)
	var title string
	_ = p.Do(ctx, func(d *engine.Doc) {
		if doc := d.Document(); doc != nil {
			title = doc.Title()
		}
	})
	if !strings.Contains(title, "confirm:false") || !strings.Contains(title, "prompt:null") {
		t.Fatalf("headless dialogs did not answer negatively: title=%q", title)
	}
	if strings.Contains(title, "notif:granted") {
		t.Fatalf("headless granted Notification permission without UI: title=%q", title)
	}

	// 2. Untrusted TLS certificate fails closed in headless mode.
	p.Navigate(tlsSrv.URL + "/")
	_ = p.WaitIdle(ctx)
	var tlsTitle string
	_ = p.Do(ctx, func(d *engine.Doc) {
		if doc := d.Document(); doc != nil {
			tlsTitle = doc.Title()
		}
	})
	if tlsTitle == "secret-tls" {
		t.Fatal("headless accepted untrusted TLS certificate")
	}

	// 3. Download response without a download manager is refused (not rendered).
	p.Navigate(srv.URL + "/download")
	_ = p.WaitIdle(ctx)
	var dlText string
	_ = p.Do(ctx, func(d *engine.Doc) {
		if doc := d.Document(); doc != nil && doc.Body() != nil {
			dlText = doc.Body().TextContent()
		}
	})
	if strings.Contains(dlText, "MZ-payload") {
		t.Fatal("headless rendered download attachment body instead of refusing it")
	}
}

func TestOutputPinnedParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("renaming open directories is platform dependent")
	}
	base := t.TempDir()
	parent := filepath.Join(base, "destination")
	moved := filepath.Join(base, "original")
	other := filepath.Join(base, "other")
	for _, dir := range []string{parent, other} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(other, "file")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent, "file")
	d, err := outputParent(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := os.Rename(parent, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, parent); err != nil {
		t.Fatal(err)
	}
	f, err := d.create("file")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := os.Stat(filepath.Join(moved, "file")); err != nil {
		t.Fatal(err)
	}
	if err := safeWriteOutputFile(path, nil, nil, ""); !errors.Is(err, ErrUnsafeOutput) {
		t.Fatalf("ordinary symlink parent accepted: %v", err)
	}
	if err := makeOutputDirectory(filepath.Join(parent, "page_files"), nil); !errors.Is(err, ErrUnsafeOutput) {
		t.Fatalf("resource directory through symlink: %v", err)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "keep" {
		t.Fatalf("replacement target = %q, %v", b, err)
	}
}

func TestOutputValidateBeforeTruncate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("link count check is Unix-specific")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "out")
	if err := os.WriteFile(path, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := safeWriteOutputFile(path, []byte("ok"), nil, ""); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Link(path, link); err != nil {
		t.Fatal(err)
	}
	if err := safeWriteOutputFile(link, nil, nil, ""); !errors.Is(err, ErrUnsafeOutput) {
		t.Fatalf("multiply linked file accepted: %v", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "ok" {
		t.Fatalf("original = %q, %v", b, err)
	}
}
