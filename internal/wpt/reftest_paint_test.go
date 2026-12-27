//go:build linux

package wpt

import (
	"context"
	"net/url"
	"testing"
	"time"

	"browser/gfx/text"
)

func TestReftestNestedSVG(t *testing.T) {
	r := Runner{opts: Options{Width: 100, Height: 100, TimeoutMultiplier: 1}, srv: &Server{}, fonts: text.NewFontDB(), token: "test:"}
	inner := `<svg xmlns="http://www.w3.org/2000/svg" width="50" height="50"><rect width="50" height="50" fill="green"/></svg>`
	page := `<!doctype html><svg width="50" height="50"><rect width="50" height="50" fill="red"/><image width="50" height="50" href="data:image/svg+xml,` + url.PathEscape(inner) + `"/></svg>`
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	img, _, err := r.shoot(ctx, "data:text/html,"+url.PathEscape(page), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if c := img.RGBAAt(20, 20); c.R != 0 || c.G != 128 || c.B != 0 {
		t.Fatalf("image not painted: %v", c)
	}
}
