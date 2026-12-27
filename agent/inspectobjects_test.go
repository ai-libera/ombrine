package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"browser/engine"
)

func TestInspectConsoleDetailsLifetime(t *testing.T) {
	r := NewRecorder()
	p := &engine.Page{}
	r.page = p
	tgt := r.Inspect()
	add := func() { r.InspectConsole(p, "log", "preview", &engine.InspectConsoleDetails{}) }
	check := func(n int) {
		t.Helper()
		count := 0
		for _, line := range tgt.Console(0, 0) {
			if line.Details != nil {
				count++
			}
		}
		if count != n {
			t.Fatalf("%d detail records, want %d", count, n)
		}
	}
	add()
	r.AgentNavigated("https://example.test/one#marker", true)
	check(1)
	data, err := json.Marshal(r.Console(0, "", 0))
	if err != nil || strings.Contains(strings.ToLower(string(data)), "details") {
		t.Fatalf("automation log changed %s %v", data, err)
	}
	for range maxConsoleEntries + 1 {
		add()
	}
	check(maxConsoleDetails)
	for range maxConsoleDetails {
		r.AgentConsole("log", "short")
	}
	check(0)
	add()
	r.AgentNavigated("https://example.test/two", false)
	check(0)
	add()
	r.mu.Lock()
	r.revokeInspection()
	r.page = nil
	r.mu.Unlock()
	add()
	check(0)
	r.page = p
	add()
	check(1)
	r.ClearConsole()
	check(0)
	if len(tgt.Console(0, 0)) != 0 {
		t.Fatal("clear kept entries")
	}
}
