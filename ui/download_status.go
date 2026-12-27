package ui

import (
	"context"
	"encoding/json"
	"runtime"
	"strconv"
	"time"

	"browser/download"
	"browser/internal/i18n"
	"browser/platform/notify"
)

type downloadShell interface {
	DownloadStatus(string)
	SetDownloadHandler(bool, func(uint32, string))
}

// One ongoing notification. Actions apply only to the named transfer.
type downloadStatus struct {
	Private, Failed                                   bool
	Checkpoint                                        string `json:",omitempty"`
	Count                                             int
	ID, Name, Progress, Title, Pause, Cancel, Stopped string
	Percent                                           int
	Result, ResultName, Retry, RetryID                string
}

func downloadCompleteTitle() string { return i18n.T("download_status.complete", "Download complete") }

// items is newest first. Never send private names or private results,
// even when the device is unlocked.
func statusForDownloads(items []download.Item, previous map[int64]download.State, private bool) downloadStatus {
	s := downloadStatus{Private: private, Percent: -1, Title: i18n.T("downloads.ax_name", "Downloads"), Stopped: i18n.T("download_status.paused", "Downloads paused")}
	for _, it := range items {
		if it.State == download.StateInProgress {
			if !it.CanPause && it.Waiting != "Queued" {
				continue
			}
			s.Count++
			if s.ID != "" && (s.Pause != "" || !it.CanPause) {
				continue
			}
			s.Percent = -1
			s.ID = strconv.FormatInt(it.ID, 10)
			if !private {
				s.Name = it.Name
			}
			s.Progress = i18n.Format(i18n.Bytes(it.Received))
			if it.Total > 0 {
				s.Percent = int(100 * (float64(min(it.Received, it.Total)) / float64(it.Total)))
				s.Progress = i18n.Format(i18n.Percent(s.Percent)) + " · " + s.Progress + " / " + i18n.Format(i18n.Bytes(it.Total))
			}
			if it.CanPause {
				s.Pause = dlActLabel("pause", false)
			}
			s.Cancel = dlActLabel("cancel", false)
			continue
		}
		if private || s.Result != "" {
			continue
		}
		if old, ok := previous[it.ID]; ok && old == it.State {
			continue
		}
		switch it.State {
		case download.StateComplete:
			s.Result = downloadCompleteTitle()
		case download.StateFailed:
			s.Failed = true
			s.Result = i18n.T("download_status.failed", "Download failed")
			if it.CanRetry {
				s.Retry = dlActLabel("retry", false)
				s.RetryID = strconv.FormatInt(it.ID, 10)
			}
		}
		if s.Result != "" {
			s.ResultName = it.Name
		}
	}
	return s
}

func downloadStates(items []download.Item) map[int64]download.State {
	states := make(map[int64]download.State, len(items))
	for _, it := range items {
		states[it.ID] = it.State
	}
	return states
}

type downloadAction struct {
	code uint32
	id   string
}

func (b *Browser) watchDownloads(m *download.Manager, private bool) func() {
	stopPublish := publishDownloads(m)
	shell, ok := b.win.(downloadShell)
	if !ok {
		return stopPublish
	}
	prev := downloadStates(m.List())
	kick := make(chan struct{}, 1)
	actions := make(chan downloadAction, 16)
	quit := make(chan struct{})
	unsub := m.Subscribe(func() {
		select {
		case kick <- struct{}{}:
		default:
		}
	})
	shell.SetDownloadHandler(private, func(code uint32, id string) {
		select {
		case actions <- downloadAction{code, id}:
		default:
		}
	})
	go func() {
		send := func(s downloadStatus) { data, _ := json.Marshal(s); shell.DownloadStatus(string(data)) }
		defer send(downloadStatus{Private: private})
		var next time.Time
		var due <-chan time.Time
		for {
			select {
			case <-quit:
				return
			case a := <-actions:
				id, _ := strconv.ParseInt(a.id, 10, 64)
				it, exists := m.Get(id)
				switch a.code {
				case 1:
					if exists && it.CanPause {
						m.Pause(id)
					}
				case 2:
					if exists && it.State == download.StateInProgress {
						m.Cancel(id)
					}
				case 3:
					if exists && it.State == download.StateFailed && it.CanRetry {
						m.Retry(id)
					}
				case 4:
					b.postUser(func() { b.openInternal("about:downloads") })
				case 5:
					m.Suspend()
					if a.id != "" {
						send(downloadStatus{Private: private, Checkpoint: a.id})
					}
				case 6:
					m.Wake()
				}
			case <-kick:
				if due == nil {
					due = time.After(time.Until(next))
				}
			case <-due:
				due = nil
				items := m.List()
				s := statusForDownloads(items, prev, private)
				prev = downloadStates(items)
				if runtime.GOOS == "ios" {
					if s.Result == downloadCompleteTitle() {
						showDownloadNotification(s.ResultName)
					}
					s = downloadStatus{Private: private, Count: s.Count}
				}
				send(s)
				next = time.Now().Add(500 * time.Millisecond)
			}
		}
	}()
	return func() { shell.SetDownloadHandler(private, nil); unsub(); close(quit); stopPublish() }
}

// Limit pending desktop service calls when several transfers finish together.
var downloadAlerts = make(chan struct{}, 4)

func showDownloadNotification(name string) {
	select {
	case downloadAlerts <- struct{}{}:
		defer func() { <-downloadAlerts }()
	default:
		return
	}
	if be := osNotifier(); be != nil {
		ctx, cancel := context.WithTimeout(context.Background(), notifOSTimeout)
		defer cancel()
		n := notify.Notification{Title: downloadCompleteTitle(), Body: name}
		if runtime.GOOS == "ios" {
			// The host recognizes download results by the absent tab callback.
			_, _ = be.Show(ctx, n, nil)
			return
		}
		// Show can call back before returning. Never block its worker.
		done := make(chan struct{}, 1)
		closeAlert, err := be.Show(ctx, n, func(notify.Event) {
			select {
			case done <- struct{}{}:
			default:
			}
		})
		if err != nil || closeAlert == nil {
			return
		}
		// Some desktops never report dismissal. Bound both lifetime and count.
		select {
		case <-done:
		case <-time.After(30 * time.Second):
		}
		closeAlert()
	}
}
