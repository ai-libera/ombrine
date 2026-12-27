package profile

import (
	"fmt"
	"strings"
	"testing"
)

func TestSessionInputShape(t *testing.T) {
	for _, bad := range []string{
		"[" + strings.Repeat("0,", 100000) + "0]",
		strings.Repeat("[", 20) + strings.Repeat("]", 20),
	} {
		if _, ok := decodeSessionStateOK([]byte(fmt.Sprintf(`{"version":%d,"windows":%s}`, formatVersion, bad))); ok {
			t.Error("accepted excessive nesting or array length")
		}
	}
	s := Session{Active: 4999}
	for i := 0; i < 5000; i++ {
		s.Tabs = append(s.Tabs, SessionTab{URL: fmt.Sprintf("https://example.test/%d", i), Title: `"}],[\`})
	}
	b, err := encodeSessionState(SessionState{Windows: []SessionWindow{{Session: s}}})
	if err != nil {
		t.Fatal(err)
	}
	st, ok := decodeSessionStateOK(b)
	if !ok || len(st.Windows) != 1 || len(st.Windows[0].Tabs) != 5000 || st.Windows[0].Active != 4999 {
		t.Fatal("lost tabs")
	}
}
