package engine

import (
	"browser/js"
	"weak"
)

// InspectConsoleDetails is an immutable UI-only addition to a log line.
// A weak identity ties it to a particular top-level document. It never
// holds a page, interpreter object, property handle or callback alive.
type InspectConsoleDetails struct {
	doc    weak.Pointer[docState]
	values []js.DebugPreview
	caller js.DebugLocation
}

// captureConsole runs synchronously on the target loop, after the
// per-window and per-page log limits. An ordinary observer gets only text.
func (p *Page) captureConsole(o AgentObserver, ds *docState, level, msg string, args []js.Value) bool {
	rec, ok := o.(interface {
		InspectConsole(*Page, string, string, *InspectConsoleDetails)
	})
	if !ok || p.cfg.Inspect == nil || ds == nil || ds.parent != nil || ds != p.cur || ds.unloaded ||
		!ds.scripting || agentInternal(ds) {
		return false
	}
	rt := scriptRuntime(ds)
	if rt == nil {
		return false
	}
	values, caller := rt.DebugPreviews(args), rt.DebugCaller()
	if len(values) == 0 && caller.Line == 0 {
		return false
	}
	rec.InspectConsole(p, level, msg, &InspectConsoleDetails{doc: weak.Make(ds), values: values, caller: caller})
	return true
}
