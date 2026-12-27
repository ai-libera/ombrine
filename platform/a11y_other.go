//go:build windows || darwin

package platform

import (
	"errors"

	"browser/a11y"
)

func startAccessibility(win Window, hub *a11y.Hub, opts AccessibilityOptions) (func(), error) {
	if a, ok := win.(Accessible); ok {
		return a.SetAccessibility(hub, opts)
	}
	return func() {}, errors.New("platform: accessibility not supported by this window")
}
