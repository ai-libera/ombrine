// Package ziplimit reads bounded, single-volume ZIPs without extracting files.
package ziplimit

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"io"
	"io/fs"
	"strings"
)

const (
	MaxEntries = 4096
	MaxEntry   = 32 << 20
	maxArchive = 64 << 20
	maxTotal   = 512 << 20
	maxRatio   = 200
)

// Open checks the actual directory records before archive/zip can allocate
// one File per record. Do not trust the (16-bit) declared count alone.
func Open(b []byte) ([]*zip.File, error) {
	if len(b) < 22 || len(b) > maxArchive {
		return nil, zip.ErrFormat
	}
	le := binary.LittleEndian
	end := bytes.LastIndex(b[max(0, len(b)-65557):], []byte("PK\x05\x06"))
	if end < 0 {
		return nil, zip.ErrFormat
	}
	end += max(0, len(b)-65557)
	e := b[end:]
	if len(e) < 22 || len(e) != 22+int(le.Uint16(e[20:])) || le.Uint32(e[4:]) != 0 ||
		(end >= 20 && le.Uint32(b[end-20:]) == 0x07064b50) {
		return nil, zip.ErrFormat
	}
	count := int(le.Uint16(e[10:]))
	size := int(le.Uint32(e[12:]))
	if count > MaxEntries || size < 0 || size > 4<<20 || size > end || int(le.Uint32(e[16:])) != end-size {
		return nil, zip.ErrFormat
	}
	d := b[end-size : end]
	for range count {
		if len(d) < 46 || le.Uint32(d) != 0x02014b50 || le.Uint16(d[28:]) > 1024 {
			return nil, zip.ErrFormat
		}
		n := 46 + int(le.Uint16(d[28:])) + int(le.Uint16(d[30:])) + int(le.Uint16(d[32:]))
		if n > len(d) {
			return nil, zip.ErrFormat
		}
		d = d[n:]
	}
	if len(d) != 0 {
		return nil, zip.ErrFormat
	}
	r, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(r.File) != count {
		return nil, zip.ErrFormat
	}
	var total uint64
	for _, f := range r.File {
		name := strings.TrimSuffix(f.Name, "/")
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:\x00") || (!f.Mode().IsRegular() && !f.Mode().IsDir()) ||
			f.Flags&1 != 0 || (f.Method != zip.Store && f.Method != zip.Deflate) ||
			f.CompressedSize64 > maxArchive || f.UncompressedSize64 > MaxEntry || f.UncompressedSize64 > maxRatio*f.CompressedSize64 {
			return nil, zip.ErrFormat
		}
		total += f.UncompressedSize64
		if total > maxTotal {
			return nil, zip.ErrFormat
		}
	}
	return r.File, nil
}

// Read checks the expanded length and reads through EOF for CRC checks.
func Read(f *zip.File) ([]byte, error) {
	if f.UncompressedSize64 > MaxEntry {
		return nil, zip.ErrFormat
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, int64(f.UncompressedSize64)+1))
	if err != nil || uint64(len(b)) != f.UncompressedSize64 {
		return nil, zip.ErrFormat
	}
	return b, nil
}
