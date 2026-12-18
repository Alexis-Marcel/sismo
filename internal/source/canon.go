package source

import (
	"net/url"
	"strings"
)

// trackingParams are query parameters that only track the reader.
var trackingParams = map[string]bool{
	"fbclid": true, "gclid": true, "dclid": true, "msclkid": true, "mc_cid": true,
	"mc_eid": true, "igshid": true, "ref_src": true, "cmpid": true, "xtor": true,
}

// Canonical returns the URL with a lowercase scheme and host, no fragment, no
// default port and no tracking parameters (utm_*, fbclid, gclid...), so that
// the same article read twice has the same URL. It returns the input trimmed
// when it does not parse as an absolute URL.
func Canonical(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	if (u.Scheme == "http" && u.Port() == "80") || (u.Scheme == "https" && u.Port() == "443") {
		u.Host = u.Hostname()
	}
	u.Fragment, u.RawFragment = "", ""
	if u.RawQuery != "" {
		// Keep the other parameters as they are: their order and bytes may matter.
		var kept []string
		for _, pair := range strings.Split(u.RawQuery, "&") {
			k, _, _ := strings.Cut(pair, "=")
			if k, err := url.QueryUnescape(k); err == nil {
				lk := strings.ToLower(k)
				if strings.HasPrefix(lk, "utm_") || trackingParams[lk] {
					continue
				}
			}
			if pair != "" {
				kept = append(kept, pair)
			}
		}
		u.RawQuery = strings.Join(kept, "&")
		u.ForceQuery = false
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

// domain returns the host of a URL without "www.", lowercase, "" if none.
func domain(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
}
