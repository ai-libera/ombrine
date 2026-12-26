package webapi_test

import (
	"testing"

	"browser/webapi/webapitest"
)

func TestHasBeforeUnloadHandler(t *testing.T) {
	e := webapitest.New(t, `<!doctype html><body><p>hi</p></body>`, webapitest.Options{})
	t.Cleanup(e.W.Close)
	if e.W.HasBeforeUnloadHandler() {
		t.Fatal("fresh window reports beforeunload handler")
	}

	// addEventListener / removeEventListener
	e.Run(`window._bu = function(e){ e.preventDefault() }; addEventListener('beforeunload', window._bu);`)
	if !e.W.HasBeforeUnloadHandler() {
		t.Fatal("addEventListener('beforeunload') not detected")
	}
	e.Run(`removeEventListener('beforeunload', window._bu);`)
	if e.W.HasBeforeUnloadHandler() {
		t.Fatal("removed beforeunload listener still detected")
	}

	// AbortSignal removal
	e.Run(`window._ac = new AbortController(); addEventListener('beforeunload', function(){}, {signal: window._ac.signal});`)
	if !e.W.HasBeforeUnloadHandler() {
		t.Fatal("signal beforeunload listener not detected")
	}
	e.Run(`window._ac.abort();`)
	if e.W.HasBeforeUnloadHandler() {
		t.Fatal("aborted beforeunload listener still detected")
	}

	// window.onbeforeunload property
	e.Run(`window.onbeforeunload = function(){ return 'stay'; };`)
	if !e.W.HasBeforeUnloadHandler() {
		t.Fatal("window.onbeforeunload not detected")
	}
	e.Run(`window.onbeforeunload = null;`)
	if e.W.HasBeforeUnloadHandler() {
		t.Fatal("cleared window.onbeforeunload still detected")
	}

	// <body onbeforeunload="..."> content attribute
	e.Run(`document.body.setAttribute('onbeforeunload', 'return "stay"');`)
	if !e.W.HasBeforeUnloadHandler() {
		t.Fatal("body onbeforeunload attribute not detected")
	}
	e.Run(`document.body.removeAttribute('onbeforeunload');`)
	if e.W.HasBeforeUnloadHandler() {
		t.Fatal("removed body onbeforeunload attribute still detected")
	}
}
