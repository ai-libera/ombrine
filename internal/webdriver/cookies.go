package webdriver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"browser/engine"
)

var sameSites = map[string]http.SameSite{"": http.SameSiteDefaultMode, "None": http.SameSiteNoneMode, "Lax": http.SameSiteLaxMode, "Strict": http.SameSiteStrictMode}

func (s *session) cookies(ctx context.Context, t *window, method, path string, b object) (any, *fault) {
	var raw string
	if !t.page.Do(ctx, func(d *engine.Doc) { raw = d.URL() }) {
		return nil, timeout
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return nil, &fault{"invalid cookie domain", "expected HTTP or HTTPS"}
	}
	jar := s.prof.Cookies()
	name, named := strings.CutPrefix(path, "cookie/")
	if method == "POST" && !named {
		var v struct {
			Name, Value            *string
			Domain, Path, SameSite string
			Secure, HttpOnly       bool
			Expiry                 *int64
		}
		data, _ := json.Marshal(b["cookie"])
		if json.Unmarshal(data, &v) != nil || v.Name == nil || v.Value == nil {
			return nil, invalid("invalid cookie")
		}
		mode, ok := sameSites[v.SameSite]
		if !ok {
			return nil, invalid("invalid sameSite")
		}
		if v.Path == "" {
			v.Path = "/"
		}
		c := &http.Cookie{Name: *v.Name, Value: *v.Value, Domain: v.Domain, Path: v.Path, Secure: v.Secure, HttpOnly: v.HttpOnly, SameSite: mode}
		if v.Expiry != nil {
			if *v.Expiry < 0 || *v.Expiry > 253402300799 {
				return nil, invalid("invalid expiry")
			}
			c.Expires = time.Unix(*v.Expiry, 0).UTC()
		}
		if c.Valid() != nil || !strings.HasPrefix(v.Path, "/") {
			return nil, invalid("invalid cookie")
		}
		if !jar.SetHTTPCookie(u, c) {
			return nil, &fault{"unable to set cookie", "cookie rejected"}
		}
		return nil, nil
	}
	if method != "GET" && method != "DELETE" {
		return nil, unknown
	}
	list := []object{}
	for _, c := range jar.AssociatedCookies(u) {
		if named && name != c.Name {
			continue
		}
		domain := c.Domain
		if !c.HostOnly {
			domain = "." + domain
		}
		if method == "DELETE" {
			if c.HostOnly {
				domain = ""
			}
			jar.SetHTTPCookie(u, &http.Cookie{Name: c.Name, Domain: domain, Path: c.Path, Secure: c.Secure, HttpOnly: c.HttpOnly, MaxAge: -1, Partitioned: c.Partition != ""})
			continue
		}
		v := object{"name": c.Name, "value": c.Value, "domain": domain, "path": c.Path, "secure": c.Secure, "httpOnly": c.HttpOnly, "sameSite": "Lax"}
		for k, m := range sameSites {
			if m == c.SameSite && k != "" {
				v["sameSite"] = k
			}
		}
		if c.Persistent {
			v["expiry"] = c.Expires.Unix()
		}
		if named {
			return v, nil
		}
		list = append(list, v)
	}
	if method == "DELETE" {
		return nil, nil
	}
	if named {
		return nil, &fault{"no such cookie", "cookie not found"}
	}
	return list, nil
}
