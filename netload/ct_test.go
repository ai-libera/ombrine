package netload

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/binary"
	"encoding/json"
	"math/big"
	"net"
	"testing"
	"time"
)

type ctFixture struct {
	snapshot []byte
	ca       *ocspTestCA
	leaf     *x509.Certificate
	key      *ecdsa.PrivateKey
	ids      [][32]byte
	signers  []crypto.Signer
	policy   *CTPolicy
	now      time.Time
}

func newCTFixture(t testing.TB) *ctFixture {
	t.Helper()
	f := &ctFixture{ca: newOCSPTestCA(t, "root"), now: time.Now().UTC().Truncate(time.Second)}
	f.leaf, f.key = f.ca.issue(t, 17, false, nil, "www.example.org")
	var operators []any
	for i, name := range []string{"a", "b", "a"} {
		var signer crypto.Signer
		if i == 2 {
			k, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatal(err)
			}
			signer = k
		} else {
			k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			signer = k
		}
		der, _ := x509.MarshalPKIXPublicKey(signer.Public())
		id := sha256.Sum256(der)
		f.ids = append(f.ids, id)
		f.signers = append(f.signers, signer)
		field := "logs"
		if i == 1 {
			field = "tiled_logs"
		}
		operators = append(operators, map[string]any{"name": name, field: []any{map[string]any{
			"log_id": id[:], "key": der, "state": map[string]any{"usable": map[string]any{"timestamp": f.now.Add(-24 * time.Hour)}},
			"temporal_interval": map[string]any{"start_inclusive": f.now, "end_exclusive": f.now.Add(365 * 24 * time.Hour)},
		}}})
	}
	root := sha256Of(f.ca.cert)
	data, err := json.Marshal(map[string]any{"log_list_timestamp": f.now, "operators": operators})
	if err != nil {
		t.Fatal(err)
	}
	f.snapshot = data
	f.policy, err = parseCTList(data)
	if err != nil {
		t.Fatal(err)
	}
	f.policy.roots = map[[32]byte]bool{root: true}
	corrupt := bytes.Replace(data, []byte(`"log_id":"`), []byte(`"log_id":"AAAA`), 1)
	if _, err := parseCTList(corrupt); err == nil {
		t.Fatal("accepted log ID mismatch")
	}
	return f
}

func ctWrap(b []byte) []byte { return append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...) }

func ctExtension(id asn1.ObjectIdentifier, scts ...[]byte) pkix.Extension {
	var buf []byte
	for _, s := range scts {
		buf = append(buf, ctWrap(s)...)
	}
	return pkix.Extension{Id: id, Value: mustMarshal(ctWrap(buf), "")}
}

// Sign the original TBS before adding the extension to the template.
func (f *ctFixture) sign(t testing.TB, i int, pre bool, cert *x509.Certificate, when time.Time) []byte {
	t.Helper()
	stamp := binary.BigEndian.AppendUint64(nil, uint64(when.UnixMilli()))
	msg := append([]byte{0, 0}, stamp...)
	entry := cert.Raw
	if pre {
		entry = cert.RawTBSCertificate
		issuer := sha256.Sum256(f.ca.cert.RawSubjectPublicKeyInfo)
		msg = append(msg, 0, 1)
		msg = append(msg, issuer[:]...)
	} else {
		msg = append(msg, 0, 0)
	}
	msg = append(msg, binary.BigEndian.AppendUint32(nil, uint32(len(entry)))[1:]...)
	msg = append(msg, entry...)
	ext := ctWrap([]byte{1, 2, 3})
	sum := sha256.Sum256(append(msg, ext...))
	sig, err := f.signers[i].Sign(rand.Reader, sum[:], crypto.SHA256)
	if err != nil {
		t.Fatal(err)
	}
	alg := byte(3)
	if _, ok := f.signers[i].(*rsa.PrivateKey); ok {
		alg = 1
	}
	s := append([]byte{0}, f.ids[i][:]...)
	s = append(s, stamp...)
	s = append(s, ext...)
	s = append(s, 4, alg)
	return append(s, ctWrap(sig)...)
}

func (f *ctFixture) embedded(t testing.TB, lifetime time.Duration, logs ...int) *x509.Certificate {
	tpl := &x509.Certificate{SerialNumber: big.NewInt(29), DNSNames: f.leaf.DNSNames, NotBefore: f.now, NotAfter: f.now.Add(lifetime), KeyUsage: x509.KeyUsageDigitalSignature}
	issue := func() *x509.Certificate {
		der, err := x509.CreateCertificate(rand.Reader, tpl, f.ca.cert, &f.key.PublicKey, f.ca.key)
		if err != nil {
			t.Fatal(err)
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	after := pkix.Extension{Id: asn1.ObjectIdentifier{1, 2, 3, 4}, Value: []byte{5, 0}}
	tpl.ExtraExtensions = []pkix.Extension{after}
	pre := issue()
	var list [][]byte
	for _, i := range logs {
		list = append(list, f.sign(t, i, true, pre, f.now.Add(-time.Minute)))
	}
	tpl.ExtraExtensions = []pkix.Extension{ctExtension(oidEmbeddedSCT, list...), after}
	return issue()
}

func TestCTEmbedded(t *testing.T) {
	f := newCTFixture(t)
	const short = 180 * 24 * time.Hour
	for _, tc := range []struct {
		life time.Duration
		ids  []int
		want bool
	}{
		{short, []int{0, 1}, true}, {short + time.Second, []int{0, 1}, false},
		{short + time.Second, []int{0, 1, 2}, true}, {short, []int{0, 2}, false},
		{short, []int{0, 0}, false}, {short, []int{1}, false},
	} {
		c := f.embedded(t, tc.life, tc.ids...)
		if got := f.policy.complies(c, f.ca.cert, nil, asn1.RawValue{}, f.now); got != tc.want {
			t.Errorf("%v %v: got %v", tc.life, tc.ids, got)
		}
	}
	long := f.embedded(t, short+time.Second, 0)
	if !f.policy.complies(long, f.ca.cert, [][]byte{f.sign(t, 1, false, long, f.now)}, asn1.RawValue{}, f.now) {
		t.Error("mixed delivery")
	}
	c := f.embedded(t, short, 0, 1)
	valid := func() bool { return f.policy.complies(c, f.ca.cert, nil, asn1.RawValue{}, f.now) }
	if f.policy.complies(c, f.leaf, nil, asn1.RawValue{}, f.now) {
		t.Error("wrong issuer")
	}
	log := f.policy.logs[f.ids[0]]
	log.state = "retired"
	log.since = f.now
	f.policy.logs[f.ids[0]] = log
	if !valid() {
		t.Error("pre-retirement embedded SCT ignored")
	}
	log.since = f.now.Add(-time.Minute)
	f.policy.logs[f.ids[0]] = log
	if valid() {
		t.Error("SCT at retirement counted")
	}
}

func TestCTOnline(t *testing.T) {
	f := newCTFixture(t)
	a := f.sign(t, 0, false, f.leaf, f.now)
	b := f.sign(t, 1, false, f.leaf, f.now)
	valid := func(s ...[]byte) bool { return f.policy.complies(f.leaf, f.ca.cert, s, asn1.RawValue{}, f.now) }
	if !valid(a, b) || valid(a, a) || valid(a) || valid(a, f.sign(t, 1, false, f.leaf, f.now.Add(time.Second))) {
		t.Fatal("online quorum")
	}
	for _, i := range []int{0, 1, 40, 42, 43, 46, 47, len(b) - 1} {
		bad := bytes.Clone(b)
		bad[i] ^= 1
		if valid(a, bad) {
			t.Errorf("accepted mutation at %d", i)
		}
	}
	for i := range b {
		if valid(a, b[:i]) {
			t.Fatalf("truncation at %d", i)
		}
	}
	log := f.policy.logs[f.ids[1]]
	log.previous = []ctPreviousOperator{{Name: "a", End: f.now}}
	f.policy.logs[f.ids[1]] = log
	old := f.sign(t, 1, false, f.leaf, f.now.Add(-time.Minute))
	if valid(a, old) || valid(old, b) || !valid(a, b) {
		t.Error("log operator transfer")
	}
	for _, state := range []string{"pending", "retired", "rejected", "readonly"} {
		log.state = state
		f.policy.logs[f.ids[1]] = log
		if valid(a, b) {
			t.Error(state)
		}
	}
	log.state = "usable"
	log.end = f.leaf.NotAfter
	f.policy.logs[f.ids[1]] = log
	if valid(a, b) {
		t.Error("exclusive shard end")
	}
}

func TestCTStaple(t *testing.T) {
	f := newCTFixture(t)
	cfg := ctConfig(f.policy)
	cs := tls.ConnectionState{VerifiedChains: [][]*x509.Certificate{{f.leaf, f.ca.cert}}, SignedCertificateTimestamps: [][]byte{f.sign(t, 0, false, f.leaf, f.now)}}
	spec := ocspSpec{signer: f.ca.cert, signerKey: f.ca.key, extensions: []pkix.Extension{ctExtension(oidOCSPSCT, f.sign(t, 1, false, f.leaf, f.now))}}
	verify := cfg.VerifyConnection
	for _, bad := range []bool{false, true} {
		spec.badSig = bad
		cs.OCSPResponse = buildOCSP(t, f.leaf, f.ca.cert, spec)
		if err := verify(cs); (err != nil) != bad {
			t.Errorf("bad signature %v: %v", bad, err)
		}
	}
	spec.badSig = false
	spec.serial = big.NewInt(999)
	cs.OCSPResponse = buildOCSP(t, f.leaf, f.ca.cert, spec)
	if err := verify(cs); err != errCT {
		t.Errorf("other serial: %v", err)
	}
}

func TestCTTLS(t *testing.T) {
	f := newCTFixture(t)
	for _, good := range []bool{true, false} {
		cert := tls.Certificate{Certificate: [][]byte{f.leaf.Raw}, PrivateKey: f.key}
		if good {
			cert.SignedCertificateTimestamps = [][]byte{f.sign(t, 0, false, f.leaf, f.now), f.sign(t, 1, false, f.leaf, f.now)}
		}
		client, server := net.Pipe()
		deadline := time.Now().Add(5 * time.Second)
		client.SetDeadline(deadline)
		server.SetDeadline(deadline)
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer server.Close()
			_ = tls.Server(server, &tls.Config{Certificates: []tls.Certificate{cert}, SessionTicketsDisabled: true}).Handshake()
		}()
		cfg := ctConfig(f.policy)
		cfg.ServerName = f.leaf.DNSNames[0]
		cfg.RootCAs = x509.NewCertPool()
		cfg.RootCAs.AddCert(f.ca.cert)
		// A synchronous pipe cannot send an alert while the server is
		// still writing its Finished message.
		verify := cfg.VerifyConnection
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			err := verify(cs)
			if err != nil {
				client.Close()
			}
			return err
		}
		err := tls.Client(client, cfg).Handshake()
		client.Close()
		<-done
		if good && err != nil || !good && err != errCT {
			t.Errorf("with SCTs %v: %v", good, err)
		}
	}
}

func BenchmarkCT(b *testing.B) {
	f := newCTFixture(b)
	c := f.embedded(b, 90*24*time.Hour, 0, 1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !f.policy.complies(c, f.ca.cert, nil, asn1.RawValue{}, f.now) {
			b.Fatal("failed")
		}
	}
}

func TestCTListLimits(t *testing.T) {
	list := make([][]byte, maxSCTs)
	for i := range list {
		list[i] = []byte{1}
	}
	value := ctExtension(oidEmbeddedSCT, list...).Value
	if len(ctList(value)) != maxSCTs {
		t.Fatal("at limit")
	}
	tooMany := ctExtension(oidEmbeddedSCT, append(list, []byte{2})...).Value
	for _, bad := range [][]byte{tooMany, append(value, 0), value[:len(value)-1], make([]byte, 65542)} {
		if ctList(bad) != nil {
			t.Error("malformed list accepted")
		}
	}
}

func FuzzCTList(f *testing.F) {
	f.Add(ctExtension(oidEmbeddedSCT, []byte{1, 2}).Value)
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 65541 {
			return
		}
		for _, s := range ctList(data) {
			if len(s) >= 47 {
				ctLog{}.verify(s, data, nil)
			}
		}
		ctStaple(asn1.RawValue{Class: 2, Tag: 1, IsCompound: true, Bytes: data})
	})
}

func TestCTStandardList(t *testing.T) {
	f := newCTFixture(t)
	data := f.snapshot
	p, err := parseCTList(bytes.ReplaceAll(data, []byte("usable"), []byte("qualified")))
	if err != nil {
		t.Fatal(err)
	}

	leaf := f.embedded(t, 90*24*time.Hour, 0, 1)
	if !p.complies(leaf, f.ca.cert, nil, asn1.RawValue{}, f.now) {
		t.Fatal("qualified signatures ignored")
	}
	for _, bad := range [][]byte{make([]byte, 4<<20+1), bytes.ReplaceAll(data, []byte("usable"), []byte("rejected")), bytes.Repeat([]byte("["), 100001)} {
		if _, err := parseCTList(bad); err == nil {
			t.Fatal("invalid feed accepted")
		}
	}
}

func TestCTStaticList(t *testing.T) {
	f := newCTFixture(t)
	leaf := f.embedded(t, 90*24*time.Hour, 0, 1)
	logEntry := func(i int, state string) map[string]any {
		der, _ := x509.MarshalPKIXPublicKey(f.signers[i].Public())
		return map[string]any{
			"log_id": f.ids[i][:], "key": der,
			"state":             map[string]any{state: map[string]any{"timestamp": f.now.Add(-time.Hour)}},
			"temporal_interval": map[string]any{"start_inclusive": f.now, "end_exclusive": f.now.Add(180 * 24 * time.Hour)},
		}
	}
	a, b := logEntry(0, "usable"), logEntry(1, "qualified")
	b["submission_url"] = "https://submit.example.test/"
	b["monitoring_url"] = "https://tiles.example.test/"
	doc := map[string]any{"timestamp": f.now, "operators": []any{
		map[string]any{"name": "east", "logs": []any{a}},
		map[string]any{"name": "west", "static_logs": []any{b}},
	}}
	check := func(want bool) {
		t.Helper()
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		p, err := ParseCT(data, nil, "", nil)
		if !want {
			if err == nil {
				t.Fatal("accepted invalid list")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		log := p.logs[f.ids[1]]
		if !p.Published().Equal(f.now) || log.operator != "west" || log.state != "qualified" || !log.start.Equal(f.now) || !log.end.Equal(f.now.Add(180*24*time.Hour)) || !p.complies(leaf, f.ca.cert, nil, asn1.RawValue{}, f.now) {
			t.Fatal("lost static log metadata or signature")
		}
	}
	check(true)
	doc["log_list_timestamp"] = f.now.Add(time.Hour)
	check(false)
	delete(doc, "log_list_timestamp")
	delete(doc, "operators")
	a["operator"], b["operator"] = "east", "west"
	doc["logs"], doc["tiled_logs"] = []any{a}, []any{b}
	check(true)
	b["operator"] = "east"
	check(false)
	b["operator"] = "west"
	b["state"] = map[string]any{"pending": map[string]any{"timestamp": f.now}}
	check(false)
}
