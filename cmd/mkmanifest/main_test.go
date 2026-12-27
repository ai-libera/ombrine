package main

import (
	"testing"

	"browser/internal/updates"
)

func TestChangelog(t *testing.T) {
	m := updates.Manifest{Latest: "1.2.3", Releases: []updates.Release{{Version: "1.2.3", Advisories: []updates.Advisory{{}}}}}
	log := "\n## [1.2.3] - 2026-01-01\n\n### Security\n\n- Fix\n  a bug.\n\n### Other\n- new"
	if err := changelog(&m, log); err != nil || m.Date != "2026-01-01" || m.Releases[0].Advisories[0].Text != "Fix a bug." {
		t.Fatal(err, m)
	}
	m.Releases[0].Advisories = nil
	if changelog(&m, log) == nil {
		t.Fatal("missing advisory")
	}
}

func TestDefaultValidityBounded(t *testing.T) {
	if updates.DefaultValidityDays != 30 {
		t.Fatalf("DefaultValidityDays = %d, want 30", updates.DefaultValidityDays)
	}
}
