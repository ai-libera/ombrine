package engine

import (
	"fmt"
	"sort"

	"browser/css"
	"browser/dom"
	"browser/internal/i18n"
	"browser/webapi"
)

// These are facts from the current document's own renderer and CSS
// parser. Console strings are page-controlled and are never interpreted
// as engine diagnostics.
type inspectDiagnostics struct {
	Tiled, Direct, Unchanged                    int
	Fallbacks                                   []inspectKV
	Sheets, Rules, Declarations, Inline, Errors int
	Limited                                     bool
	Issues                                      []inspectCSSIssue
}

type inspectCSSIssue struct {
	Reason, Name, Value, Selector, Source string
}

func (v inspectDiagnostics) signature(h *fnvHash) {
	for _, n := range []int{v.Tiled, v.Direct, v.Unchanged, v.Sheets, v.Rules, v.Declarations, v.Inline, v.Errors} {
		h.int(int64(n))
	}
	h.bool(v.Limited)
	for _, f := range v.Fallbacks {
		h.str(f.K)
		h.str(f.V)
	}
	for _, issue := range v.Issues {
		h.str(issue.Reason)
		h.str(issue.Name)
		h.str(issue.Value)
		h.str(issue.Selector)
		h.str(issue.Source)
	}
}

func inspectDiagnose(d *Doc) (v inspectDiagnostics) {
	ds := d.ds
	if ds == nil || ds.unloaded || ds.parent != nil || agentInternal(ds) {
		return
	}
	add := func(label string, count int) {
		if count > 0 {
			v.Fallbacks = append(v.Fallbacks, inspectKV{label, fmt.Sprint(count)})
		}
	}
	if l := ds.inspectPaint; l != nil {
		v.Tiled, v.Direct, v.Unchanged = l.tiled, l.total-l.tiled, l.unchanged
		for reason, count := range l.fallbacks {
			add(i18n.T("inspectpage.direct", "Direct paint")+" · "+agentClean(reason, 128), count)
		}
		sort.Slice(v.Fallbacks, func(i, j int) bool { return v.Fallbacks[i].K < v.Fallbacks[j].K })
	}

	// Read final load state only. Don't touch fetch workers, request
	// details, font selection, system names or deferred decoders.
	var broken, deferred, failed, expired int
	if len(ds.images) <= 2*maxResourcesPerDoc {
		for _, e := range ds.images {
			if e.state == imgBroken || e.decodeBroken {
				broken++
			} else if e.evicted && e.failed {
				deferred++
			}
		}
	} else {
		v.Limited = true
	}
	if f := ds.wfonts; f != nil {
		for _, face := range f.css[:min(len(f.css), maxDocFontFaces)] {
			if face.expired {
				expired++
			} else if face.status == webapi.FontFaceError {
				failed++
			}
		}
	}
	add(i18n.T("inspectpage.broken_images", "Images that failed to load or decode"), broken)
	add(i18n.T("inspectpage.deferred_images", "Image decodes deferred by the memory budget"), deferred)
	add(i18n.T("inspectpage.failed_fonts", "Web fonts that failed to load"), failed)
	add(i18n.T("inspectpage.expired_fonts", "Web fonts past the font-display deadline"), expired)

	if ds.doc == nil || ds.res == nil || ds.layoutBusy {
		v.Limited = true
		return
	}
	// Collect only bounded light-DOM inputs. Never call SheetOwners or
	// Settle here: either can cause synchronization work on the page.
	var styles, attrs []*dom.Node
	n := ds.doc.FirstChild
	for i := 0; n != nil && i < 4096; i, n = i+1, n.NextInTree(&ds.doc.Node) {
		if n.Type != dom.ElementNode {
			continue
		}
		if n.LocalName == "style" {
			if len(styles) < 64 {
				styles = append(styles, n)
			} else {
				v.Limited = true
			}
		}
		if len(n.Attrs) > inspectMaxAttrs {
			v.Limited = true
			continue
		}
		if n.GetAttr("style") != "" {
			if len(attrs) < 64 {
				attrs = append(attrs, n)
			} else {
				v.Limited = true
			}
		}
	}
	v.Limited = v.Limited || n != nil
	report := ds.res.Engine.InspectDiagnostics(func(s *css.Stylesheet) bool {
		// Treat unknown provenance as unreadable. An inline sheet must
		// match the resolver's actual parsed object for its owner.
		if clean, known := ds.styleSheetOriginClean(s); known {
			return clean
		}
		for _, node := range styles {
			if ds.res.InlineSheet(s, node) {
				return true
			}
		}
		return false
	})
	for _, node := range attrs {
		report.AddInline(inspectLabel(node), node.GetAttr("style"))
	}
	v.Sheets, v.Rules, v.Declarations, v.Inline, v.Errors = report.Sheets, report.Rules, report.Declarations, report.Inline, report.Errors
	v.Limited = v.Limited || report.Limited
	for _, issue := range report.Issues {
		var reason string
		switch issue.Kind {
		case "at-rule":
			reason = i18n.T("inspectpage.css_at", "Unknown at-rule")
		case "property":
			reason = i18n.T("inspectpage.css_property", "Unknown property")
		case "value":
			reason = i18n.T("inspectpage.css_value", "Invalid or unsupported value")
		case "unimplemented":
			reason = i18n.T("inspectpage.css_ignored", "Parsed without effect")
		default:
			continue
		}
		v.Issues = append(v.Issues, inspectCSSIssue{reason, agentClean(issue.Name, 128), agentClean(issue.Value, 256),
			agentClean(issue.Selector, 160), agentClean(issue.Source, 256)})
	}
	return
}

const inspectDiagnosticsHTML = `
{{with .Engine.Diagnostics}}<section id="diagnostics">
<h2>{{T "inspectpage.render_fallbacks" "Rendering fallbacks"}}</h2>
<p class="hint">{{T "inspectpage.loop_counts" "Page-loop frames for this document. The counts exclude compositor-only updates."}}</p>
<div class="facts">
<div class="fact">{{T "inspectpage.tiled" "Tiled"}}<strong>{{.Tiled}}</strong></div>
<div class="fact">{{T "inspectpage.direct" "Direct paint"}}<strong>{{.Direct}}</strong></div>
<div class="fact">{{T "inspectpage.unchanged" "No repaint needed"}}<strong>{{.Unchanged}}</strong></div>
</div>
{{if .Fallbacks}}<table class="net"><tbody>
{{range .Fallbacks}}<tr><td>{{.K}}</td><td class="num">{{.V}}</td></tr>{{end}}
</tbody></table>{{else}}<p class="hint">{{T "inspectpage.no_fallbacks" "No rendering fallbacks recorded."}}</p>{{end}}
<h2>{{T "inspectpage.css_report" "CSS compatibility"}}</h2>
<p class="hint">{{T "inspectpage.css_scope" "Checks readable author stylesheets and inline styles in the top document. Some findings may be intentional fallbacks or inside conditional rules."}}</p>
<div class="facts">
<div class="fact">{{T "inspectpage.sheet_count" "Stylesheets"}}<strong>{{.Sheets}}</strong></div>
<div class="fact">{{T "inspectpage.inline_count" "Style attributes"}}<strong>{{.Inline}}</strong></div>
<div class="fact">{{T "inspectpage.decl_count" "Declarations"}}<strong>{{.Declarations}}</strong></div>
<div class="fact">{{T "inspectpage.css_errors" "Stylesheet parse errors"}}<strong>{{.Errors}}</strong></div>
</div>
{{if .Limited}}<p class="hint">{{T "inspectpage.diag_limit" "Partial report. Some content exceeded the inspection limits."}}</p>{{end}}
{{if .Issues}}<table class="net" style="table-layout:fixed"><thead><tr>
<th style="width:24%">{{T "inspectpage.k_type" "Type"}}</th><th>{{T "inspectpage.css_input" "CSS input"}}</th><th>{{T "inspectpage.sources" "Sources"}}</th>
</tr></thead><tbody>{{range .Issues}}<tr>
<td>{{.Reason}}</td><td class="mono wrap"><strong>{{.Name}}</strong> {{.Value}}</td>
<td class="wrap"><div class="mono">{{.Selector}}</div>{{.Source}}</td></tr>{{end}}</tbody></table>
{{else}}<p class="note">{{T "inspectpage.css_clean" "No unsupported CSS found in the checked declarations and rules."}}</p>{{end}}
</section>{{end}}
`
