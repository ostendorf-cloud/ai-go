// SPDX-License-Identifier: Apache-2.0

package ai

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"
)

var (
	errUnreachable = errors.New("unreachable")
	errDestination = errors.New("destination denied")
)

type network struct {
	local, plaintext bool
	lookup           func(context.Context, string, string) ([]netip.Addr, error)
	dial             func(context.Context, string, string) (net.Conn, error)
}

var excluded = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
}

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.Zone() != "" || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, p := range excluded {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

func (n network) connect(ctx context.Context, proto, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, ErrTransport
	}
	if n.lookup == nil {
		n.lookup = net.DefaultResolver.LookupNetIP
	}
	if n.dial == nil {
		n.dial = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	}
	ips, err := n.lookup(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, errors.Join(ErrTransport, errUnreachable, err)
	}
	for _, ip := range ips {
		trusted := n.local && (ip.Unmap().IsLoopback() || ip.Unmap().IsPrivate())
		if !trusted && (n.plaintext || !public(ip)) {
			return nil, errors.Join(ErrTransport, errDestination)
		}
	}
	conn, err := n.dial(ctx, proto, net.JoinHostPort(ips[0].Unmap().String(), port))
	if err != nil {
		return nil, errors.Join(errUnreachable, err)
	}
	return conn, nil
}

// Each POST gets a fresh connection. Replaying a paid request risks a double charge.
func (n network) client() *http.Client {
	return &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{DialContext: n.connect, DisableKeepAlives: true, MaxResponseHeaderBytes: 1 << 16}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
