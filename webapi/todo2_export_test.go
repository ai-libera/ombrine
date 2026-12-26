package webapi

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
