package engine

import (
	"context"
	"errors"
	"strings"

	"browser/dom"
	"browser/js"
)

const WebDriverElement = "element-6066-11e4-a52e-4f735466cecf"

var ErrStaleElement = errors.New("stale element reference")

// References belong to one window and one live document.
type driverClone struct {
	doc    *Doc
	prefix string
	err    error
}

func (c *driverClone) element(n *dom.Node) string {
	if n.Type != dom.ElementNode || n.OwnerDocument != c.doc.Document() || !n.IsConnected() {
		c.err = ErrStaleElement
		return "null"
	}
	return `{"` + WebDriverElement + `":` + agentJSONQuote(c.prefix+c.doc.AgentRef(n)) + "}"
}

func (c *driverClone) argument(w *webWindow, x any, depth int) js.Value {
	if depth > 64 {
		c.err = errors.New("argument too deep")
		return js.Null
	}
	rt := w.Runtime()
	switch v := x.(type) {
	case string:
		return js.String(v)
	case float64:
		return js.Number(v)
	case bool:
		return js.Bool(v)
	case []any:
		a := make([]js.Value, len(v))
		for i, y := range v {
			a[i] = c.argument(w, y, depth+1)
		}
		return rt.NewArray(a...).Value()
	case map[string]any:
		if id, ok := v[WebDriverElement].(string); ok {
			ref, match := strings.CutPrefix(id, c.prefix)
			n, err := c.doc.AgentResolve(ref)
			if !match || err != nil || n.OwnerDocument != c.doc.Document() {
				c.err = ErrStaleElement
				return js.Null
			}
			return w.Wrap(n)
		}
		o := rt.NewObject()
		for k, y := range v {
			o.DefineDataProperty(k, c.argument(w, y, depth+1), true, true, true)
		}
		return o.Value()
	}
	return js.Null
}

// WebDriverScript runs a function body in the document realm. Only the
// serialized result crosses the page loop, even for a delayed callback.
func (p *Page) WebDriverScript(ctx context.Context, prefix, body string, args []any, async bool) (string, error) {
	if !p.cfg.WebDriver || len(body) > 1<<20 || len(args) > 8192 {
		return "", errors.New("invalid script request")
	}
	ch := make(chan agentEvalResult, 1)
	run := new(agentEvalRun)
	stop := context.AfterFunc(ctx, run.interrupt)
	defer stop()
	ok := p.Do(ctx, func(d *Doc) {
		finished := false
		fail := func(err error) {
			if !finished {
				finished = true
				ch <- agentEvalResult{err: err}
			}
		}
		defer func() {
			if recover() != nil {
				fail(errors.New("script evaluation failed"))
			}
		}()
		if d.ds == nil || agentInternal(d.ds) || !d.ds.scripting {
			fail(errors.New("no scriptable document"))
			return
		}
		w, ok := d.ds.win.(*webWindow)
		if !ok || w.Closed() {
			fail(ErrClosed)
			return
		}
		rt := w.Runtime()
		run.begin(rt)
		defer run.end()
		if ctx.Err() != nil {
			return
		}
		clone := &driverClone{doc: d, prefix: prefix}
		callback := func(reject bool) js.Value {
			return rt.NewFunction("", 1, func(_ *js.Runtime, _ js.Value, a []js.Value) (js.Value, error) {
				if finished || ctx.Err() != nil {
					return js.Undefined, nil
				}
				finished = true
				result := agentEvalResult{}
				defer func() {
					if recover() != nil {
						result.err = errors.New("cannot clone result")
					}
					ch <- result
				}()
				if reject {
					result.err = agentRejection(rt, agentArg(a))
					return js.Undefined, nil
				}
				s := agentSer{rt: rt, w: w, max: 4 << 20, driver: clone}
				s.value(agentArg(a), 0)
				result.s, result.err = s.b.String(), clone.err
				if s.full {
					result.err = errors.New("cyclic or oversized result")
				}
				return js.Undefined, nil
			}).Value()
		}
		fn, err := w.EvalPrivileged("(function(){\n" + body + "\n})")
		if err != nil {
			fail(agentJSError(rt, err))
			return
		}
		// Promise resolution also assimilates thenables and ignores repeated calls.
		invoke := "return f.apply(window,a)"
		if async {
			invoke = "return new Promise((resolve,reject)=>{a.push(resolve);let r=f.apply(window,a);if(r&&typeof r.then==='function')r.then(resolve,reject)})"
		}
		wrapper, err := w.EvalPrivileged("(function(f,a,ok,bad){Promise.resolve().then(()=>{" + invoke + "}).then(ok,bad)})")
		if err != nil {
			fail(err)
			return
		}
		values := clone.argument(w, args, 0)
		if clone.err != nil {
			fail(clone.err)
			return
		}
		if _, err = w.CallPrivileged(wrapper, js.Undefined, fn, values, callback(false), callback(true)); err != nil {
			fail(agentJSError(rt, err))
		}
	})
	if !ok && ctx.Err() == nil {
		return "", ErrClosed
	}
	select {
	case r := <-ch:
		return r.s, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	case <-p.done:
		return "", ErrClosed
	}
}
