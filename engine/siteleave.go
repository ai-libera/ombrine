package engine

// SiteDataCleared invalidates frozen documents after the UI clears site
// data, just as clearing it from about:settings does. Otherwise Back could
// restore a signed-in document after its cookies have gone.
func SiteDataCleared() { bfSiteDataCleared() }
