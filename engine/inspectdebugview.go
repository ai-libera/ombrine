package engine

// During a pause the ordinary page-eval form is absent. A separate form
// reads a name from the selected snapshot, with no deferred evaluation.
const inspectLocalHTML = `
<form class="evalf" action="about:inspect" method="post"><input type="hidden" name="op" value="local">
<input type="hidden" name="document" value="{{.Document}}"><input type="hidden" name="pause" value="{{.PauseID}}">
<input type="hidden" name="frame" value="{{.Frame}}"><span class="pr" aria-hidden="true">›</span>
<input type="text" name="local" id="local-{{.PauseID}}-{{.Frame}}" maxlength="128" autocomplete="off" spellcheck="false"
placeholder="{{T "inspectdebug.local_name" "Variable name in the selected frame"}}" aria-label="{{T "inspectdebug.local_name" "Variable name in the selected frame"}}">
<button type="submit">{{T "inspectdebug.lookup" "Look up"}}</button></form>
<p class="hint">{{T "inspectdebug.local_hint" "While paused, enter a name to read its saved value. Resume to run JavaScript."}}</p>`

const inspectPausedBarHTML = `
{{if and .Paused (ne .View "debug")}}
<form class="bar dbg-pause" action="about:inspect" method="post"><input type="hidden" name="op" value="debugbar">
<input type="hidden" name="document" value="{{.Document}}"><input type="hidden" name="pause" value="{{.PauseID}}">
<strong>{{T "inspectpage.paused" "Paused"}}</strong>
<button type="submit" name="cmd" value="debug">{{T "inspectpage.debug" "Debugger"}}</button>
<button type="submit" name="cmd" value="resume">{{T "inspectpage.resume" "Resume"}}</button>
<span class="note">{{if .Display}}{{.Display.Name}} · {{.Display.Line}}:{{.Display.Column}}{{else}}{{.Trace.Name}} · {{.Trace.Line}}:{{.Trace.Column}}{{end}}</span>
<span class="note">{{T "inspectpage.auto_resume" "Resumes automatically after 60 seconds."}}</span></form>
{{end}}`

const inspectLineOptionsHTML = `
{{if $.Paused}}<input type="hidden" name="pause" value="{{$.PauseID}}">{{end}}
<input type="hidden" name="revision" value="{{$.PointRevision}}">
<input name="condition" type="text" id="condition-{{$.Document}}-{{.ID}}-{{.Line}}" maxlength="256" placeholder="{{T "inspectdebug.condition" "Condition (optional)"}}"
title="{{T "inspectdebug.bad_condition" "Use a variable name, !name, a strict comparison such as name === 'blue', or a number test such as count >= 3."}}"
aria-label="{{T "inspectdebug.condition" "Condition (optional)"}}" value="{{$.SelectedCondition}}" autocomplete="off" spellcheck="false">`

const inspectBreakpointHTML = `
{{if .Multiple}}<strong>{{T "inspectdebug.points" "Breakpoints"}} · {{len .Points}}</strong>
{{else if .Exceptions}}<strong>{{T "inspectdebug.exceptions" "Pause on exceptions"}}</strong>
{{else if .TraceLine}}<strong>{{T "inspectpage.break_line" "Breakpoint on line {n}" "n" .TraceLine}}</strong>
{{else}}<strong>{{T "inspectpage.break_stmt" "Breakpoint on debugger;"}}</strong>{{end}}
{{if not .Multiple}}<span class="note">{{T "inspectpage.break_hits" "Hits {n}" "n" .Hits}}</span>{{end}}`

// Each row refers to a particular revision of the displayed choices. A
// delayed removal cannot shift from one breakpoint to a different one.
const inspectPointListHTML = `
{{if and .Points (or .Multiple .TraceLine)}}
<section class="detail dbg-points">
{{range $i, $p := .Points}}
<form class="bar" method="post" action="about:inspect"><input type="hidden" name="op" value="point">
<input type="hidden" name="document" value="{{$.Document}}"><input type="hidden" name="revision" value="{{$.PointRevision}}">
{{if $.Paused}}<input type="hidden" name="pause" value="{{$.PauseID}}">{{end}}
<input type="hidden" name="point" value="{{$i}}">
{{if .Exception}}<strong>{{T "inspectdebug.exceptions" "Pause on exceptions"}}</strong>
{{else if .Line}}
{{if .Bound}}<button type="submit" name="cmd" value="show" class="link">{{if .OriginalLine}}{{.Original}} · {{.OriginalLine}}{{else}}{{.Name}} · {{.Line}}{{end}}</button>
{{if .OriginalLine}}<span class="note">{{.Name}} · {{.Line}}</span>{{end}}
{{else}}<span>{{.Name}} · {{.Line}}</span><span class="note">{{T "inspectdebug.pending" "Waiting for a matching script"}}</span>{{end}}
{{else}}<strong>{{T "inspectpage.break_stmt" "Breakpoint on debugger;"}}</strong>{{end}}
{{if .Condition}}<code>{{.Condition}}</code>{{end}}
{{if $.Multiple}}<span class="note">{{T "inspectpage.break_hits" "Hits {n}" "n" .Hits}}</span>
<button type="submit" name="cmd" value="drop">{{T "inspectpage.break_remove" "Remove breakpoint"}}</button>{{end}}
</form>
{{end}}</section>{{end}}`

const inspectLocationHTML = `
{{if .Display}}<div class="hint">{{if .Formatted}}{{T "inspectdebug.formatted" "Formatted source"}} · {{end}}{{.Display.Name}} · {{.Display.Line}}:{{.Display.Column}}</div><pre>{{.Display.Text}}</pre>{{end}}
{{if .Formatted}}<div class="hint">{{T "inspectmap.generated" "Generated source"}} · {{.Trace.Line}}:{{.Trace.Column}}</div>{{else}}
<div class="hint">{{.Trace.Name}} · {{.Trace.Line}}:{{.Trace.Column}}</div>
<pre>{{.Trace.Source}}</pre>{{end}}
{{if eq .Trace.Reason "exception"}}<p class="warn">{{T "inspectdebug.exception" "Exception"}} · {{.Trace.Exception}}</p>{{end}}`

const inspectPauseHTML = `
{{if .Paused}}
<section class="detail">
<form class="bar" method="post" action="about:inspect"><input type="hidden" name="op" value="debug">
<input type="hidden" name="revision" value="{{.PointRevision}}">
<input type="hidden" name="document" value="{{.Document}}"><input type="hidden" name="pause" value="{{.PauseID}}">
<input type="hidden" name="frame" value="{{.Frame}}">
<strong>{{T "inspectpage.paused" "Paused"}}</strong>
<button type="submit" name="cmd" value="resume">{{T "inspectpage.resume" "Resume"}}</button>
<button type="submit" name="cmd" value="into">{{T "inspectpage.into" "Step into"}}</button>
<button type="submit" name="cmd" value="over">{{T "inspectpage.over" "Step over"}}</button>
<button type="submit" name="cmd" value="out">{{T "inspectpage.out" "Step out"}}</button>
{{if .CanOpenSource}}<button type="submit" name="cmd" value="source">{{T "inspectpage.open_source" "Open in Sources"}}</button>{{end}}
{{if .Breakpoint}}<button type="submit" name="cmd" value="remove">{{if .Multiple}}{{T "inspectdebug.resume_clear" "Remove all and resume"}}{{else}}{{T "inspectpage.break_resume_remove" "Remove and resume"}}{{end}}</button>
` + inspectBreakpointHTML + `
<span class="note">{{T "inspectpage.break_timeout" "After 60 seconds, the page resumes and breakpoints are removed."}}</span>
{{else}}<span class="note">{{T "inspectpage.auto_resume" "Resumes automatically after 60 seconds."}}</span>{{end}}</form>
` + inspectLocationHTML + `
{{if .Frames}}
<form class="bar" method="post" action="about:inspect"><input type="hidden" name="op" value="frame">
<input type="hidden" name="document" value="{{.Document}}"><input type="hidden" name="pause" value="{{.PauseID}}">
<strong>{{T "inspectpage.stack" "Call stack"}}</strong>
{{range $i, $f := .Frames}}<button type="submit" name="pick" value="{{$i}}" title="{{.Name}} · {{.Line}}:{{.Column}}"{{if eq $.Frame $i}} aria-current="true" class="selected-frame"{{end}}>#{{$i}} {{.Function}} · {{.Line}}:{{.Column}}</button>{{end}}</form>
{{else}}<h2>{{T "inspectpage.stack" "Call stack"}}</h2><pre>{{.Trace.Stack}}</pre>{{end}}
<h2>{{T "inspectpage.args" "Arguments"}}</h2><pre>{{.Trace.Arguments}}</pre>
<form class="bar" method="post" action="about:inspect"><input type="hidden" name="op" value="watch">
<input type="hidden" name="document" value="{{.Document}}"><input type="hidden" name="pause" value="{{.PauseID}}">
<input type="hidden" name="frame" value="{{.Frame}}">
<input name="binding" type="text" maxlength="128" autocomplete="off" spellcheck="false" aria-label="{{T "inspectpage.watch" "Watch variable"}}">
<button type="submit">{{T "inspectpage.watch" "Watch variable"}}</button>
</form>
{{range .Watches}}<form class="bar" method="post" action="about:inspect"><input type="hidden" name="op" value="watch">
<input type="hidden" name="document" value="{{$.Document}}"><input type="hidden" name="pause" value="{{$.PauseID}}"><input type="hidden" name="frame" value="{{$.Frame}}">
<code>{{.K}} = {{.V}}</code><button class="link" type="submit" name="forget" value="{{.K}}" aria-label="{{T "inspectdebug.forget" "Stop watching {name}" "name" .K}}">×</button></form>
` + inspectBindingHTML + `{{end}}
<h2>{{T "inspectpage.locals" "Local variables"}}</h2>
<table class="kv">{{range .Locals}}<tr><td class="k">{{.K}}</td><td class="v">{{if .Preview}}` + inspectBindingHTML + `{{else}}{{.V}}{{end}}</td></tr>{{end}}</table>
</section>
{{else}}`
