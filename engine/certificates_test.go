package engine

import (
	"encoding/pem"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"browser/netload"
	"browser/profile"
)

func TestCertificateManager(t *testing.T) {
	t.Parallel()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer s.Close()
	cert := s.Certificate()
	id := netload.RootID(cert)
	for _, w := range []int{1280, 402, 360} {
		p := profile.OpenInMemory()
		if _, err := p.AddTrustedCertificates(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})); err != nil {
			t.Fatal(err)
		}
		tp := newTestPage(t, false, withProfile(p), func(c *Config) { c.Width = w; c.Height = 800 })
		check := func(view string) {
			tp.do(func(d *Doc) {
				width, _ := d.Layout().DocumentSize()
				if width > float64(w+1) {
					t.Errorf("%s width %.1f at %d", view, width, w)
				}
			})
			if dir := os.Getenv("CERT_SHOTS"); dir != "" {
				im, err := tp.Snapshot(false)
				if err != nil {
					t.Fatal(err)
				}
				out, err := os.Create(filepath.Join(dir, view+itoa(w)+".png"))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(out, im)
				out.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		tp.load("about:certificates?do=off")
		if p.RootFilter().All {
			t.Fatal("URL changed settings")
		}
		check("roots")
		tp.load("about:certificates?q=" + strings.ToUpper(id[:32]))
		ipChange(tp, formWith("id", id), "enabled", "")
		if p.RootFilter().Enabled(id) {
			t.Fatal("checkbox did not disable")
		}
		ipChange(tp, formWith("id", id), "enabled", "on")
		if !p.RootFilter().Enabled(id) {
			t.Fatal("checkbox did not restore")
		}
		ipAct(tp, formWith("do", "ask"), nil, "do=ask")
		if p.RootFilter().All {
			t.Fatal("confirmation skipped")
		}
		check("warning")
		ipAct(tp, formWith("do", "off"), nil, "do=off")
		if !p.RootFilter().All {
			t.Fatal("not disabled")
		}
		tp.load(s.URL)
		if !strings.Contains(docText(tp), "turned off") {
			t.Fatalf("error: %s", docText(tp))
		}
		check("error")
		waitInputDelay(t, tp)
		tp.click("root-manager")
		tp.waitFor("certificate manager", func(d *Doc) bool { return d.URL() == "about:certificates" })
		tp.idle()
		ipAct(tp, formWith("do", "on"), nil, "do=on")
		tp.load(s.URL)
		tp.load("about:certificates?site=1")
		if !strings.Contains(docText(tp), netload.CertFingerprint(cert)) {
			t.Fatalf("missing chain: %s", docText(tp))
		}
		check("chain")
		tp.load("about:certificates?root=" + id)
		for _, want := range []string{"SHA-1", "RSA", "example.com", netload.CertFingerprint(cert), "serverAuth", "UTC"} {
			if !strings.Contains(docText(tp), want) {
				t.Errorf("missing %s", want)
			}
		}
		check("details")
	}
}
