package netload

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/binary"
)

var (
	oidEmbeddedSCT = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 4, 2}
	oidOCSPSCT     = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 4, 5}
)

const (
	maxSCTs   = 16 // per delivery channel
	maxCTCert = 256 << 10
)

func ctVector(b []byte) (v, rest []byte, ok bool) {
	if len(b) < 2 {
		return
	}
	n := int(binary.BigEndian.Uint16(b))
	if n > len(b)-2 {
		return
	}
	return b[2 : 2+n], b[2+n:], true
}

// Both extensions carry an OCTET STRING around the TLS list.
func ctList(value []byte) [][]byte {
	var b []byte
	if len(value) > 65541 {
		return nil
	}
	if rest, err := asn1.Unmarshal(value, &b); err != nil || len(rest) != 0 {
		return nil
	}
	list, rest, ok := ctVector(b)
	if !ok || len(rest) != 0 {
		return nil
	}
	var out [][]byte
	for len(list) > 0 {
		s, tail, ok := ctVector(list)
		if !ok || len(s) == 0 || len(out) == maxSCTs {
			return nil
		}
		out = append(out, s)
		list = tail
	}
	return out
}

func ctStaple(ext asn1.RawValue) [][]byte {
	var seq asn1.RawValue
	if !ext.IsCompound || ext.Class != 2 || ext.Tag != 1 {
		return nil
	}
	if rest, err := asn1.Unmarshal(ext.Bytes, &seq); err != nil || len(rest) != 0 || seq.Class != 0 || seq.Tag != 16 || !seq.IsCompound {
		return nil
	}
	var out [][]byte
	b := seq.Bytes
	for i := 0; len(b) > 0; i++ {
		var e pkix.Extension
		var err error
		if i == 32 {
			return nil
		}
		if b, err = asn1.Unmarshal(b, &e); err != nil {
			return nil
		}
		if e.Id.Equal(oidOCSPSCT) {
			if out != nil || e.Critical {
				return nil
			}
			out = ctList(e.Value)
			if out == nil {
				return nil
			}
		}
	}
	return out
}

// Preserve the exact signed bytes of all other fields. X.509 parsing
// already validated the TBS and the order of its Extensions.
func ctPrecert(leaf *x509.Certificate, index int) []byte {
	var tbs, field, seq asn1.RawValue
	if rest, err := asn1.Unmarshal(leaf.RawTBSCertificate, &tbs); err != nil || len(rest) != 0 {
		return nil
	}
	fields := tbs.Bytes
	for i := 0; i < 12; i++ {
		before := len(tbs.Bytes) - len(fields)
		tail, err := asn1.Unmarshal(fields, &field)
		if err != nil {
			return nil
		}
		fields = tail
		if field.Class != 2 || field.Tag != 3 {
			continue
		}
		if len(tail) != 0 {
			return nil
		}
		if rest, err := asn1.Unmarshal(field.Bytes, &seq); err != nil || len(rest) != 0 {
			return nil
		}
		extensions := seq.Bytes
		for j := 0; j <= index; j++ {
			var raw asn1.RawValue
			rest, err := asn1.Unmarshal(extensions, &raw)
			if err != nil {
				return nil
			}
			if j == index {
				kept := append([]byte(nil), seq.Bytes[:len(seq.Bytes)-len(extensions)]...)
				kept = append(kept, rest...)
				body := append([]byte(nil), tbs.Bytes[:before]...)
				if len(kept) > 0 {
					body = append(body, ctDER(2, 3, ctDER(0, 16, kept))...)
				}
				return ctDER(0, 16, body)
			}
			extensions = rest
		}
	}
	return nil
}

func ctDER(class, tag int, body []byte) []byte {
	b, _ := asn1.Marshal(asn1.RawValue{Class: class, Tag: tag, IsCompound: true, Bytes: body})
	return b
}

// RFC 6962 section 3.2. The caller checked the version and log ID.
func (l ctLog) verify(s, entry []byte, issuer *x509.Certificate) bool {
	ext, ds, ok := ctVector(s[41:])
	if !ok || len(ds) < 4 || ds[0] != 4 {
		return false
	}
	sig, tail, ok := ctVector(ds[2:])
	if !ok || len(tail) != 0 || len(sig) > 512 {
		return false
	}
	h := sha256.New()
	h.Write([]byte{0, 0}) // v1, certificate_timestamp
	h.Write(s[33:41])
	if issuer == nil {
		h.Write([]byte{0, 0})
	} else {
		h.Write([]byte{0, 1})
		id := sha256.Sum256(issuer.RawSubjectPublicKeyInfo)
		h.Write(id[:])
	}
	n := len(entry)
	h.Write([]byte{byte(n >> 16), byte(n >> 8), byte(n)})
	h.Write(entry)
	h.Write(s[41 : 43+len(ext)])
	digest := h.Sum(nil)
	switch key := l.key.(type) {
	case *ecdsa.PublicKey:
		return ds[1] == 3 && ecdsa.VerifyASN1(key, digest, sig)
	case *rsa.PublicKey:
		return ds[1] == 1 && rsa.VerifyPKCS1v15(key, crypto.SHA256, digest, sig) == nil
	}
	return false
}
