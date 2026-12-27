package profile

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

const rootFilterKey = "rootFilter"
const maxRootIDs = 800 // leave room for pretty printing in the 64 KiB prefs section

type RootFilter struct {
	All bool     `json:"all"`
	IDs []string `json:"ids,omitempty"`
}

func validRootID(id string) bool {
	if len(id) != 64 || strings.ToLower(id) != id {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func parseRootFilter(raw []byte) RootFilter {
	if len(raw) == 0 {
		return RootFilter{}
	}
	var f RootFilter
	if len(raw) > maxExtraBytes || json.Unmarshal(raw, &f) != nil || len(f.IDs) > maxRootIDs {
		return RootFilter{All: true}
	}
	for _, id := range f.IDs {
		if !validRootID(id) {
			return RootFilter{All: true}
		}
	}
	slices.Sort(f.IDs)
	f.IDs = slices.Compact(f.IDs)
	return f
}

func (p *Profile) RootFilter() RootFilter   { return parseRootFilter(p.prefs.Extra(rootFilterKey)) }
func (f RootFilter) Enabled(id string) bool { return slices.Contains(f.IDs, id) == f.All }

// SetRootEnabled changes one digest, or the default and all choices for "".
func (p *Profile) SetRootEnabled(id string, on bool) error {
	p.tcerts.edit.Lock()
	defer p.tcerts.edit.Unlock()
	f := p.RootFilter()
	if id == "" {
		f = RootFilter{All: !on}
	} else if !validRootID(id) {
		return errors.New("invalid root fingerprint")
	} else if f.Enabled(id) == on {
		return nil
	} else if i := slices.Index(f.IDs, id); i >= 0 {
		f.IDs = slices.Delete(f.IDs, i, i+1)
	} else if len(f.IDs) < maxRootIDs {
		f.IDs = append(f.IDs, id)
	} else {
		return errors.New("too many root choices")
	}
	if !f.All && len(f.IDs) == 0 {
		return p.prefs.SetExtra(rootFilterKey, nil)
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return p.prefs.SetExtra(rootFilterKey, b)
}

func (p *Profile) applyRootFilter() {
	f := p.RootFilter()
	p.net.SetRootFilter(f.All, f.IDs)
}
