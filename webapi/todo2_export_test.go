package webapi

import "browser/dom"

// SurfaceGenForTest returns the bitmap mutation generation of a <canvas>
// element's surface (tests only).
func SurfaceGenForTest(w *Window, n *dom.Node) (uint64, bool) {
	s := w.surfaceOf(n, false)
	if s == nil {
		return 0, false
	}
	return s.gen, true
}

// ClonedFileListBytesForTest computes cloneBytes for a clonedFileList
// holding count references to a backing slice of sizePerFile bytes.
func ClonedFileListBytesForTest(count, sizePerFile int) int {
	buf := make([]byte, sizePerFile)
	files := make([]blobData, count)
	for i := range files {
		files[i].data = buf
	}
	return (&clonedFileList{files: files}).cloneBytes()
}
