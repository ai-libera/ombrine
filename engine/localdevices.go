package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"sync"

	"browser/profile"
)

const localDeviceKey = "localDevicePermissions"

var localDeviceMu sync.Mutex

const maxLocalDeviceSites = 400

type localDevicePrefs struct {
	Blocked []string `json:"blockLocalDevices,omitempty"`
}

func localDeviceSites(raw []byte) []string {
	var d localDevicePrefs
	if json.Unmarshal(raw, &d) != nil || len(d.Blocked) > maxLocalDeviceSites {
		return nil
	}
	return d.Blocked
}

// BlockLocalDevices reports whether the site is restricted to public
// network addresses. Pass the browsing profile's PermissionPrefs.
func BlockLocalDevices(ps *profile.PrefStore, site string) bool {
	if ps == nil {
		return false
	}
	key := profile.NormalizeSite(site)
	return key != "" && slices.Contains(localDeviceSites(ps.Extra(localDeviceKey)), key)
}

// SetBlockLocalDevices adds a restriction or restores browser defaults.
// Never evict another site's restriction to make room.
func SetBlockLocalDevices(ps *profile.PrefStore, site string, block bool) error {
	key := profile.NormalizeSite(site)
	if ps == nil || key == "" {
		return errors.New("engine: invalid local device permission")
	}
	localDeviceMu.Lock()
	defer localDeviceMu.Unlock()
	var d localDevicePrefs
	if raw := ps.Extra(localDeviceKey); len(raw) > 0 {
		if err := json.Unmarshal(raw, &d); err != nil {
			return err
		}
	}
	i := slices.Index(d.Blocked, key)
	if (i >= 0) == block {
		return nil
	}
	if block {
		if len(d.Blocked) >= maxLocalDeviceSites {
			return errors.New("engine: too many local device restrictions")
		}
		d.Blocked = append(d.Blocked, key)
	} else {
		d.Blocked = slices.DeleteFunc(d.Blocked, func(s string) bool { return s == key })
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return ps.SetExtra(localDeviceKey, raw)
}

// Cache only the latest snapshot on this loader. Comparing the bytes
// also picks up imports and resets without a long-lived subscription.
func localDevicePolicy(ps *profile.PrefStore) func(*url.URL, *url.URL) bool {
	var mu sync.Mutex
	var last []byte
	var sites []string
	return func(initiator, top *url.URL) bool {
		raw := ps.Extra(localDeviceKey)
		mu.Lock()
		if !bytes.Equal(raw, last) {
			last = raw
			sites = localDeviceSites(raw)
		}
		blocked := sites
		mu.Unlock()
		if len(blocked) == 0 {
			return false
		}
		matches := func(u *url.URL) bool {
			key := profile.SiteKey(u)
			return key != "" && slices.Contains(blocked, key)
		}
		return matches(initiator) || (top != initiator && matches(top))
	}
}
