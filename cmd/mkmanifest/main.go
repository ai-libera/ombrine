// Command mkmanifest prepares and verifies the public parts of release signing.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"browser/internal/updates"
	"browser/netload"
)

const path = "website/release/release.json"

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func read(name string, limit int64) []byte {
	f, err := os.Open(name)
	check(err)
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	check(err)
	if int64(len(data)) > limit {
		check(fmt.Errorf("%s too large", name))
	}
	return data
}

func main() {
	now := time.Now().UTC()
	if len(os.Args) == 3 && os.Args[1] == "generate" {
		dir := os.Args[2]
		info := strings.Fields(string(read(filepath.Join(dir, "BUILDINFO.txt"), 4<<20)))
		if len(info) < 4 || info[0] != "Ombrine" || !updates.ValidVersion(info[1]) {
			check(errors.New("invalid BUILDINFO.txt"))
		}
		var m updates.Manifest
		check(json.Unmarshal(read("website/advisories.json", netload.ReleaseLimit), &m))
		m.Latest = info[1]
		m.Schema, m.Download = 1, updates.Download
		m.Issued = uint64(now.Unix())
		m.Expires = now.AddDate(0, 0, updates.DefaultValidityDays).Format(time.DateOnly)
		if _, err := os.Stat(path); err == nil {
			var prev updates.Manifest
			check(json.Unmarshal(read(path, netload.ReleaseLimit), &prev))
			if prev.Issued >= m.Issued {
				check(errors.New("issued must advance"))
			}
		} else if !os.IsNotExist(err) {
			check(err)
		}
		check(changelog(&m, string(read("CHANGELOG.md", 8<<20))))
		m.Files = nil
		for _, line := range strings.Split(strings.TrimSuffix(string(read(filepath.Join(dir, "SHA256SUMS"), netload.ReleaseLimit)), "\n"), "\n") {
			hash, name, ok := strings.Cut(line, "  ")
			if !ok || !filepath.IsLocal(name) || filepath.Base(name) != name || name != "BUILDINFO.txt" && !strings.HasPrefix(name, "ombrine-"+m.Latest+"-") {
				check(fmt.Errorf("unexpected release file %q", name))
			}
			st, err := os.Lstat(filepath.Join(dir, name))
			check(err)
			if !st.Mode().IsRegular() {
				check(errors.New("expected regular file"))
			}
			m.Files = append(m.Files, updates.File{Name: name, Size: st.Size(), SHA256: hash})
		}
		if len(m.Files) < 2 {
			check(errors.New("missing release archives"))
		}
		data, err := json.MarshalIndent(m, "", "  ")
		check(err)
		data = append(data, '\n')
		_, err = updates.Parse(data, 0, "", now)
		check(err)
		check(os.WriteFile(path, data, 0644))
		return
	}
	if len(os.Args) != 2 {
		check(errors.New("expected message or verify"))
	}
	data := read(path, netload.ReleaseLimit)
	switch os.Args[1] {
	case "message":
		_, err := updates.Parse(data, 0, "", now)
		check(err)
		if !bytes.HasSuffix(data, []byte("}\n")) {
			check(errors.New("unexpected manifest ending"))
		}
		_, err = os.Stdout.Write(append([]byte(updates.Domain), data...))
		check(err)
	case "verify":
		sig, err := io.ReadAll(io.LimitReader(os.Stdin, 513))
		check(err)
		env, err := json.Marshal(updates.Envelope{Signatures: []updates.Signature{{Algorithm: updates.RSA, Value: sig}}})
		check(err)
		_, err = updates.Verify(data, env, 0, "", now)
		check(err)
		check(os.WriteFile(path+".sig", append(env, '\n'), 0644))
	default:
		check(errors.New("unknown command"))
	}
}

// Match each release's advisories in changelog order. An editor can
// replace a technical bullet with a shorter explanation for readers.
func changelog(m *updates.Manifest, log string) error {
	for i := range m.Releases {
		r := &m.Releases[i]
		_, section, ok := strings.Cut(log, "\n## ["+r.Version+"] - ")
		if !ok {
			return fmt.Errorf("missing changelog for %s", r.Version)
		}
		date, section, _ := strings.Cut(section, "\n")
		if r.Version == m.Latest {
			m.Date = strings.TrimSpace(date)
		}
		section, _, _ = strings.Cut(section, "\n## ")
		_, security, _ := strings.Cut(section, "### Security\n")
		security, _, _ = strings.Cut(security, "\n### ")
		bullets := strings.Split("\n"+security, "\n- ")[1:]
		if len(bullets) != len(r.Advisories) {
			return fmt.Errorf("%s needs %d advisories", r.Version, len(bullets))
		}
		for j, b := range bullets {
			if r.Advisories[j].Text == "" {
				r.Advisories[j].Text = strings.Join(strings.Fields(b), " ")
			}
		}
	}
	return nil
}
