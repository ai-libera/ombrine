package netload

import "browser/platform/windows"

func init() { nativeCatalog = func(c *rootCatalog) { windows.VisitAnchors(c.add) } }
