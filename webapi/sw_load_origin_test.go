package webapi

import (
	"testing"

	"browser/netload"
	"browser/profile/swstore"
)

// A stored registration runs only with a script of its own origin, as
// register requires: a profile record naming another origin's script is
// skipped when the registry loads it.
func TestSWStoredCrossOriginScriptNotLoaded(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		script string
		want   bool
	}{
		{"https://sw.example/sw.js", true},
		{"https://evil.example/sw.js", false},
	} {
		st := swstore.New(swstore.Options{})
		if err := st.Put(&swstore.Registration{
			Scope: "https://sw.example/",
			Active: &swstore.Version{
				ScriptURL:       tc.script,
				Resources:       []swstore.Resource{{URL: tc.script, Body: []byte("self.onfetch = () => {}")}},
				HasFetchHandler: true,
			},
		}); err != nil {
			t.Fatal(err)
		}
		key := SWKey{TopSite: "https://sw.example", Origin: "https://sw.example"}
		r := NewSWRegistry(SWConfig{Loader: netload.NewLoader(), Store: func(SWKey) *swstore.Store { return st }})
		u, _ := netload.ParseURL("https://sw.example/page")
		got := r.MatchNavigation(key, u) != nil
		r.Close()
		if got != tc.want {
			t.Errorf("script %s: controls the navigation %v, want %v", tc.script, got, tc.want)
		}
	}
}
