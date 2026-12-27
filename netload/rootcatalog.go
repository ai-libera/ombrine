package netload

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"browser/internal/androidenv"
)

// The catalog is for display only. In particular a platform store entry
// may be restricted by the OS even when it appears here.
type rootCatalog struct {
	seen  map[[32]byte]bool
	certs []*x509.Certificate
	bytes int
}

func (c *rootCatalog) add(der []byte) {
	if len(c.certs) >= 2048 || len(der) > maxCAFileBytes || len(der) == 0 || c.bytes+len(der) > maxCATotal {
		return
	}
	cert, err := x509.ParseCertificate(slices.Clone(der))
	if err != nil {
		return
	}
	if c.seen == nil {
		c.seen = make(map[[32]byte]bool)
	}
	id := sha256Of(cert)
	if !c.seen[id] {
		c.seen[id] = true
		c.certs = append(c.certs, cert)
		c.bytes += len(der)
	}
}

func (c *rootCatalog) file(data []byte) {
	for n := 0; n < 2048 && len(data) > 0; n++ {
		// Isolate blocks before decoding so malformed repeated headers
		// cannot cause repeated scans of a large bundle.
		const end = "-----END CERTIFICATE-----"
		i := bytes.Index(data, []byte(end))
		if i < 0 {
			return
		}
		i += len(end)
		if i <= 2*maxCAFileBytes {
			if b, _ := pem.Decode(data[:i]); b != nil && b.Type == "CERTIFICATE" && len(b.Headers) == 0 {
				c.add(b.Bytes)
			}
		}
		data = data[i:]
	}
}

func (c *rootCatalog) dir(path string) {
	f, err := os.OpenFile(path, os.O_RDONLY|oNonblock, 0)
	if err != nil {
		return
	}
	entries, _ := f.ReadDir(maxCAFiles)
	f.Close()
	total := 0
	for _, e := range entries {
		if !e.Type().IsRegular() && e.Type()&os.ModeSymlink == 0 {
			continue
		}
		b, err := readCAFile(filepath.Join(path, e.Name()))
		if err != nil {
			continue
		}
		if total += len(b); total > maxCATotal {
			return
		}
		c.file(b)
	}
}

func (c *rootCatalog) unix() {
	if androidenv.Active() || runtime.GOOS == "android" {
		for _, d := range androidCertDirs {
			c.dir(d)
			if len(c.certs) > 0 {
				return
			}
		}
	}
	files := []string{"/etc/ssl/certs/ca-certificates.crt", "/etc/pki/tls/certs/ca-bundle.crt", "/etc/ssl/ca-bundle.pem", "/etc/pki/tls/cacert.pem", "/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem", "/etc/ssl/cert.pem"}
	if override := os.Getenv("SSL_CERT_FILE"); override != "" {
		files = []string{override}
	}
	for _, path := range files {
		f, err := os.OpenFile(path, os.O_RDONLY|oNonblock, 0)
		if err != nil {
			continue
		}
		if st, err := f.Stat(); err == nil && st.Mode().IsRegular() {
			b, _ := io.ReadAll(io.LimitReader(f, maxCATotal))
			c.file(b)
			f.Close()
			break
		}
		f.Close()
	}
	dirs := os.Getenv("SSL_CERT_DIR")
	if dirs == "" {
		dirs = "/etc/ssl/certs:/etc/pki/tls/certs"
	}
	for i, path := range strings.SplitN(dirs, ":", 17) {
		if i >= 16 {
			break
		}
		if path != "" {
			c.dir(path)
		}
	}
}

var nativeCatalog func(*rootCatalog)

var systemRoots = sync.OnceValue(func() []*x509.Certificate {
	var c rootCatalog
	if nativeCatalog != nil {
		nativeCatalog(&c)
	} else if runtime.GOOS != "ios" {
		c.unix()
	}
	return c.certs
})

// SystemRoots returns immutable display certificates.
func SystemRoots() []*x509.Certificate { return slices.Clone(systemRoots()) }
