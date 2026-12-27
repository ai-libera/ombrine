//go:build js && wasm

package main

import (
	"sync"
	"syscall/js"
)

var (
	webProfileHooksOnce sync.Once
	webProfileVisFn     js.Func
	webProfileHideFn    js.Func
)

// initWebProfileSession reads the opt-in encrypted profile endpoint and
// token from globalThis.browserGo (served by cmd/wasmdemo /config.json
// when -profile-dir is set). Returns nil when disabled (the default) or
// in -private mode. Any token or stray passphrase field is immediately
// deleted from globalThis.browserGo after reading.
func initWebProfileSession(origTarget string, private bool) *webProfileController {
	bg := js.Global().Get("browserGo")
	if bg.Type() != js.TypeObject {
		return nil
	}
	// Never accept a passphrase via JS globals; scrub immediately if present.
	bg.Delete("passphrase")

	if private {
		bg.Delete("profileToken")
		return nil
	}
	profVal := bg.Get("profile")
	if profVal.Type() != js.TypeString || profVal.String() == "" {
		return nil
	}
	rawEndpoint := profVal.String()

	token := ""
	if tv := bg.Get("profileToken"); tv.Type() == js.TypeString && tv.String() != "" {
		token = tv.String()
		bg.Delete("profileToken")
	} else if tv := bg.Get("token"); tv.Type() == js.TypeString {
		token = tv.String()
	}
	if token == "" {
		warn("webprofile: browserGo.profile is set without a token; using temporary in-memory profile")
		return nil
	}

	loc := js.Global().Get("location")
	if !loc.Truthy() {
		return nil
	}
	origin := loc.Get("origin").String()
	baseURL, secureHTTP, err := validateProfileEndpoint(rawEndpoint, origin)
	if err != nil {
		warn("webprofile: refusing profile endpoint:", err)
		return nil
	}

	ctrl := newWebProfileController(baseURL, token, secureHTTP, origTarget, nil)
	installWebProfileLifecycleHooks(ctrl)
	return ctrl
}

// installWebProfileLifecycleHooks flushes pending profile changes when
// Safari suspends or hides the tab (iOS/iPadOS routinely evicts
// background tabs without calling beforeunload).
func installWebProfileLifecycleHooks(ctrl *webProfileController) {
	webProfileHooksOnce.Do(func() {
		doc := js.Global().Get("document")
		win := js.Global().Get("window")
		if doc.Truthy() {
			webProfileVisFn = js.FuncOf(func(js.Value, []js.Value) any {
				if doc.Get("visibilityState").String() == "hidden" {
					go ctrl.FlushActive()
				}
				return nil
			})
			doc.Call("addEventListener", "visibilitychange", webProfileVisFn)
		}
		if win.Truthy() {
			webProfileHideFn = js.FuncOf(func(js.Value, []js.Value) any {
				go ctrl.FlushActive()
				return nil
			})
			win.Call("addEventListener", "pagehide", webProfileHideFn)
		}
	})
}
