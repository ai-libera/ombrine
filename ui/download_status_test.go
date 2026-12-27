package ui

import (
	"browser/download"
	"encoding/json"
	"strings"
	"testing"
)

func TestDownloadStatus(t *testing.T) {
	items := []download.Item{{ID: 7, Name: "secret.iso", CanPause: true, Received: 512, Total: 1024}, {ID: 6, Name: "another.zip", CanPause: true, Received: 1, Total: -1}}
	first := statusForDownloads(items, nil, false)
	if first.Count != 2 || first.Percent != 50 || first.Name != "secret.iso" || first.Pause == "" || first.Cancel == "" || first.ID != "7" || first.Progress == "" {
		t.Fatalf("group: %+v", first)
	}
	previous := downloadStates(items)
	items[0].State = download.StateComplete
	next := statusForDownloads(items, previous, false)
	if next.ResultName != "secret.iso" || next.Result == "" || next.ID != "6" || next.Percent != -1 || next.Progress == "" {
		t.Fatalf("completion: %+v", next)
	}
	if replay := statusForDownloads(items, downloadStates(items), false); replay.Result != "" {
		t.Fatal("replayed completion")
	}
	items[0].State = download.StateFailed
	items[0].CanRetry = true
	if fail := statusForDownloads(items, previous, false); fail.Retry == "" || fail.RetryID != "7" {
		t.Fatalf("failure: %+v", fail)
	}
	for _, state := range []download.State{download.StateInProgress, download.StateFailed, download.StateComplete} {
		items[0].State = state
		private := statusForDownloads(items, nil, true)
		data, _ := json.Marshal(private)
		if !private.Private || strings.Contains(string(data), "secret") || strings.Contains(string(data), "another") || private.Result != "" || private.Retry != "" {
			t.Fatalf("private: %s", data)
		}
	}
}
