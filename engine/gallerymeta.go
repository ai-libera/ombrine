package engine

import (
	"encoding/binary"
	"strings"
)

// Only copy camera and date strings. Never follow the GPS directory.
// Cap the walk even for files consisting of many tiny metadata chunks.
func galleryMetadata(b []byte) string {
	be, le := binary.BigEndian, binary.LittleEndian
	if len(b) < 12 {
		return ""
	}
	switch {
	case string(b[:2]) == "\xff\xd8":
		b = b[2:]
		for i := 0; i < 512 && len(b) >= 4 && b[0] == 255; i++ {
			if b[1] == 0xda || b[1] == 0xd9 {
				break
			}
			n := int(be.Uint16(b[2:])) + 2
			if n < 4 || n > len(b) {
				break
			}
			if b[1] == 0xe1 && n >= 10 && string(b[4:10]) == "Exif\x00\x00" {
				return galleryTIFF(b[10:n])
			}
			b = b[n:]
		}
	case string(b[:8]) == "\x89PNG\r\n\x1a\n":
		b = b[8:]
		for i := 0; i < 512 && len(b) >= 12; i++ {
			n := int(be.Uint32(b))
			if n < 0 || n > len(b)-12 {
				break
			}
			if string(b[4:8]) == "eXIf" {
				return galleryTIFF(b[8 : 8+n])
			}
			b = b[n+12:]
		}
	case string(b[8:12]) == "WEBP":
		b = b[12:]
		for i := 0; i < 512 && len(b) >= 8; i++ {
			n := int(le.Uint32(b[4:]))
			if n < 0 || n > len(b)-8 {
				break
			}
			if string(b[:4]) == "EXIF" {
				return galleryTIFF(b[8 : 8+n])
			}
			b = b[min(len(b), 8+n+n%2):]
		}
	}
	return ""
}

func galleryTIFF(b []byte) string {
	if len(b) >= 6 && string(b[:6]) == "Exif\x00\x00" {
		b = b[6:]
	}
	if len(b) < 8 {
		return ""
	}
	var order binary.ByteOrder = binary.LittleEndian
	switch string(b[:4]) {
	case "MM\x00*":
		order = binary.BigEndian
	case "II*\x00":
	default:
		return ""
	}
	var makeName, model, date string
	off := order.Uint32(b[4:])
	for depth := 0; depth < 2 && off > 0 && uint64(off) <= uint64(len(b)-2); depth++ {
		d := b[off:]
		off = 0
		count := min(int(order.Uint16(d)), 512, (len(d)-2)/12)
		for i := range count {
			e := d[2+i*12:][:12]
			tag, typ, n := order.Uint16(e), order.Uint16(e[2:]), order.Uint32(e[4:])
			if tag == 0x8769 && typ == 4 && n == 1 {
				off = order.Uint32(e[8:])
				continue
			}
			if typ != 2 || n == 0 || n > 128 || (tag != 271 && tag != 272 && tag != 306 && tag != 0x9003) {
				continue
			}
			val := e[8:]
			if n > 4 {
				pos := order.Uint32(val)
				if uint64(pos)+uint64(n) > uint64(len(b)) {
					continue
				}
				val = b[pos:]
			}
			s := strings.Trim(string(val[:n]), " \x00")
			if strings.IndexFunc(s, func(r rune) bool { return r < 32 || r > 126 }) >= 0 {
				continue
			}
			switch tag {
			case 271:
				makeName = s
			case 272:
				model = s
			case 306:
				if date == "" {
					date = s
				}
			case 0x9003:
				date = s
			}
		}
	}
	var fields []string
	for _, s := range []string{makeName, model, date} {
		if s != "" {
			fields = append(fields, s)
		}
	}
	return strings.Join(fields, " ")
}
