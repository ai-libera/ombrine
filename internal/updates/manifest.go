// Package updates authenticates release metadata. It never fetches binaries.
package updates

import (
	"bytes"
	"context"
	"crypto"
	"crypto/mldsa"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"browser/internal/brand"
	"browser/netload"
)

const Domain = "Ombrine release manifest v1\n"
const Download = brand.DownloadURL
const RSA = "rsa-pss-sha384"
const ML = "ml-dsa-87"
const MaxFile = 1 << 30

// DefaultValidityDays is the lifetime of a newly generated manifest. Because
// update checks are static anonymous requests with no freshness challenge,
// expiry bounds how long a previously accepted manifest can be replayed while
// a newer release is withheld.
const DefaultValidityDays = 30

// MaxValidity is the maximum distance ahead of now accepted for Manifest.Expires
// (DefaultValidityDays plus 1 day for UTC date rounding and minor clock skew).
const MaxValidity = (DefaultValidityDays + 1) * 24 * time.Hour

//go:embed release-pub.pem
var pinned []byte
var invalid = errors.New("invalid or stale release metadata")

type Manifest struct {
	Schema   int       `json:"schema"`
	Issued   uint64    `json:"issued"`
	Latest   string    `json:"latest"`
	Date     string    `json:"date"`
	Minimum  string    `json:"minimumSafe"`
	Download string    `json:"download"`
	Expires  string    `json:"expires"`
	Releases []Release `json:"releases"`
	Files    []File    `json:"files"`
	Digest   string    `json:"-"`
}

type Release struct {
	Version    string     `json:"version"`
	Advisories []Advisory `json:"advisories"`
}

type Advisory struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	From     string `json:"affectedFrom"`
	Text     string `json:"text"`
}

type File struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Signature struct {
	Algorithm string `json:"algorithm"`
	Value     []byte `json:"signature"`
}

type Envelope struct {
	Signatures []Signature `json:"signatures"`
}

type keys struct {
	rsa *rsa.PublicKey
	ml  *mldsa.PublicKey
}

// Digest returns the lowercase SHA-256 hex digest of raw manifest bytes.
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ValidDigest reports whether s is a 64-character lowercase hex SHA-256 digest.
func ValidDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func Verify(data, sig []byte, last uint64, lastDigest string, now time.Time) (*Manifest, error) {
	b, _ := pem.Decode(pinned)
	if b == nil {
		return nil, invalid
	}
	pub, err := x509.ParsePKIXPublicKey(b.Bytes)
	k, ok := pub.(*rsa.PublicKey)
	if err != nil || !ok || k.N.BitLen() != 4096 {
		return nil, invalid
	}
	return (keys{rsa: k}).verify(data, sig, last, lastDigest, now)
}

// The binary, never the envelope, decides which signatures are mandatory.
func (k keys) verify(data, sig []byte, last uint64, lastDigest string, now time.Time) (*Manifest, error) {
	var e Envelope
	if len(data) > netload.ReleaseLimit || !decode(sig, &e) || len(e.Signatures) > 4 {
		return nil, invalid
	}
	msg := append([]byte(Domain), data...)
	h := sha512.Sum384(msg)
	seen := map[string]bool{}
	for _, s := range e.Signatures {
		if seen[s.Algorithm] || len(s.Value) == 0 {
			return nil, invalid
		}
		seen[s.Algorithm] = true
		switch s.Algorithm {
		case RSA:
			if rsa.VerifyPSS(k.rsa, crypto.SHA384, h[:], s.Value, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) != nil {
				return nil, invalid
			}
		case ML:
			if k.ml != nil && (k.ml.Parameters() != mldsa.MLDSA87() || mldsa.Verify(k.ml, msg, s.Value, nil) != nil) {
				return nil, invalid
			}
		default:
			return nil, invalid
		}
	}
	if !seen[RSA] || k.ml != nil && !seen[ML] {
		return nil, invalid
	}
	return Parse(data, last, lastDigest, now)
}

// Reject ambiguous duplicate fields and excessive nesting before decoding.
func decode(b []byte, v any) bool {
	if len(b) > netload.ReleaseLimit || !utf8.Valid(b) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var value func(int) bool
	value = func(depth int) bool {
		if depth > 10 {
			return false
		}
		t, err := d.Token()
		if err != nil {
			return false
		}
		if t != json.Delim('{') && t != json.Delim('[') {
			return true
		}
		seen := map[string]bool{}
		for d.More() {
			if t == json.Delim('{') {
				key, err := d.Token()
				name, ok := key.(string)
				name = strings.ToLower(name)
				if err != nil || !ok || seen[name] {
					return false
				}
				seen[name] = true
			}
			if !value(depth + 1) {
				return false
			}
		}
		_, err = d.Token()
		return err == nil
	}
	if !value(0) {
		return false
	}
	d = json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
}

var version = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)
var filename = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

func ValidVersion(s string) bool { return version.MatchString(s) }

func safeAdvisoryText(s string) bool {
	if strings.TrimSpace(s) == "" || len(s) > 1024 || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return false
		}
		switch r {
		case '\u061c', '\u200e', '\u200f',
			'\u202a', '\u202b', '\u202c', '\u202d', '\u202e',
			'\u2066', '\u2067', '\u2068', '\u2069':
			return false
		}
	}
	return true
}

func less(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range x {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m < n
		}
	}
	return false
}

// Fresh reports whether m's expiry date is strictly after now and within the
// client's bounded maximum metadata validity window.
func (m *Manifest) Fresh(now time.Time) bool {
	t, err := time.Parse(time.DateOnly, m.Expires)
	if err != nil {
		return false
	}
	now = now.UTC()
	return now.Before(t) && !t.After(now.Add(MaxValidity))
}

// Parse validates publisher input. Consumers must always call Verify.
// If m.Issued == last and lastDigest is set, data's SHA-256 must match
// lastDigest so equal counters cannot substitute different metadata.
func Parse(data []byte, last uint64, lastDigest string, now time.Time) (*Manifest, error) {
	if lastDigest != "" && !ValidDigest(lastDigest) {
		return nil, invalid
	}
	var m Manifest
	if !decode(data, &m) || m.Schema != 1 || m.Issued == 0 || m.Issued < last ||
		m.Download != Download || !m.Fresh(now) ||
		!ValidVersion(m.Latest) || !ValidVersion(m.Minimum) || less(m.Latest, m.Minimum) ||
		len(m.Files) == 0 || len(m.Files) > 128 || len(m.Releases) == 0 || len(m.Releases) > 128 {
		return nil, invalid
	}
	digest := Digest(data)
	if m.Issued == last && lastDigest != "" && digest != lastDigest {
		return nil, invalid
	}
	m.Digest = digest
	if _, err := time.Parse(time.DateOnly, m.Date); err != nil || m.Date >= m.Expires {
		return nil, invalid
	}
	names := map[string]bool{}
	for _, f := range m.Files {
		_, err := hex.DecodeString(f.SHA256)
		if err != nil || len(f.SHA256) != 64 || f.Size <= 0 || f.Size > MaxFile || !filename.MatchString(f.Name) || names[f.Name] {
			return nil, invalid
		}
		names[f.Name] = true
	}
	ids, versions := map[string]bool{}, map[string]bool{}
	for _, r := range m.Releases {
		if !ValidVersion(r.Version) || less(m.Latest, r.Version) || versions[r.Version] || r.Advisories == nil {
			return nil, invalid
		}
		versions[r.Version] = true
		for _, a := range r.Advisories {
			if !filename.MatchString(a.ID) || ids[a.ID] || len(ids) >= 128 ||
				!ValidVersion(a.From) || !less(a.From, r.Version) ||
				!safeAdvisoryText(a.Text) {
				return nil, invalid
			}
			switch a.Severity {
			case "low", "moderate", "high", "critical":
			default:
				return nil, invalid
			}
			ids[a.ID] = true
		}
	}
	if !versions[m.Latest] {
		return nil, invalid
	}
	return &m, nil
}

type Status int

const (
	Unknown Status = iota
	Current
	Newer
	Security
)

func (m *Manifest) Compare(local string) (Status, []Advisory) {
	if !ValidVersion(local) {
		return Unknown, nil
	}
	if !less(local, m.Latest) {
		return Current, nil
	}
	var list []Advisory
	for _, r := range m.Releases {
		if less(local, r.Version) {
			for _, a := range r.Advisories {
				if !less(local, a.From) {
					list = append(list, a)
				}
			}
		}
	}
	if len(list) > 0 || less(local, m.Minimum) {
		return Security, list
	}
	return Newer, nil
}

// Match identifies by content so renamed downloads work too.
func (m *Manifest) Match(ctx context.Context, path string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxFile {
		return "", invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxFile {
		return "", invalid
	}
	h := sha256.New()
	buf := make([]byte, 64<<10)
	var size int64
	for size <= MaxFile {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := f.Read(buf[:min(int64(len(buf)), MaxFile+1-size)])
		h.Write(buf[:n])
		size += int64(n)
		if err == io.EOF {
			break
		}
		if err != nil || n == 0 {
			return "", invalid
		}
	}
	if size > MaxFile || size != info.Size() {
		return "", invalid
	}
	sum := hex.EncodeToString(h.Sum(nil))
	for _, entry := range m.Files {
		if entry.Size == size && strings.EqualFold(entry.SHA256, sum) {
			return entry.Name, nil
		}
	}
	return "", nil
}

func Fetch(ctx context.Context, l *netload.Loader, last uint64, lastDigest string) (*Manifest, error) {
	return fetch(ctx, l, last, lastDigest, Verify)
}

func fetch(ctx context.Context, l *netload.Loader, last uint64, lastDigest string, verify func([]byte, []byte, uint64, string, time.Time) (*Manifest, error)) (*Manifest, error) {
	data, err := l.ReleaseData(ctx, false)
	if err != nil {
		return nil, err
	}
	sig, err := l.ReleaseData(ctx, true)
	if err != nil {
		return nil, err
	}
	return verify(data, sig, last, lastDigest, time.Now())
}
