# canvas — known gaps and cross-package notes

## Bugs found in other packages (worked around here)

- (Done in `gfx`: `SetShadow` clamps blur to `MaxShadowBlur` and `shadowblur.go` blurs in bands/downsampled.) **gfx/canvas.go (`paintWithShadow`)**: canvas still clamps blur to 400.
- (Done in `gfx`: `gfx.ToRGBA` checks `MaxImageDimension`/`MaxImagePixels` before allocating.) **gfx/image.go (`ToRGBA`)**: canvas still rejects sources over `MaxPixels`.
- (Done in `gfx`: `Canvas.Stroke` floors user-space tolerance relative to path bounds + stroke width.) **gfx/canvas.go (`Canvas.Stroke`)**: canvas still strokes via `gfx.StrokeToPath` with a tolerance floor.
- css (not a bug, a missing API): there is no standalone "parse and compute the `font`
  shorthand / `filter` value" function. canvas runs a declaration block through
  `css.Engine.Compute` with a dummy element (cssglue.go). Patching `InitialStyle().FontSize`
  for the parent does not work because the computed style keeps a private "derived from
  the medium keyword" flag that `em`/`%` sizes follow, so the parent style is itself computed
  from explicit declarations. A public `css.ComputeFont(value, parentSize, parentFamilies)`
  (and the same for `filter`) would remove this indirection.

## Gaps

- Text: (Done 2026-12-25: `fontVariantCaps` passes OpenType GSUB features and synthesizes
  small-caps/all-small-caps/petite-caps/unicase when the font lacks GSUB, and `lang` is
  passed to OpenType shaping.) `textRendering` is stored only; `fontStretch` is used for
  font matching only when the font database has stretch variants.
- TextMetrics: `hangingBaseline` is 80% of the ascent and `ideographicBaseline` is the
  descent line (Chromium's approximations); BASE tables are not read. Ink bounds ignore
  synthetic bold/oblique.
- `filter`: `url()` references are accepted and ignored (SVG filters need a document);
  blur deviations are capped at 100px and filters may spread at most 256px from the clip
  bounds. Color functions operate in sRGB.
- `drawImage`/patterns: the source image's natural size is its pixel size (no density-
  corrected sizes or SVG images; webapi rasterizes those first). `imageSmoothingQuality`
  "low"/"medium" are bilinear (with mipmaps for downscales), "high" bicubic.
- `globalCompositeOperation`: (Done 2026-12-25: `"normal"` is now rejected, matching Chrome
  and the HTML Canvas 2D spec.) `"plus-lighter"` and `"plus-darker"` are rejected (matching Chrome).
- `colorSpace: "display-p3"` and `desynchronized`/`willReadFrequently` are stored only;
  all pixels are sRGB.
- The save() stack stores at most 4096 states; deeper saves are counted and the matching
  restores are no-ops (the state is not restored for those levels).
- Paths keep at most 2^20 points; further segments are dropped. Dash patterns whose estimated
  dash count exceeds ~4M stroke solid.
- Interruption: `SetInterrupt(func() bool)` (webapi passes the window's host-interrupt poll)
  makes fill/stroke/clip/isPointInStroke, shadows, drawImage, filters (between primitives)
  and get/putImageData stop within milliseconds of Stop/time limit/close. Residual: one
  filter primitive (~0.2-0.5 s on a large layer) and linear passes over a 1M-point path
  (bounds, flattening setup; tens of ms) are not interruptible.
- Path operations are ignored while the CTM is non-invertible (Chromium behavior); fills of
  device-space paths with gradients/patterns under a singular CTM paint nothing.
- `drawFocusIfNeeded` takes the focus decision from the bindings and draws a fixed 2px ring.
- `scrollPathIntoView`, hit regions and `ImageBitmap` rendering contexts are not provided.
- Tainting is manual: the bindings call `Taint()` after drawing cross-origin images.

## Requests from css (color serialization)

- (Done 2026-12-25: `canvas.SerializeColor` returns `c.String()` for non-legacy `css.Color`
  values before the `#rrggbb` path.) `css.Color` now keeps its color space (lab/oklch/color()/...).
  Chromium returns non-legacy colors from `fillStyle`/`strokeStyle`/`shadowColor` getters in
  their own space even when opaque (`lab(50 40 30)`).
