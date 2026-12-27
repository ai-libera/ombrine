package ui

import (
	"image"
	"math"

	"browser/a11y"
	"browser/internal/geom"
	"browser/internal/i18n"
	"browser/platform"
)

const (
	dockAXDocument = iota
	dockAXOpen
	dockAXSplitter
	dockAXClose
	dockAXCount
	dockResizeStep = 24
)

func (b *Browser) pageAXBounds() geom.Rect {
	return inspectAXRect(image.Rect(b.pageX(), b.ch, b.w-b.assistPageDevW(), b.h-b.dockRect().Dy()))
}

func inspectAXRect(r image.Rectangle) geom.Rect {
	return geom.Rect{Min: geom.Pt(float64(r.Min.X), float64(r.Min.Y)), Max: geom.Pt(float64(r.Max.X), float64(r.Max.Y))}
}

func (b *Browser) inspectDockControls() [3]image.Rectangle {
	r := b.dockRect()
	r.Max.Y = b.dockBody().Min.Y
	left := r.Min.X + int(math.Ceil(150*b.scale))
	right := r.Max.X - int(math.Ceil(32*b.scale))
	return [3]image.Rectangle{
		image.Rect(r.Min.X, r.Min.Y, left, r.Max.Y),
		image.Rect(left, r.Min.Y, right, r.Max.Y),
		image.Rect(right, r.Min.Y, r.Max.X, r.Max.Y),
	}
}

func (b *Browser) detachInspectAccessibility() {
	ax := b.acc.ax
	if ax.dock == nil {
		return
	}
	ax.dockTree.SetHandler(nil, nil)
	ax.hub.RemoveTree(ax.dockTree)
	ax.dock.page.SetAccessibility(nil)
	ax.dock, ax.dockTree = nil, nil
}

func (b *Browser) reconcileInspectAccessibility() bool {
	ax := b.acc.ax
	d := b.activeDock()
	if t := b.cur(); b.winHidden || t == nil || t.dialog != nil || t.print != nil {
		d = nil
	}
	changed := ax.dock != d
	if changed {
		b.detachInspectAccessibility()
		if d != nil {
			if d.axID == 0 {
				d.axID = ax.nextID
				ax.nextID += dockAXCount
			}
			ax.dock, ax.dockTree = d, ax.hub.NewTree()
			d.page.SetAccessibility(ax.dockTree)
		}
	}
	if ax.dockTree != nil {
		r := b.dockBody()
		ax.dockTree.SetOrigin(float64(r.Min.X), float64(r.Min.Y), inspectAXRect(r))
	}
	return changed
}

func (b *Browser) inspectAXNodes(kids []a11y.NodeID, nodes []a11y.Node, names map[a11y.NodeID]string, focus a11y.NodeID) ([]a11y.NodeID, []a11y.Node, a11y.NodeID) {
	ax := b.acc.ax
	d := ax.dock
	if d == nil {
		return kids, nodes, focus
	}
	r := b.inspectDockControls()
	parts := [...]a11y.Node{
		{Role: a11y.RoleWebView, Name: i18n.T("inspectpage.tools", "Developer tools"), Bounds: inspectAXRect(b.dockBody()), ChildTree: ax.dockTree.ID()},
		{Role: a11y.RoleButton, Name: i18n.T("inspect.open_tab", "Open in tab"), Bounds: inspectAXRect(r[dockAXOpen-1])},
		{Role: a11y.RoleSplitter, Name: i18n.T("inspectpage.resize", "Resize"), Bounds: inspectAXRect(r[dockAXSplitter-1]),
			HasRange: true, ValueMin: 160, ValueMax: b.clampDockHeight(math.Inf(1)), ValueNow: b.clampDockHeight(d.height), ValueStep: dockResizeStep,
			Controls: []a11y.NodeID{d.axID + dockAXDocument}},
		{Role: a11y.RoleButton, Name: i18n.T("common.close", "Close"), Bounds: inspectAXRect(r[dockAXClose-1])},
	}
	dockFocused := focus == axWebView && b.dockFocused()
	for _, part := range []int{dockAXOpen, dockAXSplitter, dockAXClose, dockAXDocument} {
		n := parts[part]
		n.ID, n.Parent, n.NameFrom = d.axID+a11y.NodeID(part), axWindow, a11y.NameFromAttribute
		n.States, n.Actions = a11y.StateShowing|a11y.StateFocusable, a11y.ActDefault|a11y.ActFocus
		if part == dockAXSplitter {
			n.States |= a11y.StateHorizontal
			n.Actions = a11y.ActFocus | a11y.ActSetValue | a11y.ActIncrement
		}
		if part == dockAXOpen && !b.canOpenInspectTab(b.cur()) {
			n.States, n.Actions = a11y.StateShowing|a11y.StateDisabled, 0
		}
		if dockFocused && d.part == part {
			n.States |= a11y.StateFocused | a11y.StateFocusVisible
			focus = n.ID
		}
		kids, nodes = append(kids, n.ID), append(nodes, n)
		names[n.ID] = "inspectdock"
	}
	return kids, nodes, focus
}

func (b *Browser) inspectDockAXAction(a a11y.Action) {
	d := b.activeDock()
	if d == nil || b.winHidden || b.acc.ax.dock != d {
		return
	}
	t := b.cur()
	if t.dialog != nil || t.print != nil {
		return
	}
	part := int(a.Node - d.axID)
	switch a.Kind {
	case a11y.DoFocus:
		if part != dockAXOpen || b.canOpenInspectTab(t) {
			b.focusInspectDock(part)
		}
	case a11y.DoBlur:
		b.focusPage(0)
	case a11y.DoDefault:
		b.activateInspectDock(part)
	case a11y.DoIncrement, a11y.DoDecrement, a11y.DoSetValue:
		if part != dockAXSplitter {
			return
		}
		h := b.clampDockHeight(d.height)
		switch a.Kind {
		case a11y.DoIncrement:
			h += dockResizeStep
		case a11y.DoDecrement:
			h -= dockResizeStep
		case a11y.DoSetValue:
			if math.IsNaN(a.Number) || math.IsInf(a.Number, 0) {
				return
			}
			h = a.Number
		}
		b.setInspectDockHeight(d, h)
	}
}

func (b *Browser) activateInspectDock(part int) {
	t := b.cur()
	switch part {
	case dockAXDocument:
		b.focusInspectDock(part)
	case dockAXOpen:
		if b.canOpenInspectTab(t) {
			b.openInspector(t, "")
		}
	case dockAXClose:
		b.closeInspectDock(t)
		b.resizePage()
	}
}

func (b *Browser) setInspectDockHeight(d *inspectDock, h float64) {
	d.height = b.clampDockHeight(h)
	b.resizePage()
}

func (b *Browser) inspectDockControlKey(e platform.KeyEvent, d *inspectDock) bool {
	if d.part == dockAXDocument {
		return false
	}
	if !e.Down {
		return true
	}
	switch e.Key {
	case "Enter", " ":
		b.activateInspectDock(d.part)
	case "ArrowUp", "ArrowDown":
		if d.part == dockAXSplitter {
			step := float64(dockResizeStep)
			if e.Key == "ArrowDown" {
				step = -step
			}
			b.setInspectDockHeight(d, b.clampDockHeight(d.height)+step)
		}
	case "Tab":
		part := d.part + 1
		if e.Mods.Shift() {
			part = d.part - 1
			if part == dockAXOpen && !b.canOpenInspectTab(b.cur()) {
				part = dockAXDocument
			}
		}
		b.focusInspectDock(part % dockAXCount)
	}
	return true
}
