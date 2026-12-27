package engine

import (
	"bytes"
	"errors"
	htmltemplate "html/template"
	"net/url"
	"strings"
	"time"

	"browser/internal/i18n"
	"browser/profile/webstore"
)

// WebProfileState is the snapshot rendered by about:webprofile.
type WebProfileState struct {
	Available   bool      // true when the server has -profile-dir enabled
	Unlocked    bool      // true when an encrypted profile is currently open
	Initialized bool      // server reports a profile already exists
	LeaseHeld   bool      // server reports another device currently holds the lease
	LeaseDevice string    // sanitized device label of the current lease holder
	LeaseUntil  time.Time // expiry of the current lease
	SyncState   string    // "synced", "pending", "offline", "lease-lost", "conflict", "quota-exceeded"
	Seq         uint64    // authenticated manifest revision
	UpdatedAt   time.Time // last saved timestamp (UTC)
	Pending     int       // unsaved changes queued in memory
	UsedBytes   int64     // server storage bytes used
	QuotaBytes  int64     // server storage quota bytes
	SecureHTTP  bool      // true when served over https: or loopback
	ServerErr   string    // sanitized last status or sync error
}

// WebProfileHost connects about:webprofile to the remote encrypted
// profile controller (cmd/browser on GOOS=js; tests anywhere).
type WebProfileHost interface {
	State() WebProfileState
	Refresh() WebProfileState
	Create(passphrase, deviceLabel string) error
	Unlock(passphrase, deviceLabel string, forceTakeover bool) error
	ContinueTemporary()
	SyncNow() error
	Lock() error
}

func init() {
	channelPages["webprofile"] = (*Page).webProfilePage
	viewKeys["webprofile"] = map[string]bool{}
}

const webProfileCSS = `
main.wp{max-width:640px;margin:0 auto;padding:18px 24px 36px}
.wp-card{border:1px solid #dadce0;border-radius:8px;padding:16px 20px;margin:14px 0;background:#fff}
.wp-card h2{margin:0 0 8px;font-size:17px}
.wp-warn{background:#fff4e5;border:1px solid #e0b060;border-radius:6px;padding:10px 14px;margin:12px 0;color:#4a3000}
.wp-err{background:#fdecea;border:1px solid #e57373;border-radius:6px;padding:10px 14px;margin:12px 0;color:#611a15}
.wp-ok{background:#eef6ee;border:1px solid #81c784;border-radius:6px;padding:10px 14px;margin:12px 0;color:#1b5e20}
.wp-field{margin:10px 0}
.wp-field label{display:block;font-weight:bold;margin:0 0 4px}
.wp-field input[type=password],.wp-field input[type=text]{width:100%;box-sizing:border-box;font-size:15px;padding:8px 10px;border:1px solid #bbb;border-radius:4px}
.wp-acts{display:flex;flex-wrap:wrap;gap:10px;margin-top:14px;align-items:center}
.wp-acts button{font-size:14px;padding:8px 14px;border-radius:4px;border:1px solid #dadce0;background:#fff;color:#222;cursor:pointer}
.wp-acts button.primary{background:#1a73e8;border-color:#1a73e8;color:#fff;font-weight:bold}
.wp-acts button.danger{background:#c62828;border-color:#c62828;color:#fff;font-weight:bold}
.wp-meta{display:grid;grid-template-columns:150px 1fr;gap:6px 12px;margin:10px 0}
.wp-meta dt{margin:0;color:#555;font-weight:bold}
.wp-meta dd{margin:0}
.wp-bar{height:8px;background:#e0e0e0;border-radius:4px;overflow:hidden;margin:8px 0}
.wp-bar > span{display:block;height:100%;background:#1a73e8}
.wp-small{font-size:13px;color:#555}
@media (prefers-color-scheme: dark){
  .wp-card{background:#292a2d;border-color:#5f6368}
  .wp-warn{background:#3c2f18;border-color:#8d6e34;color:#ffdca8}
  .wp-err{background:#421c1c;border-color:#a54848;color:#ffcdd2}
  .wp-ok{background:#1c3320;border-color:#4c8c54;color:#c8e6c9}
  .wp-field input[type=password],.wp-field input[type=text]{background:#202124;border-color:#5f6368;color:#e8eaed}
  .wp-acts button{background:#303134;border-color:#5f6368;color:#e8eaed}
  .wp-acts button.primary{background:#8ab4f8;border-color:#8ab4f8;color:#202124}
  .wp-acts button.danger{background:#f28b82;border-color:#f28b82;color:#202124}
  .wp-meta dt,.wp-small{color:#9aa0a6}
  .wp-bar{background:#3c4043}
  .wp-bar > span{background:#8ab4f8}
}
`

var webProfileTmpl = htmltemplate.Must(htmltemplate.New("webprofile").Funcs(i18n.Funcs()).Parse(`<!DOCTYPE html>
<html lang="{{Lang}}"><head><meta charset="utf-8">` + internalViewportMeta + `<title>{{.Title}}</title><style>` + internalCSS + webProfileCSS + `</style></head><body>
<header class="top"><h1>{{.Title}}</h1><nav aria-label="{{T "abouthelp.your_pages" "Your pages"}}">` +
	`<a href="about:help">{{T "abouthelp.title" "Help"}}</a>` +
	`<a href="about:history">{{T "internalpages.nav_history" "History"}}</a>` +
	`<a href="about:bookmarks">{{T "internalpages.nav_bookmarks" "Bookmarks"}}</a>` +
	`<a href="about:settings">{{T "common.settings" "Settings"}}</a></nav></header>
<main class="wp">
{{if not .Available}}
<div class="wp-card">
  <h2>{{T "webprofile.disabled_title" "Encrypted remote profiles are not enabled"}}</h2>
  <p>{{T "webprofile.disabled_body" "This session is running with a local or temporary profile. To enable end-to-end encrypted persistent profiles in the WebAssembly build, start the server with -profile-dir and -profile-token."}}</p>
</div>
{{else}}
{{if not .SecureHTTP}}
<div class="wp-warn" role="alert"><strong>{{T "webprofile.http_warn_title" "Plain HTTP connection:"}}</strong> {{T "webprofile.http_warn_body" "This page is not served over HTTPS. Passwords and profile data are encrypted inside Ombrine before upload, but an active attacker on your network could modify the app before it starts. Use -cert, -key and -client-ca for mutual TLS. Use -allow-no-client-cert only on a restricted network."}}</div>
{{end}}
{{if .Err}}<div class="wp-err" role="alert">{{.Err}}</div>{{end}}
{{if .Msg}}<div id="toast" class="wp-ok" role="status">{{.Msg}}</div>{{end}}

{{if .Unlocked}}
<div class="wp-card">
  <h2>{{T "webprofile.unlocked_title" "Encrypted profile active"}}</h2>
  <p>{{T "webprofile.unlocked_body" "Your settings, cookies, HSTS, bookmarks, history, tabs, site storage, and passwords are encrypted inside Ombrine before being saved to the server. Nothing is stored on this device."}}</p>
  <dl class="wp-meta">
    <dt>{{T "webprofile.status_label" "Sync status"}}</dt><dd>{{.SyncLabel}}</dd>
    <dt>{{T "webprofile.revision_label" "Revision"}}</dt><dd>#{{.Seq}}{{if .UpdatedText}} · {{.UpdatedText}}{{end}}</dd>
    <dt>{{T "webprofile.pending_label" "Pending writes"}}</dt><dd>{{.Pending}}</dd>
    <dt>{{T "webprofile.storage_label" "Server storage"}}</dt><dd>{{.StorageText}}</dd>
  </dl>
  {{if gt .QuotaBytes 0}}<div class="wp-bar" aria-hidden="true"><span style="width:{{.UsagePct}}%"></span></div>{{end}}
  {{if .ServerErr}}<div class="wp-warn">{{.ServerErr}}</div>{{end}}
  <p class="wp-small">{{T "webprofile.rollback_note" "Check the revision number and last-saved time if you suspect the server was restored to an older backup."}}</p>
  <form action="about:webprofile" method="post">
    <div class="wp-acts">
      <button type="submit" class="primary" name="op" value="sync">{{T "webprofile.sync_now" "Sync now"}}</button>
      <button type="submit" name="op" value="refresh">{{T "webprofile.refresh" "Refresh status"}}</button>
      <button type="submit" class="danger" name="op" value="lock" data-guard>{{T "webprofile.lock" "Lock profile"}}</button>
    </div>
  </form>
</div>
{{else if not .Initialized}}
<div class="wp-card">
  <h2>{{T "webprofile.setup_title" "Set up your encrypted profile"}}</h2>
  <p>{{T "webprofile.setup_body" "Your settings, cookies, bookmarks, history, tabs, site data, and passwords are encrypted inside Ombrine before being sent to your server. Nothing is stored on this device."}}</p>
  <div class="wp-warn"><strong>{{T "webprofile.loss_warn_title" "No password recovery:"}}</strong> {{T "webprofile.loss_warn_body" "If you forget this passphrase, your profile is permanently lost. The server stores only encrypted data and cannot recover or reset it."}}</div>
  <form action="about:webprofile" method="post">
    <div class="wp-field">
      <label for="wp-pass">{{T "webprofile.passphrase_new" "Passphrase (at least 12 characters)"}}</label>
      <input id="wp-pass" type="password" name="passphrase" autocomplete="off" maxlength="1024" autofocus>
    </div>
    <div class="wp-field">
      <label for="wp-confirm">{{T "webprofile.passphrase_confirm" "Confirm passphrase"}}</label>
      <input id="wp-confirm" type="password" name="confirm" autocomplete="off" maxlength="1024">
    </div>
    <div class="wp-field">
      <label for="wp-dev">{{T "webprofile.device_label" "Device label (optional, shown only if two devices open this profile at once)"}}</label>
      <input id="wp-dev" type="text" name="device" value="{{.DeviceInput}}" maxlength="64" placeholder="e.g. iPad Safari">
    </div>
    <div class="wp-acts">
      <button type="submit" class="primary" name="op" value="create">{{T "webprofile.create_btn" "Create encrypted profile"}}</button>
      <button type="submit" name="op" value="temporary">{{T "webprofile.temp_btn" "Continue without saving (temporary session)"}}</button>
    </div>
  </form>
</div>
{{else}}
<div class="wp-card">
  <h2>{{T "webprofile.unlock_title" "Unlock your Ombrine profile"}}</h2>
  <p>{{T "webprofile.unlock_body" "Enter your passphrase to decrypt your profile from this server."}}</p>
  {{if .LeaseHeld}}
  <div class="wp-warn" role="alert"><strong>{{T "webprofile.lease_held_title" "Profile is open on another device:"}}</strong> {{.LeaseNotice}}</div>
  {{end}}
  <form action="about:webprofile" method="post">
    <div class="wp-field">
      <label for="wp-pass">{{T "webprofile.passphrase" "Passphrase"}}</label>
      <input id="wp-pass" type="password" name="passphrase" autocomplete="off" maxlength="1024" autofocus>
    </div>
    <div class="wp-field">
      <label for="wp-dev">{{T "webprofile.device_label" "Device label (optional, shown only if two devices open this profile at once)"}}</label>
      <input id="wp-dev" type="text" name="device" value="{{.DeviceInput}}" maxlength="64" placeholder="e.g. iPad Safari">
    </div>
    <div class="wp-acts">
      {{if .LeaseHeld}}
      <button type="submit" class="danger" name="op" value="takeover" data-guard>{{T "webprofile.takeover_btn" "Take over this profile"}}</button>
      <button type="submit" class="primary" name="op" value="unlock">{{T "webprofile.retry_unlock" "Try again"}}</button>
      {{else}}
      <button type="submit" class="primary" name="op" value="unlock">{{T "webprofile.unlock_btn" "Unlock profile"}}</button>
      {{end}}
      <button type="submit" name="op" value="refresh">{{T "webprofile.refresh" "Refresh status"}}</button>
      <button type="submit" name="op" value="temporary">{{T "webprofile.temp_btn" "Continue without saving (temporary session)"}}</button>
    </div>
  </form>
  <p class="wp-small">{{T "webprofile.forgot_note" "Forgotten your passphrase? The server cannot recover it — you can start a new empty profile on the server computer by replacing its profile directory."}}</p>
</div>
{{end}}
{{end}}
</main></body></html>`))

type webProfileData struct {
	Title       string
	Available   bool
	Unlocked    bool
	Initialized bool
	SecureHTTP  bool
	LeaseHeld   bool
	LeaseNotice string
	SyncLabel   string
	Seq         uint64
	UpdatedText string
	Pending     int
	QuotaBytes  int64
	StorageText string
	UsagePct    int
	ServerErr   string
	DeviceInput string
	Msg         string
	Err         string
}

func (p *Page) webProfilePage(q url.Values, ic *ipCtx) string {
	data := webProfileData{
		Title: i18n.T("webprofile.title", "Encrypted profile"),
	}
	host := p.cfg.WebProfile
	if host == nil {
		return renderWebProfile(data)
	}

	var st WebProfileState
	if !ic.Action {
		st = host.Refresh()
	} else {
		st = host.State()
	}

	if ic.Action {
		op := q.Get("op")
		dev := webstore.SanitizeDeviceLabel(q.Get("device"))
		data.DeviceInput = dev
		switch op {
		case "create":
			pass := q.Get("passphrase")
			confirm := q.Get("confirm")
			if pass != confirm {
				data.Err = i18n.T("webprofile.err_mismatch", "The two passphrases do not match.")
			} else if err := host.Create(pass, dev); err != nil {
				data.Err = formatWebProfileErr(err)
				st = host.Refresh()
			} else {
				data.Msg = i18n.T("webprofile.created_msg", "Encrypted profile created. Opening your profile…")
				st = host.State()
			}
		case "unlock", "takeover":
			pass := q.Get("passphrase")
			if pass == "" {
				data.Err = i18n.T("webprofile.err_empty_pass", "Enter your passphrase.")
			} else if err := host.Unlock(pass, dev, op == "takeover"); err != nil {
				data.Err = formatWebProfileErr(err)
				st = host.Refresh()
				var lhe *webstore.LeaseHeldError
				if errors.As(err, &lhe) {
					st.LeaseHeld = true
					st.LeaseDevice = lhe.DeviceLabel
					st.LeaseUntil = lhe.ExpiresAt
				}
			} else {
				data.Msg = i18n.T("webprofile.unlocked_msg", "Profile unlocked. Opening your profile…")
				st = host.State()
			}
		case "refresh":
			st = host.Refresh()
			data.Msg = i18n.T("webprofile.refreshed_msg", "Status refreshed.")
		case "temporary":
			host.ContinueTemporary()
			ic.GoTo = "about:newtab"
		case "sync":
			if err := host.SyncNow(); err != nil {
				data.Err = formatWebProfileErr(err)
			} else {
				data.Msg = i18n.T("webprofile.synced_msg", "Profile synced to server.")
			}
			st = host.State()
		case "lock":
			if err := host.Lock(); err != nil {
				data.Err = formatWebProfileErr(err)
				st = host.State()
			} else {
				data.Msg = i18n.T("webprofile.locked_msg", "Profile locked.")
				st = host.State()
			}
		}
	}

	data.Available = st.Available
	data.Unlocked = st.Unlocked
	data.Initialized = st.Initialized
	data.SecureHTTP = st.SecureHTTP
	data.LeaseHeld = st.LeaseHeld
	data.Seq = st.Seq
	data.Pending = st.Pending
	data.QuotaBytes = st.QuotaBytes
	data.ServerErr = st.ServerErr
	data.SyncLabel = formatSyncState(st.SyncState)
	if !st.UpdatedAt.IsZero() {
		data.UpdatedText = st.UpdatedAt.Local().Format("2006-01-02 15:04:05")
	}
	if st.QuotaBytes > 0 {
		pct := int((st.UsedBytes * 100) / st.QuotaBytes)
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		data.UsagePct = pct
		data.StorageText = i18n.T("webprofile.usage", "{used} of {total} used ({percent}%)", "used", i18n.FormatBytes(i18n.Current(), st.UsedBytes), "total", i18n.FormatBytes(i18n.Current(), st.QuotaBytes), "percent", pct)
	} else {
		data.StorageText = i18n.FormatBytes(i18n.Current(), st.UsedBytes)
	}
	if st.LeaseHeld {
		rem := time.Until(st.LeaseUntil).Round(time.Second)
		if rem < 0 {
			rem = 0
		}
		dev := st.LeaseDevice
		if dev == "" {
			dev = i18n.T("webprofile.another_device", "another device")
		}
		data.LeaseNotice = i18n.T("webprofile.lease_notice", "Currently held by {device} (lease expires in {time}). Two devices cannot save to the same profile at once. Taking over stops the other tab from saving.", "device", dev, "time", rem.String())
	}
	return renderWebProfile(data)
}

func renderWebProfile(data webProfileData) string {
	var buf bytes.Buffer
	_ = webProfileTmpl.Execute(&buf, data)
	return buf.String()
}

func formatSyncState(s string) string {
	switch s {
	case "synced":
		return i18n.T("webprofile.state_synced", "Synced")
	case "pending":
		return i18n.T("webprofile.state_pending", "Saving changes…")
	case "offline":
		return i18n.T("webprofile.state_offline", "Offline — changes kept in memory, retrying")
	case "lease-lost":
		return i18n.T("webprofile.state_lease_lost", "Lease lost — another device took over this profile")
	case "conflict":
		return i18n.T("webprofile.state_conflict", "Conflict — server changed while offline")
	case "quota-exceeded":
		return i18n.T("webprofile.state_quota", "Server storage quota full")
	case "closed":
		return i18n.T("webprofile.state_closed", "Locked")
	default:
		return strings.TrimSpace(s)
	}
}

func formatWebProfileErr(err error) string {
	if err == nil {
		return ""
	}
	var lhe *webstore.LeaseHeldError
	switch {
	case errors.Is(err, webstore.ErrWeakPassphrase):
		return i18n.T("webprofile.err_weak", "Passphrase must be at least 12 characters (ignoring leading and trailing spaces).")
	case errors.Is(err, webstore.ErrWrongPassphrase):
		return i18n.T("webprofile.err_wrong_pass", "Wrong passphrase (or the server's manifest is damaged).")
	case errors.As(err, &lhe):
		dev := lhe.DeviceLabel
		if dev == "" {
			dev = i18n.T("webprofile.another_device", "another device")
		}
		return i18n.T("webprofile.lease_error", "This profile is open on {device}. Close it there, wait for the lease to expire, or choose Take over.", "device", dev)
	case errors.Is(err, webstore.ErrRollback):
		return i18n.T("webprofile.err_rollback", "Server manifest revision rolled back or mismatched; refusing to open.")
	case errors.Is(err, webstore.ErrTampered):
		return i18n.T("webprofile.err_tampered", "Encrypted profile authentication failed (corrupt or modified data).")
	case errors.Is(err, webstore.ErrQuotaExceeded):
		return i18n.T("webprofile.err_quota", "Profile storage quota on the server is full.")
	case errors.Is(err, webstore.ErrUnauthorized):
		return i18n.T("webprofile.err_unauth", "Server rejected the profile token or origin.")
	case errors.Is(err, webstore.ErrRateLimited):
		return i18n.T("webprofile.err_rate", "Too many requests; wait a moment and try again.")
	case errors.Is(err, webstore.ErrUnreachable):
		return i18n.T("webprofile.err_unreachable", "Could not reach the profile server.")
	case errors.Is(err, webstore.ErrAlreadyInitialized):
		return i18n.T("webprofile.err_exists", "A profile already exists on the server; refresh to unlock it.")
	case errors.Is(err, webstore.ErrLeaseLost):
		return i18n.T("webprofile.err_lease_lost", "Another device took over this profile; changes here are not being saved.")
	case errors.Is(err, webstore.ErrConflict):
		return i18n.T("webprofile.err_conflict", "The profile changed on the server while you were offline.")
	default:
		return webstore.SanitizeDeviceLabel(err.Error())
	}
}
