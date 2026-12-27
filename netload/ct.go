package netload

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/asn1"
	"encoding/binary"
	"errors"
	"net"
	"time"
)

func IsCTError(err error) bool { return errors.Is(err, errCT) }

var errCT = errors.New("the site's certificate lacks sufficient valid Certificate Transparency signatures")

// A private path never hides a second path to a public anchor.
func (p *CTPolicy) verify(cs tls.ConnectionState, staple asn1.RawValue, now time.Time) error {
	if !p.Fresh(now) || isLocalhostName(normHost(cs.ServerName)) {
		return nil
	}
	for _, chain := range cs.VerifiedChains {
		if len(chain) < 2 {
			continue
		}
		root := sha256Of(chain[len(chain)-1])
		if !p.roots[root] || p.exempt != nil && p.exempt(root) {
			continue
		}
		// Cross-signs share the same issuing key. Never count the same
		// evidence once for each path.
		if p.complies(chain[0], chain[1], cs.SignedCertificateTimestamps, staple, now) {
			return nil
		}
		return errCT
	}
	return nil
}

// Direct connections only. Re-evaluate the peer on each ECH retry.
// A proxy's address says nothing about the destination of a tunnel.
func ctDirectConfig(c *tls.Config, peer net.Addr) *tls.Config {
	if c.VerifyConnection == nil {
		return c
	}
	addr, ok := peer.(*net.TCPAddr)
	if !ok {
		return c
	}
	ip := addr.AddrPort().Addr().Unmap()
	if !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
		return c
	}
	local := c.Clone()
	local.VerifyConnection = func(cs tls.ConnectionState) error {
		err := c.VerifyConnection(cs)
		if err == errCT {
			return nil
		}
		return err
	}
	return local
}

type ctEvidence struct {
	logs      map[[32]byte]bool
	operators map[string]bool
}

func (e *ctEvidence) add(id [32]byte, op string) {
	if e.logs == nil {
		e.logs = make(map[[32]byte]bool)
		e.operators = make(map[string]bool)
	}
	if e.logs[id] {
		return
	}
	e.logs[id] = true
	e.operators[op] = true
}

func (p *CTPolicy) complies(leaf, issuer *x509.Certificate, tlsSCTs [][]byte, staple asn1.RawValue, now time.Time) bool {
	if len(leaf.Raw) > maxCTCert || len(leaf.Extensions) > 256 {
		return false
	}
	var embedded, current ctEvidence
	var liveEmbedded, liveExternal bool
	check := func(scts [][]byte, entry []byte, ca *x509.Certificate) {
		if len(scts) > maxSCTs || len(entry) == 0 {
			return
		}
		for _, s := range scts {
			if len(s) < 47 || len(s) > 65535 || s[0] != 0 {
				continue
			}
			id := [32]byte(s[1:33])
			log, ok := p.logs[id]
			if !ok || ca != nil && embedded.logs[id] {
				continue
			}
			ms := binary.BigEndian.Uint64(s[33:41])
			if ms > uint64(now.UnixMilli()) {
				continue
			}
			stamp := time.UnixMilli(int64(ms))
			if !stamp.Before(leaf.NotAfter) || !log.end.IsZero() && (leaf.NotAfter.Before(log.start) || !leaf.NotAfter.Before(log.end)) {
				continue
			}
			switch log.state {
			case "usable", "qualified":
				if stamp.Before(log.since) {
					continue
				}
			case "readonly":
				if !stamp.Before(log.since) {
					continue
				}
			case "retired":
				if ca == nil || !stamp.Before(log.since) {
					continue
				}
			default:
				continue
			}
			if !log.verify(s, entry, ca) {
				continue
			}
			if ca != nil {
				embedded.add(id, log.operatorAt(stamp))
			}
			if log.state != "retired" {
				current.add(id, log.operatorAt(stamp))
				if ca == nil {
					liveExternal = true
				} else {
					liveEmbedded = true
				}
			}
		}
	}
	for i, e := range leaf.Extensions {
		if e.Id.Equal(oidEmbeddedSCT) {
			if list := ctList(e.Value); len(list) > 0 {
				check(list, ctPrecert(leaf, i), issuer)
			}
			break
		}
	}
	// Embedded-only evidence needs a current log and two operators.
	// At most two signatures from one operator can contribute to three.
	need := 2
	if leaf.NotAfter.Sub(leaf.NotBefore) > 180*24*time.Hour {
		need = 3
	}
	if liveEmbedded && len(embedded.logs) >= need && len(embedded.operators) >= 2 {
		return true
	}
	// Online delivery requires two current logs from distinct operators,
	// including at least one SCT delivered outside the certificate.
	check(tlsSCTs, leaf.Raw, nil)
	check(ctStaple(staple), leaf.Raw, nil)
	return liveExternal && len(current.operators) >= 2
}
