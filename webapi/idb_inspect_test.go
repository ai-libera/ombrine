package webapi

import (
	"bytes"
	"strings"
	"testing"

	"browser/profile/idb"
)

func TestInspectIDBPreview(t *testing.T) {
	swatch := &sval{kind: svObject, keys: []string{"number", "ink"}, vals: []*sval{
		{kind: svNumber, f: 6}, {kind: svString, s: "#fa8534"},
	}}
	raw, err := encodeSval(swatch)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := InspectIDBValue(raw); !ok || got != `{"number": 6, "ink": "#fa8534"}` {
		t.Fatalf("swatch preview: %q, %t", got, ok)
	}
	key := idb.ArrayKey([]idb.Key{idb.NumberKey(6), idb.StrKey("sample\n\u202e"), idb.DateKey(100)})
	if got, ok := InspectIDBKey(key); !ok || got != `[6, "sample\n\u202e", Date(100)]` {
		t.Errorf("key preview: %q, %t", got, ok)
	}
	for _, k := range []idb.Key{idb.ArrayKey([]idb.Key{idb.BinaryKey([]byte("secret"))}), idb.StrKey(strings.Repeat("x", 1024)), idb.Key{}} {
		if text, ok := InspectIDBKey(k); ok || text != "" {
			t.Error("displayed an invalid, binary or oversized key")
		}
	}
	for _, bad := range [][]byte{nil, raw[:len(raw)-1], append(bytes.Clone(raw), 0), append([]byte(svMagic), stString, 0xff, 0xff, 0xff, 0xff, 0x2f), make([]byte, idbInspectBytes+1)} {
		if text, ok := InspectIDBValue(bad); ok || text != "" {
			t.Error("displayed a malformed or oversized value")
		}
	}
}

func TestInspectIDBPreviewBounds(t *testing.T) {
	cycle := &sval{kind: svObject, keys: []string{"cycle"}}
	cycle.vals = []*sval{cycle}
	shared := &sval{kind: svNull}
	for i := 0; i < 14; i++ {
		shared = &sval{kind: svArray, length: 2, keys: []string{"0", "1"}, vals: []*sval{shared, shared}}
	}
	buffer := &sval{kind: svBuffer, bytes: []byte("secret"), length: -1}
	for name, v := range map[string]*sval{
		"cycle": cycle, "shared": shared, "buffer": buffer,
		"view":    {kind: svView, s: "Uint8Array", buf: buffer, length: 6},
		"blob":    {kind: svHost, host: &blobData{data: []byte("secret")}},
		"nested":  {kind: svObject, keys: []string{"data"}, vals: []*sval{buffer}},
		"sparse":  {kind: svArray, length: maxIDBArrayLength},
		"escaped": {kind: svString, s: strings.Repeat("\u0000", idbInspectText)},
		"nodes":   {kind: svSet, vals: make([]*sval, idbInspectNodes+1)},
	} {
		raw, err := encodeSval(v)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if text, ok := InspectIDBValue(raw); ok || text != "" {
			t.Errorf("%s should not produce a preview", name)
		}
		if _, err := decodeSval(raw); err != nil {
			t.Errorf("%s changed ordinary decoding: %v", name, err)
		}
	}
}
