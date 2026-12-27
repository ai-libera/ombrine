package netload

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"strconv"
	"strings"
	"time"
)

// SHA-256 of DER public anchors, independent of the selected list.
// These classify verified chains only and never confer trust.
//
//go:embed ctroots.txt
var ctRootIDs string

var ctPublicRoots = func() map[[32]byte]bool {
	roots := make(map[[32]byte]bool)
	for _, line := range strings.Fields(ctRootIDs) {
		if b, err := hex.DecodeString(line); err == nil && len(b) == 32 {
			roots[[32]byte(b)] = true
		}
	}
	return roots
}()

type ctPreviousOperator struct {
	Name string
	End  time.Time `json:"end_time"`
}

type ctLog struct {
	previous   []ctPreviousOperator
	key        any
	operator   string
	state      string
	since      time.Time
	start, end time.Time // shard interval for certificate expiration
}

func (l ctLog) operatorAt(stamp time.Time) string {
	// The feed may give the transfers in either order.
	name := l.operator
	var end time.Time
	for _, old := range l.previous {
		if stamp.Before(old.End) && (end.IsZero() || old.End.Before(end)) {
			name, end = old.Name, old.End
		}
	}
	return name
}

type CTPolicy struct {
	published time.Time
	checked   time.Time
	revision  ctRevision
	roots     map[[32]byte]bool
	logs      map[[32]byte]ctLog
	exempt    func([32]byte) bool
}

// ParseCT checks the original bytes before interpreting the list.
// exempt lets the certificate manager identify managed anchors.
func ParseCT(data, sig []byte, key string, exempt func([32]byte) bool) (*CTPolicy, error) {
	return ParseCTAt(data, sig, key, exempt, time.Now())
}

// ParseCTAt restores the original check time when revalidating saved bytes.
func ParseCTAt(data, sig []byte, key string, exempt func([32]byte) bool, checked time.Time) (*CTPolicy, error) {
	if len(data) > 4<<20 || len(sig) > 512 || len(key) > 8192 {
		return nil, errCTList
	}
	if key != "" || len(sig) != 0 {
		block, rest := pem.Decode([]byte(key))
		if !strings.HasPrefix(strings.TrimSpace(key), "-----BEGIN PUBLIC KEY-----") || strings.Count(key, "-----BEGIN") != 1 || block == nil || block.Type != "PUBLIC KEY" || strings.TrimSpace(string(rest)) != "" || len(sig) == 0 {
			return nil, errCTList
		}
		pub, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, errCTList
		}
		sum := sha256.Sum256(data)
		switch k := pub.(type) {
		case *rsa.PublicKey:
			if k.N.BitLen() < 2048 || k.N.BitLen() > 4096 || rsa.VerifyPKCS1v15(k, crypto.SHA256, sum[:], sig) != nil {
				return nil, errCTList
			}
		case *ecdsa.PublicKey:
			if k.Curve != elliptic.P256() || !ecdsa.VerifyASN1(k, sum[:], sig) {
				return nil, errCTList
			}
		default:
			return nil, errCTList
		}
	}
	p, err := parseCTListAt(data, checked)
	if err == nil {
		p.exempt = exempt
	}
	return p, err
}

func (p *CTPolicy) Published() time.Time { return p.published }
func (p *CTPolicy) Fresh(now time.Time) bool {
	age := now.Sub(p.FreshnessDate())
	return age >= 0 && age < 70*24*time.Hour
}

type ctListEntry struct {
	Operator string
	Previous []ctPreviousOperator `json:"previous_operators"`
	ID       []byte               `json:"log_id"`
	Key      []byte
	State    map[string]struct{ Timestamp time.Time }
	Interval *struct {
		Start time.Time `json:"start_inclusive"`
		End   time.Time `json:"end_exclusive"`
	} `json:"temporal_interval"`
}

var errCTList = errors.New("missing or invalid certificate transparency list")

type ctLogGroups struct {
	Logs   []ctListEntry
	Tiled  []ctListEntry `json:"tiled_logs"`
	Static []ctListEntry `json:"static_logs"`
}

type ctOperator struct {
	Name string
	ctLogGroups
}

func (p *CTPolicy) FreshnessDate() time.Time {
	if !p.published.IsZero() {
		return p.published
	}
	return p.checked
}

type ctRevision struct {
	version, asset, assetV2 uint64
}

// CanReplace prevents rollback and switching age sources on refresh.
func (p *CTPolicy) CanReplace(old *CTPolicy, identical bool) bool {
	if p.published.IsZero() != old.published.IsZero() {
		return false
	}
	if !p.published.IsZero() {
		return !p.published.Before(old.published)
	}
	a, b := p.revision, old.revision
	if identical {
		return a == b
	}
	return a != b && a.version >= b.version && a.asset >= b.asset && a.assetV2 >= b.assetV2
}

// Normalize grouped and per-log operators before checking quorum. The
// submission and monitoring endpoints are irrelevant to SCT verification.
func decodeCTList(data []byte, p *CTPolicy) ([]ctOperator, error) {
	var list struct {
		LogListTimestamp json.RawMessage `json:"log_list_timestamp"`
		Timestamp        json.RawMessage
		Version          string
		AssetVersion     *uint64
		AssetVersionV2   uint64
		Operators        []ctOperator
		ctLogGroups
	}
	// Cap container and field counts before allocating decoded slices.
	if len(data) > 4<<20 {
		return nil, errCTList
	}
	count := 0
	for _, b := range data {
		if b == '{' || b == '[' || b == ',' {
			count++
			if count > 100000 {
				return nil, errCTList
			}
		}
	}
	if json.Unmarshal(data, &list) != nil || (list.LogListTimestamp != nil && list.Timestamp != nil) {
		return nil, errCTList
	}
	stamp := list.LogListTimestamp
	if stamp == nil {
		stamp = list.Timestamp
	}
	if stamp != nil {
		if json.Unmarshal(stamp, &p.published) != nil || p.published.IsZero() {
			return nil, errCTList
		}
	} else {
		if p.checked.IsZero() || list.Operators == nil || list.AssetVersion == nil || len(list.Version) > 20 {
			return nil, errCTList
		}
		version, err := strconv.ParseUint(list.Version, 10, 64)
		if err != nil {
			return nil, errCTList
		}
		p.revision = ctRevision{version, *list.AssetVersion, list.AssetVersionV2}
	}
	ops := list.Operators
	for _, group := range [][]ctListEntry{list.Logs, list.Tiled, list.Static} {
		if len(group) != 0 && list.Operators != nil {
			return nil, errCTList
		}
		for _, entry := range group {
			if len(ops) >= 2048 {
				return nil, errCTList
			}
			ops = append(ops, ctOperator{Name: entry.Operator, ctLogGroups: ctLogGroups{Logs: []ctListEntry{entry}}})
		}
	}
	if len(ops) > 2048 {
		return nil, errCTList
	}
	return ops, nil
}

// Static tiles and RFC 6962 logs use the same v1 SCT signature format.
func parseCTList(data []byte) (*CTPolicy, error) {
	return parseCTListAt(data, time.Now())
}

func parseCTListAt(data []byte, checked time.Time) (*CTPolicy, error) {
	p := &CTPolicy{checked: checked, roots: ctPublicRoots, logs: make(map[[32]byte]ctLog)}
	operators, err := decodeCTList(data, p)
	if err != nil {
		return nil, err
	}
	cutoff := p.FreshnessDate()
	seen := map[[32]byte]bool{}
	live := map[string]bool{}
	for _, op := range operators {
		if len(op.Name) > 512 || op.Name == "" {
			return nil, errCTList
		}
		if len(op.Logs)+len(op.Tiled)+len(op.Static) > 2048-len(seen) {
			return nil, errCTList
		}
		for _, entry := range append(append(op.Logs, op.Tiled...), op.Static...) {
			if entry.Operator != "" && entry.Operator != op.Name {
				return nil, errCTList
			}
			id := sha256.Sum256(entry.Key)
			if len(entry.ID) != 32 || id != [32]byte(entry.ID) || len(entry.State) != 1 || len(entry.Key) > 1024 || len(seen) >= 2048 {
				return nil, errCTList
			}
			if seen[id] {
				return nil, errCTList
			}
			seen[id] = true
			if len(entry.Previous) > 16 {
				return nil, errCTList
			}
			for i, old := range entry.Previous {
				if len(old.Name) > 512 || old.Name == "" || old.End.IsZero() || old.End.After(cutoff) {
					return nil, errCTList
				}
				for _, other := range entry.Previous[:i] {
					if old.End.Equal(other.End) {
						return nil, errCTList
					}
				}
			}
			log := ctLog{operator: op.Name, previous: entry.Previous}
			for state, info := range entry.State {
				log.state, log.since = state, info.Timestamp
			}
			if log.since.IsZero() || log.since.After(cutoff) {
				return nil, errCTList
			}
			switch log.state {
			case "usable", "qualified", "readonly":
				live[op.Name] = true
			case "retired":
			case "pending", "rejected":
				continue
			default:
				return nil, errCTList
			}
			if interval := entry.Interval; interval != nil {
				log.start, log.end = interval.Start, interval.End
				if log.start.IsZero() || !log.start.Before(log.end) {
					return nil, errCTList
				}
			}
			key, err := x509.ParsePKIXPublicKey(entry.Key)
			if err != nil {
				return nil, errCTList
			}
			switch k := key.(type) {
			case *ecdsa.PublicKey:
				if k.Curve != elliptic.P256() {
					return nil, errCTList
				}
			case *rsa.PublicKey:
				if k.N.BitLen() < 2048 || k.N.BitLen() > 4096 {
					return nil, errCTList
				}
			default:
				return nil, errCTList
			}
			log.key = key
			p.logs[id] = log
		}
	}
	if len(live) < 2 {
		return nil, errCTList
	}
	return p, nil
}
