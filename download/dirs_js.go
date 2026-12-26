//go:build js && wasm

package download

// systemDownloadsDir: a page-hosted (js/wasm) browser has no Downloads folder.
func systemDownloadsDir() string { return "" }
