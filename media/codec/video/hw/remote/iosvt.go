package remote

import (
	"encoding/binary"

	"browser/media"
	"browser/media/codec/video"
	"browser/media/codec/video/h264"
	"browser/media/codec/video/hevc"
	"browser/media/codec/video/hw"
)

// appleSample keeps bitstream parsing in Go. The shell passes the parameter
// sets to CoreMedia and the remaining length-prefixed sample straight to VT.
func (d *remoteDecoder) appleSample(au *hw.AccessUnit) ([]byte, error) {
	ps := au.ParamSets
	if len(ps) == 0 && au.Key {
		ps = d.params
	}
	if len(ps) > 257 {
		return nil, video.ErrTooLarge
	}
	b := binary.LittleEndian.AppendUint32(d.buf[:0], uint32(len(ps)))
	for _, p := range ps {
		if len(p) == 0 || len(p) > 65535 || len(b)+4+len(p) > 1<<20 {
			return nil, video.ErrTooLarge
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(len(p)))
		b = append(b, p...)
	}
	if len(b)+len(au.Data) > d.c.o.ChannelSize {
		return nil, video.ErrTooLarge
	}
	if d.open.Codec == media.CodecH264 {
		if au.H264 == nil {
			return nil, video.ErrCorrupt
		}
		if len(au.ParamSets) > 0 {
			d.setParams(ps)
		}
		b = append(b, au.Data...)
	} else {
		start := len(b)
		for _, n := range au.HEVC {
			if len(n) >= 3 && hevc.IsVCL(hevc.NALType(n)) {
				if len(n)+4 > d.c.o.ChannelSize-len(b) {
					return nil, video.ErrTooLarge
				}
				b, _ = h264.AppendLengthPrefixed(b, n, 4)
			}
		}
		if len(b) == start {
			return nil, video.ErrCorrupt
		}
	}
	d.buf = b
	return b, nil
}
