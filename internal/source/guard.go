package source

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// maxRedirects is how many redirects one request follows.
const maxRedirects = 5

// errPrivateRedirect refuses a redirect from a public server into the private
// network: a feed must not make sismo request a machine of the LAN.
var errPrivateRedirect = errors.New("redirect to a private address refused")

// lookupHost resolves a host for checkRedirect; tests replace it.
var lookupHost = func(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// checkRedirect follows at most maxRedirects http(s) redirects and refuses
// one that leads from a public host to a loopback, private, link-local or
// unspecified address. A feed configured on the LAN may still redirect
// within the LAN: the operator chose it.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
		return fmt.Errorf("redirect to %q refused", req.URL.Scheme)
	}
	ctx, cancel := context.WithTimeout(req.Context(), 5*time.Second)
	defer cancel()
	if isPrivate(ctx, via[0].URL.Hostname()) {
		return nil
	}
	if isPrivate(ctx, req.URL.Hostname()) {
		return fmt.Errorf("%s: %w", req.URL.Host, errPrivateRedirect)
	}
	return nil
}

// isPrivate tells whether host is, or resolves to, an address outside the
// public internet. A host that does not resolve is not private: the request
// then fails on its own.
func isPrivate(ctx context.Context, host string) bool {
	if host == "localhost" {
		return true
	}
	addrs := []netip.Addr{}
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = append(addrs, a)
	} else if res, err := lookupHost(ctx, host); err == nil {
		addrs = res
	}
	for _, a := range addrs {
		a = a.Unmap()
		if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() ||
			a.IsUnspecified() || a.IsMulticast() || cgnat.Contains(a) {
			return true
		}
	}
	return false
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")
