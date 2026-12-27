package engine

import (
	"browser/internal/origin"
	"browser/profile"
)

// Only the target loop resolves the actual storage area. The inspector
// provides no origin, profile, handle or URL. Keep file and opaque-origin
// storage read-only and use the exact same partition as the document.
func (d *Doc) inspectStorageWritable() bool {
	ds := d.ds
	return ds != nil && ds.parent == nil && ds.p.cur == ds && !ds.unloaded && !ds.unloading && !agentInternal(ds) &&
		ds.url != nil && (ds.url.Scheme == "https" || ds.url.Scheme == "http") && origin.SameOriginURL(ds.org, ds.url)
}

func (d *Doc) inspectReplaceStorage(session bool, key, expected, value string) (bool, error) {
	if !d.inspectStorageWritable() {
		return false, nil
	}
	area, err := d.agentStorageArea(session)
	if err != nil {
		return false, err
	}
	s, ok := area.(*profile.Storage)
	if !ok || s.Origin() != d.ds.org.Serialize() || s.TopSite() != "" {
		return false, nil
	}
	return s.InspectReplace(key, expected, value)
}
