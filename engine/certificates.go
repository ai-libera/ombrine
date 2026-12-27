package engine

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"fmt"
	htmltemplate "html/template"
	"net/url"
	"runtime"
	"slices"
	"strings"

	"browser/internal/i18n"
	"browser/netload"
	"browser/profile"
)

func init() {
	channelPages["certificates"] = (*Page).certificatesPage
	viewKeys["certificates"] = map[string]bool{"q": true, "root": true, "site": true}
	RegisterSettingsSection(SettingsSection{ID: "certificates", Group: SettingsGroupPrivacy, Order: 245, Title: "Certificates", TitleMsg: i18n.M("cert.title", "Certificates"), Render: func(*SettingsContext) htmltemplate.HTML {
		return htmltemplate.HTML(`<p><a href="about:certificates">` + htmltemplate.HTMLEscapeString(i18n.T("cert.manage", "Manage root certificates")) + `</a></p>`)
	}})
}

type rootRow struct {
	Name, Org, ID string
	On            bool
}
type certField struct{ Label, Value string }
type certPage struct {
	Q                                       string
	Rows                                    []rootRow
	Details                                 [][]certField
	Total, On                               int
	Confirm, Failed, Site, Observed, Detail bool
}

var certTemplate = htmltemplate.Must(htmltemplate.New("cert").Funcs(i18n.Funcs()).Parse(`<!DOCTYPE html>
<html lang="{{Lang}}"><head><meta charset="utf-8">` + internalViewportMeta + `<title>{{T "cert.title" "Certificates"}}</title><style>` + internalCSS + `
main{margin:auto;overflow-wrap:anywhere}dd,.note,.roots{overflow-wrap:anywhere}h1{font-size:22px}
form{margin:0}button,#query{padding:7px;max-width:100%;box-sizing:border-box}
.roots{border-bottom:1px solid #bbb;padding:10px 0}
.roots label{display:inline}.roots input{vertical-align:middle}.note{font-size:14px;margin-top:5px}.roots a{margin-left:10px}
dd{margin:3px 0 12px;white-space:pre-wrap;unicode-bidi:plaintext}
@media(max-width:600px){.roots label,.roots a{display:block;min-height:44px;margin:0;line-height:24px;padding-top:8px}#query{min-height:44px;font-size:16px}}
dl{border-top:1px solid #bbb;padding-top:10px}
</style></head><body><main>
{{if .Detail}}
<a href="about:certificates?q={{.Q}}">{{T "cert.title" "Certificates"}}</a>
<h1>{{if .Site}}{{T "cert.chain" "Certificate chain"}}{{else}}{{T "cert.details" "Certificate details"}}{{end}}</h1>
{{range .Details}}<dl>{{range .}}<dt>{{.Label}}</dt><dd>{{.Value}}</dd>{{end}}</dl>{{else}}<p>{{T "cert.missing" "No certificate available. Reload the site and try again."}}</p>{{end}}
{{else}}
<a href="about:settings#certificates">{{T "common.settings" "Settings"}}</a>
<h1>{{T "cert.title" "Certificates"}}</h1>
{{if .Observed}}<p>{{T "cert.observed" "Only roots seen in verified connections are listed on this device."}}</p>{{end}}
<form action="about:certificates" method="get"><label for="query">{{T "cert.query" "Name, organization or fingerprint"}}</label><input id="query" name="q" type="text" maxlength="256" value="{{.Q}}"> <button type="submit">{{T "common.search" "Search"}}</button></form>
<p role="status">{{T "cert.count" "{on} of {total} enabled · {shown} shown" "on" .On "total" .Total "shown" (len .Rows)}}</p>
<form action="about:certificates" method="post"><button name="do" value="on">{{T "cert.on" "Turn all on"}}</button> <button name="do" value="ask">{{T "cert.off" "Turn all off"}}</button></form>
{{range .Rows}}<form class="roots" id="r{{.ID}}" action="about:certificates" method="post" data-apply="change">
<input type="hidden" name="id" value="{{.ID}}"><input type="hidden" name="do" value="set">
<label><input name="enabled" type="checkbox"{{if .On}} checked{{end}}> {{.Name}}</label>
<a href="about:certificates?root={{.ID}}&amp;q={{$.Q}}" aria-label="{{T "cert.details" "Certificate details"}} · {{.Name}}">{{T "cert.details" "Certificate details"}}</a>
<div class="note">{{if .Org}}{{.Org}} · {{end}}{{slice .ID 0 16}}…</div></form>{{end}}
{{if .Confirm}}<div class="modal"><div class="dlg" role="dialog" aria-modal="true" aria-labelledby="dlgt"><h2 id="dlgt">{{T "cert.warning" "Turning off all roots will block every HTTPS site."}}</h2>
<form action="about:certificates" method="post"><button name="do" value="cancel" data-cancel autofocus>{{T "common.cancel" "Cancel"}}</button> <button name="do" value="off" data-guard>{{T "cert.off" "Turn all off"}}</button></form></div></div>{{end}}
{{if .Failed}}<div id="toast" class="toast" role="alert">{{T "cert.failed" "Could not save certificate settings."}}</div>{{end}}
{{end}}</main></body></html>`))

func (p *Page) certificatesPage(q url.Values, ic *ipCtx) string {
	d := certPage{Q: clipUTF8(strings.TrimSpace(q.Get("q")), 256), Site: q.Get("site") == "1", Observed: runtime.GOOS == "ios"}
	prof := p.cfg.Profile
	if d.Site {
		d.Detail = true
		if p.cur != nil {
			for _, c := range p.cur.certificateChain {
				d.Details = append(d.Details, certDetails(c))
			}
		}
	} else {
		roots := netload.SystemRoots()
		if prof != nil {
			roots = append(roots, prof.NetworkState().ObservedRoots()...)
			prof = settingsProfile(prof)
			roots = append(roots, prof.TrustedCertificates()...)
		}
		roots = append(roots, netload.ProcessExtraRoots()...)
		seen := map[string]*x509.Certificate{}
		for _, c := range roots {
			seen[netload.RootID(c)] = c
		}
		var f profile.RootFilter
		if prof != nil {
			if ic.Action {
				var err error
				switch q.Get("do") {
				case "ask":
					d.Confirm = true
				case "off", "on":
					err = prof.SetRootEnabled("", q.Get("do") == "on")
				case "set":
					if id := q.Get("id"); seen[id] != nil {
						err = prof.SetRootEnabled(id, q.Has("enabled"))
					}
				}
				d.Failed = err != nil
			}
			f = prof.RootFilter()
		}
		if id := q.Get("root"); id != "" {
			d.Detail = true
			if c := seen[id]; c != nil {
				d.Details = append(d.Details, certDetails(c))
			}
		} else {
			query := strings.ToLower(d.Q)
			fp := strings.NewReplacer(":", "", " ", "", "-", "").Replace(query)
			for id, c := range seen {
				on := f.Enabled(id)
				d.Total++
				if on {
					d.On++
				}
				name := c.Subject.CommonName
				org := strings.Join(c.Subject.Organization, ", ")
				if name == "" {
					name, org = org, ""
				}
				if name == "" {
					name = id[:16]
				}
				if strings.Contains(strings.ToLower(name+" "+org), query) || fp != "" && (strings.Contains(id, fp) || strings.Contains(fmt.Sprintf("%x", sha1.Sum(c.Raw)), fp)) {
					d.Rows = append(d.Rows, rootRow{clipUTF8(name, 180), clipUTF8(org, 180), id, on})
				}
			}
			slices.SortFunc(d.Rows, func(a, b rootRow) int {
				if a.Name == b.Name {
					return strings.Compare(a.ID, b.ID)
				}
				return strings.Compare(a.Name, b.Name)
			})
		}
	}
	var b bytes.Buffer
	if err := certTemplate.Execute(&b, d); err != nil {
		return ""
	}
	return b.String()
}

func certDetails(c *x509.Certificate) []certField {
	bits := 0
	switch k := c.PublicKey.(type) {
	case *rsa.PublicKey:
		bits = k.N.BitLen()
	case *ecdsa.PublicKey:
		bits = k.Curve.Params().BitSize
	case ed25519.PublicKey:
		bits = len(k) * 8
	}
	key := c.PublicKeyAlgorithm.String()
	if bits > 0 {
		key += fmt.Sprintf(" %d", bits)
	}
	var usage, eku []string
	for i, n := range []string{"digitalSignature", "contentCommitment", "keyEncipherment", "dataEncipherment", "keyAgreement", "keyCertSign", "cRLSign", "encipherOnly", "decipherOnly"} {
		if c.KeyUsage&(1<<i) != 0 {
			usage = append(usage, n)
		}
	}
	purposes := []string{"anyExtendedKeyUsage", "serverAuth", "clientAuth", "codeSigning", "emailProtection", "ipsecEndSystem", "ipsecTunnel", "ipsecUser", "timeStamping", "OCSPSigning", "msSGC", "nsSGC", "msCommercialCodeSigning", "msKernelCodeSigning"}
	for _, v := range c.ExtKeyUsage {
		if int(v) >= 0 && int(v) < len(purposes) {
			eku = append(eku, purposes[v])
		}
	}
	for _, v := range c.UnknownExtKeyUsage {
		eku = append(eku, v.String())
	}
	basic := "—"
	if c.BasicConstraintsValid {
		basic = fmt.Sprintf("CA=%t", c.IsCA)
		if c.MaxPathLen > 0 || c.MaxPathLenZero {
			basic += fmt.Sprintf(", pathLenConstraint=%d", c.MaxPathLen)
		}
	}
	var constraints, sans []string
	add := func(dst *[]string, label string, values any) {
		if v := fmt.Sprint(values); v != "[]" {
			*dst = append(*dst, label+" "+v)
		}
	}
	add(&constraints, "permittedSubtrees DNS", c.PermittedDNSDomains)
	add(&constraints, "permittedSubtrees IP", c.PermittedIPRanges)
	add(&constraints, "permittedSubtrees RFC822", c.PermittedEmailAddresses)
	add(&constraints, "permittedSubtrees URI", c.PermittedURIDomains)
	add(&constraints, "excludedSubtrees DNS", c.ExcludedDNSDomains)
	add(&constraints, "excludedSubtrees IP", c.ExcludedIPRanges)
	add(&constraints, "excludedSubtrees RFC822", c.ExcludedEmailAddresses)
	add(&constraints, "excludedSubtrees URI", c.ExcludedURIDomains)
	add(&sans, "DNS", c.DNSNames)
	add(&sans, "IP", c.IPAddresses)
	add(&sans, "RFC822", c.EmailAddresses)
	add(&sans, "URI", c.URIs)
	fields := []certField{
		{i18n.T("cert.subject", "Subject"), c.Subject.String()},
		{i18n.T("cert.issuer", "Issuer"), c.Issuer.String()},
		{i18n.T("cert.valid", "Validity"), c.NotBefore.UTC().Format("2006-01-02 15:04:05 UTC") + " –\n" + c.NotAfter.UTC().Format("2006-01-02 15:04:05 UTC")},
		{i18n.T("cert.serial", "Serial number"), fmt.Sprintf("%X", c.SerialNumber)},
		{"SHA-256", netload.CertFingerprint(c)}, {"SHA-1", fmt.Sprintf("%02X", sha1.Sum(c.Raw))},
		{i18n.T("cert.key", "Public key"), key}, {i18n.T("cert.signature", "Signature algorithm"), c.SignatureAlgorithm.String()},
		{i18n.T("cert.basic", "Basic constraints"), basic}, {i18n.T("cert.usage", "Key usage"), strings.Join(usage, ", ")},
		{i18n.T("cert.eku", "Extended key usage"), strings.Join(eku, ", ")},
		{i18n.T("cert.names", "Name constraints"), strings.Join(constraints, "\n")},
		{i18n.T("cert.san", "Subject alternative names"), strings.Join(sans, "\n")},
	}
	for i := range fields {
		fields[i].Value = clipUTF8(fields[i].Value, 16384)
		if fields[i].Value == "" {
			fields[i].Value = "—"
		}
	}
	return fields
}
