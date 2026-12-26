# agent: open items

- DONE (already fixed in `agent/netobs.go` via `ObserveStream` /
  `netload.StreamObserver`; `TestE2EConsoleAndNetwork` passes).
- Attached mode: popups opened by an agent's tab (target=_blank,
  window.open) are not owned by the session (ui marks only tabs opened
  with browser_tabs new), so the session needs all_tabs to use them; the
  click result says so. The ui host could report the opener tab so the
  controller can hand the popup to the opener's session.
- `-mcp` without a download manager refuses downloads (reported in the
  action result). Saving them into -mcp-out and reading them back would
  need a download.Manager in agent.Headless.
- Modern (2026-07-28) HTTP clients must echo the Mcp-Grant header
  (mcp.GrantHeader); a client that cannot is re-prompted on each request.
  Revisit if the MCP specification standardizes per-client state.

## From the assistant's security review (fs-assist, 2026-12-23)

Found by an independent review of the in-browser assistant; outside
assistant/, so recorded here for the agent owner.

- DONE (already fixed: `keyAttrs` in `agent/tools_page.go` and
  `Doc.AgentOuterHTML` mask password `value` attributes).
- Script-opened windows: DONE for assistant sessions outside YOLO
  (2026-12-25) — `assistant/browser.go` (`effectGate`) now confirms
  unexpected `AgentEffectNewTab` popups (`window.open` from non-link
  controls or links whose script opens a different URL), even when "ask
  before acting" is off.
- Redirects: browser_navigate to an address the gate allowed may
  redirect cross-origin carrying its query. Consider reporting the
  final address in the result and letting a session refuse cross-origin
  redirects of agent navigations.
- Upload jail (`tools_input.go` `readUploads` and `checkUploadDir`): DONE
  (`readUploads` already uses `os.OpenRoot`, rejects `..` segments and
  tracks the remaining upload budget; `ui/agent_prefs.go` rejects
  default and custom profile dirs; 2026-12-25: `ui/assistant_settings.go`
  now also passes the active custom profile dir to `checkUploadDir`).
- ui (attached mode): Stop / Disconnect should also cancel approval and
  permission prompts still open (mcp now voids an approval answered
  across a Stop, but the dialog stays up until answered); and session
  lifecycle (approved, denied, stopped, disconnected) could go to the
  audit log next to the tool calls.
- browser_text mode=dump loads the page again with the profile's loader
  (the tab's JavaScript setting, recording and offline emulation apply);
  in the GUI the tab's content blocker and user agent are not carried
  over. Rendering the tab's own document as a text grid would need an
  engine entry point that lays out a non-text-mode document in cells.
