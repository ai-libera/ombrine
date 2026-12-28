// Package broker owns the network authority of one tab.
package broker

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"

	"browser/internal/origin"
	"browser/netload"
)

const MaxDocs = 4096

var ErrDenied = errors.New("broker: request denied")

// ErrSuperseded: a newer top-level navigation started before this one's
// response arrived.
var ErrSuperseded = errors.New("broker: navigation superseded")

type DocID uint64
type Doc struct {
	ID      DocID
	URL     *url.URL
	Origin  string
	Top     DocID
	Parent  DocID
	Sandbox bool
}
type Docs struct {
	mu   sync.Mutex
	docs map[DocID]Doc
}

var ids atomic.Uint64

func NewDocs() *Docs { return &Docs{docs: make(map[DocID]Doc)} }
func copyURL(u *url.URL) *url.URL {
	if u == nil {
		return nil
	}
	v := *u
	return &v
}
func (d *Docs) Get(id DocID) (Doc, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, ok := d.docs[id]
	v.URL = copyURL(v.URL)
	return v, ok
}
func (d *Docs) Remove(id DocID) {
	d.mu.Lock()
	defer d.mu.Unlock()
	removed := map[DocID]bool{id: true}
	for i := 0; i < MaxDocs; i++ {
		changed := false
		for k, v := range d.docs {
			if removed[k] || removed[v.Parent] {
				removed[k] = true
				delete(d.docs, k)
				changed = true
			}
		}
		if !changed {
			break
		}
	}
}

// replaceAll makes v the only document: a tab hosts one top-level
// document, so a new one revokes every earlier document and frame.
func (d *Docs) replaceAll(v Doc) (DocID, error) {
	if v.Parent != 0 {
		return 0, ErrDenied
	}
	d.mu.Lock()
	clear(d.docs)
	d.mu.Unlock()
	return d.add(v)
}

func (d *Docs) add(v Doc) (DocID, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.docs) >= MaxDocs {
		return 0, ErrDenied
	}
	if v.Parent != 0 {
		p, ok := d.docs[v.Parent]
		if !ok {
			return 0, ErrDenied
		}
		v.Top = p.Top
		v.Sandbox = v.Sandbox || p.Sandbox
	}
	v.ID = DocID(ids.Add(1))
	if v.ID == 0 {
		return 0, ErrDenied
	}
	if v.Parent == 0 {
		v.Top = v.ID
	}
	if v.Sandbox {
		v.Origin = ""
	}
	v.URL = copyURL(v.URL)
	d.docs[v.ID] = v
	return v.ID, nil
}

type NetRequest struct {
	Client      DocID
	URL         string
	Method      string
	Header      http.Header
	Body        []byte
	Dest        netload.Destination
	Mode        string
	Credentials string
	Redirect    netload.RedirectMode
	FrameParent DocID
	NavToken    uint64
}
type Net struct {
	Docs   *Docs
	Loader *netload.Loader
	mu     sync.Mutex
	tokens map[uint64]string
	// navGen numbers the top-level document fetches: only the newest
	// one may commit a document (a superseded one that answers late
	// gets no authority).
	navGen uint64
}

func NewNet(d *Docs, l *netload.Loader) *Net {
	if d == nil {
		d = NewDocs()
	}
	return &Net{Docs: d, Loader: l, tokens: make(map[uint64]string)}
}

// maxDocURL bounds the URL a document record keeps (as request URLs).
const maxDocURL = 16384

func validURL(u *url.URL) bool {
	return u != nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil && u.Opaque == ""
}
func (n *Net) IssueNavToken(u *url.URL) uint64 {
	if !validURL(u) || len(u.String()) > 16384 {
		return 0
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.tokens) >= 1024 {
		return 0
	}
	// Random, not sequential: the token alone lets a tab make a
	// browser-class (no address rules) document fetch, so it must not be
	// guessable from an earlier one. A wrong guess burns the token.
	for range 4 {
		var b [8]byte
		rand.Read(b[:])
		id := binary.LittleEndian.Uint64(b[:])
		if _, dup := n.tokens[id]; id != 0 && !dup {
			n.tokens[id] = u.String()
			return id
		}
	}
	return 0
}
func forbidden(k string) bool {
	k = strings.ToLower(k)
	if strings.HasPrefix(k, "sec-") || strings.HasPrefix(k, "proxy-") {
		return true
	}
	switch k {
	case "date", "dnt", "permissions-policy", "set-cookie", "x-http-method", "x-http-method-override", "x-method-override", "cookie", "cookie2", "host", "origin", "referer", "authorization", "connection", "content-length", "transfer-encoding", "te", "trailer", "upgrade", "expect", "accept-encoding", "accept-charset", "access-control-request-method", "access-control-request-headers", "keep-alive", "via":
		return true
	}
	return false
}
func token(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range []byte(s) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c))) {
			return false
		}
	}
	return true
}
func (n *Net) Build(r NetRequest) (netload.Request, error) {
	q := netload.Request{}
	deny := func() (netload.Request, error) { return netload.Request{}, ErrDenied }
	if len(r.URL) > 16384 || len(r.Body) > 8<<20 || len(r.Method) > 32 || len(r.Header) > 128 || r.Dest < netload.DestEmpty || r.Dest > netload.DestObject || r.Redirect < netload.RedirectFollow || r.Redirect > netload.RedirectManual {
		return deny()
	}
	u, err := url.Parse(r.URL)
	if err != nil || !validURL(u) {
		return deny()
	}
	q.URL = u
	q.Method = r.Method
	if q.Method == "" {
		q.Method = "GET"
	}
	if !token(q.Method) {
		return deny()
	}
	switch strings.ToUpper(q.Method) {
	case "CONNECT", "TRACE", "TRACK":
		return deny()
	}
	switch r.Mode {
	case "navigate", "cors", "no-cors", "same-origin":
	default:
		return deny()
	}
	switch r.Credentials {
	case "omit":
		q.Credentials = netload.CredentialsOmit
	case "same-origin":
		q.Credentials = netload.CredentialsSameOrigin
	case "include":
		q.Credentials = netload.CredentialsInclude
	default:
		return deny()
	}
	q.Dest = r.Dest
	q.Redirect = r.Redirect
	docNav := r.Dest == netload.DestDocument || r.Dest == netload.DestIframe
	if docNav != (r.Mode == "navigate") {
		return deny()
	}
	if r.Dest == netload.DestDocument && r.NavToken == 0 {
		// A top-level navigation started by one of the tab's documents
		// (a link, a form, a script): built with that document's
		// authority, never as the browser's own (no token, so no
		// browser-class fetch). The new document has no ancestors.
		d, ok := n.Docs.Get(r.Client)
		if !ok || r.FrameParent != 0 {
			return deny()
		}
		q.Initiator = copyURL(d.URL)
		q.Referrer = copyURL(d.URL)
		if d.Origin == "" {
			q.Initiator = &url.URL{Scheme: "about", Opaque: "blank"}
			q.NoReferrer = true
		}
	} else if r.Dest == netload.DestDocument {
		if r.Client != 0 || r.FrameParent != 0 {
			return deny()
		}
	} else {
		if r.NavToken != 0 {
			return deny()
		}
		d, ok := n.Docs.Get(r.Client)
		if !ok {
			return deny()
		}
		if r.Dest == netload.DestIframe {
			if r.FrameParent != r.Client {
				return deny()
			}
		} else if r.FrameParent != 0 {
			return deny()
		}
		top, ok := n.Docs.Get(d.Top)
		if !ok {
			return deny()
		}
		q.Initiator = copyURL(d.URL)
		q.TopLevel = copyURL(top.URL)
		if top.Origin == "" {
			q.TopLevel = &url.URL{Scheme: "about", Opaque: "blank"}
		}
		q.Referrer = copyURL(d.URL)
		if d.Origin == "" {
			q.Initiator = &url.URL{Scheme: "about", Opaque: "blank"}
			q.NoReferrer = true
			q.Credentials = netload.CredentialsOmit
		}
		site := netload.CookiePartitionKey(top.URL)
		for i := 0; i < MaxDocs; i++ {
			if d.Origin == "" || site == "" || netload.CookiePartitionKey(d.URL) != site {
				q.CrossSiteAncestor = true
			}
			if d.Parent == 0 {
				break
			}
			d, ok = n.Docs.Get(d.Parent)
			if !ok || i == MaxDocs-1 {
				return deny()
			}
		}
		if r.Mode == "same-origin" && !origin.FromURL(q.Initiator).SameOrigin(origin.FromURL(u)) {
			return deny()
		}
		if r.Mode == "same-origin" {
			initiator := origin.FromURL(q.Initiator)
			q.CheckRedirect = func(h *netload.RedirectHop) error {
				if !origin.SameOriginURL(initiator, h.URL) {
					return ErrDenied
				}
				return nil
			}
		}
	}
	q.Header = make(http.Header)
	size := 0
	for k, vs := range r.Header {
		if len(k) > 65536 || !token(k) || len(vs) > 128 {
			return deny()
		}
		size += len(k)
		if size > 65536 {
			return deny()
		}
		for _, v := range vs {
			size += len(v)
			if size > 65536 || strings.ContainsAny(v, "\r\n\x00") {
				return deny()
			}
			if !forbidden(k) {
				q.Header.Add(k, v)
			}
		}
	}
	q.Body = append([]byte(nil), r.Body...)
	if r.Dest == netload.DestDocument && r.NavToken != 0 {
		n.mu.Lock()
		want, ok := n.tokens[r.NavToken]
		if ok {
			delete(n.tokens, r.NavToken)
		}
		n.mu.Unlock()
		if !ok || want != r.URL {
			return deny()
		}
	}
	return q, nil
}
func (n *Net) Do(ctx context.Context, r NetRequest) (*netload.Response, *netload.Stream, error) {
	q, err := n.Build(r)
	if err != nil {
		return nil, nil, err
	}
	return n.do(ctx, r, q)
}

// do fetches a request Build has made from r.
func (n *Net) do(ctx context.Context, r NetRequest, q netload.Request) (*netload.Response, *netload.Stream, error) {
	if n.Loader == nil || n.Loader.Remote != nil {
		return nil, nil, ErrDenied
	}
	var gen uint64
	if r.Dest == netload.DestDocument {
		n.mu.Lock()
		// A page navigation carries its document's authority, checked
		// by Build: a newer top-level document may have revoked it
		// since. Checked again under the lock commits take, so a
		// revoked document can never get a generation.
		if r.NavToken == 0 {
			if _, ok := n.Docs.Get(r.Client); !ok {
				n.mu.Unlock()
				return nil, nil, ErrDenied
			}
		}
		n.navGen++
		gen = n.navGen
		n.mu.Unlock()
	}
	resp, s, err := n.Loader.FetchStream(ctx, q)
	if err != nil || resp == nil {
		return resp, s, err
	}
	// Response policy filters belong here, before committing any document.
	if r.Dest == netload.DestDocument || r.Dest == netload.DestIframe {
		// The response URL is the server's (redirects): bound what each of
		// the table's entries keeps in the parent.
		if resp.URL == nil || len(resp.URL.String()) > maxDocURL {
			if s != nil {
				s.Close()
			}
			return nil, nil, ErrDenied
		}
		org := origin.FromURL(resp.URL)
		v := Doc{URL: resp.URL, Parent: r.FrameParent}
		if !org.IsOpaque() {
			v.Origin = org.Serialize()
		}
		for _, policy := range resp.Header.Values("Content-Security-Policy") {
			for _, directive := range strings.Split(policy, ";") {
				fields := strings.Fields(strings.ToLower(directive))
				if len(fields) > 0 && fields[0] == "sandbox" {
					allowed := false
					for _, f := range fields[1:] {
						allowed = allowed || f == "allow-same-origin"
					}
					v.Sandbox = v.Sandbox || !allowed
				}
			}
		}
		var id DocID
		var e error
		if r.Dest == netload.DestDocument {
			// Under n.mu: a newer navigation cannot start between the
			// check and the replacement.
			n.mu.Lock()
			if gen != n.navGen {
				e = ErrSuperseded
			} else {
				id, e = n.Docs.replaceAll(v)
			}
			n.mu.Unlock()
		} else {
			// A frame of a revoked document has no parent any more.
			id, e = n.Docs.add(v)
		}
		if e != nil {
			if s != nil {
				s.Close()
			}
			return nil, nil, e
		}
		resp.Client = uint64(id)
	}
	return resp, s, nil
}
