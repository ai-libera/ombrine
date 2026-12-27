//go:build darwin && !ios

package netload

import "browser/platform/darwin"

func init() { nativeCatalog = func(c *rootCatalog) { darwin.VisitAnchors(c.add) } }
