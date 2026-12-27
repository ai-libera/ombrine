package webapi

import (
	"math"
	"strings"

	"browser/dom"
	"browser/js"
)

// DiscardHistory copies only small data trees. A structured clone can also
// contain host objects, huge sparse arrays, shared references and cycles.
func (w *Window) DiscardHistory() any {
	root, _ := w.historyState.(*sval)
	seen := make(map[*sval]bool)
	nodes, left := 256, 16<<10
	var copyValue func(*sval, int) *sval
	copyValue = func(s *sval, depth int) *sval {
		if s == nil || depth > 16 || nodes == 0 || len(s.s) > left {
			return nil
		}
		nodes--
		left -= len(s.s)
		out := &sval{kind: s.kind}
		switch s.kind {
		case svUndefined, svNull, svBool, svNumber, svString:
			out.b, out.f, out.s = s.b, s.f, strings.Clone(s.s)
		case svArray, svObject:
			if seen[s] {
				return nil
			}
			seen[s] = true
			if len(s.keys) != len(s.vals) || len(s.keys) > nodes || s.length < 0 || s.length > 256 {
				return nil
			}
			out.length = s.length
			for i, key := range s.keys {
				if len(key) > left {
					return nil
				}
				left -= len(key)
				v := copyValue(s.vals[i], depth+1)
				if v == nil {
					return nil
				}
				out.keys = append(out.keys, strings.Clone(key))
				out.vals = append(out.vals, v)
			}
		default:
			return nil
		}
		return out
	}
	if s := copyValue(root, 0); s != nil {
		return s
	}
	return nil
}

// RestoreDiscardHistory seeds the new realm before its first script.
func (w *Window) RestoreDiscardHistory(state any) {
	w.historyState = state
	w.historyStateJS = js.Undefined
}

// DiscardMedia reads the selected resource without creating a player.
func (w *Window) DiscardMedia(n *dom.Node) (string, float64) {
	m, _ := n.UserData(fkMediaEl).(*mediaEl)
	if m == nil || m.w != w || m.err != nil || len(m.currentSrc) > 2048 ||
		(!strings.HasPrefix(m.currentSrc, "https://") && !strings.HasPrefix(m.currentSrc, "http://")) {
		return "", 0
	}
	t := m.position()
	if m.readyState == haveNothing {
		t = m.defStartPos
		// A deferred resource may be discarded again before Play.
		if seek := m.discardSeek; seek != nil && m.currentSrc == seek.src {
			t = seek.position
		}
	}
	if math.IsNaN(t) || t < 0 || t > 1e9 {
		return "", 0
	}
	return m.currentSrc, t
}

type discardSeek struct {
	src      string
	position float64
}

// RestoreDiscardMedia may run before resource selection. Tie the seek to
// this load and check currentSrc when metadata arrives, after any fallback.
func (w *Window) RestoreDiscardMedia(n *dom.Node, src string, t float64) {
	if !isMediaNode(n) || src == "" || len(src) > 2048 || !(t > 0 && t <= 1e9) {
		return
	}
	m, _ := n.UserData(fkMediaEl).(*mediaEl)
	if m == nil || m.w != w || !m.paused || m.err != nil || m.seeking || m.defStartPos != 0 {
		return
	}
	if m.readyState == haveNothing {
		m.discardSeek = &discardSeek{src, t}
	} else if m.currentSrc == src && m.position() == 0 {
		w.MediaCommand(n, "seek", t)
	}
}
