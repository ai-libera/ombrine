package engine

import (
	"strings"
	"unicode/utf8"

	"browser/js"
)

// In a browser with an inspection host, Sources is available even when
// the inspector opens after load. Bound retained bytes per document,
// including on tabs that are never inspected.
const (
	inspectSourceCount = 128
	inspectSourceBytes = 512 << 10
	inspectSourceTotal = 2 << 20
	inspectSourceName  = 2048
)

type inspectSource struct {
	Name, Text                string
	Size                      int // bytes of the decoded script before clipping
	Inline, Module, Truncated bool
	SourceID                  [32]byte
	nameClipped               bool
}

type inspectSourceLog struct {
	entries []inspectSource
	bytes   int
	omitted bool
}

// rememberSource runs on the page loop, after policy checks and decoding.
// Keep a copy of the exact source sent for execution. Script nodes can
// change or disappear and fetching the URL again could have side effects.
func (ds *docState) rememberSource(name, src string, inline, module bool) {
	// Precompiled scripts also enter here directly from the engine,
	// independently of the window's OnScriptSource hook.
	if ds.p == nil || ds.p.cfg.Inspect == nil || ds.parent != nil || !ds.scripting || ds.unloaded || agentInternal(ds) || src == "" {
		return
	}
	log := &ds.sources
	if log.omitted {
		return
	}
	// Imported modules and <script type=module> share a module map keyed by
	// URL. The runtime keeps the first copy. Inline modules have unique URLs.
	if module && len(name) <= inspectSourceName {
		for i := range log.entries {
			if prev := &log.entries[i]; prev.Module && !prev.nameClipped && prev.Name == name {
				return
			}
		}
	}
	if len(log.entries) >= inspectSourceCount || log.bytes >= inspectSourceTotal {
		log.omitted = true
		return
	}
	n := min(len(src), inspectSourceBytes, inspectSourceTotal-log.bytes)
	if n < len(src) {
		for n > 0 && !utf8.RuneStart(src[n]) {
			n--
		}
	}
	if n == 0 {
		log.omitted = true
		return
	}
	// Clone both prefixes so a tiny slice never pins a large input.
	clipped := len(name) > inspectSourceName
	if clipped {
		name = truncateUTF8(name, inspectSourceName-len("…"))
	}
	log.entries = append(log.entries, inspectSource{
		Name: strings.Clone(name), nameClipped: clipped,
		Text: strings.Clone(src[:n]), Size: len(src), Truncated: n < len(src),
		Inline: inline, Module: module,
	})
	log.bytes += n
	// Only complete scripts can be paired with the interpreter's listing.
	if !clipped && n == len(src) {
		if rt := scriptRuntime(ds); rt != nil {
			if module {
				rt.ExpectDebugModuleBytecode(name, src)
			} else {
				rt.ExpectDebugBytecode(name, src)
			}
		}
	}
}

// inspectSources returns an immutable snapshot for about:inspect. Compute
// trace identities only on demand. A partial script cannot match a frame.
func inspectSources(d *Doc) ([]inspectSource, bool) {
	ds := d.ds
	if ds == nil || ds.parent != nil || !ds.scripting || ds.unloaded || agentInternal(ds) {
		return nil, false
	}
	log := &ds.sources
	for i := range log.entries {
		s := &log.entries[i]
		if !s.Truncated && !s.nameClipped && s.SourceID == ([32]byte{}) {
			if s.Module {
				s.SourceID = js.DebugModuleSourceID(s.Name, s.Text)
			} else {
				s.SourceID = js.DebugSourceID(s.Name, s.Text)
			}
		}
	}
	return append([]inspectSource(nil), log.entries...), log.omitted
}
