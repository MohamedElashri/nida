package linkcheck

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"time"
)

var nonPublicNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

var globalIPv6 = netip.MustParsePrefix("2000::/3")

func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || (ip.Is6() && !globalIPv6.Contains(ip)) {
		return false
	}
	for _, prefix := range nonPublicNetworks {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

// NewClient limits outbound requests to public addresses unless private
// links were explicitly enabled. The public transport connects directly so
// the address it checks is the address used for the connection.
func NewClient(allowPrivate bool) *http.Client {
	client := &http.Client{Timeout: 15 * time.Second}
	if allowPrivate {
		return client
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = dialPublic
	client.Transport = transport
	return client
}

const publicDialTimeout = 10 * time.Second

func dialPublic(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := net.Dialer{KeepAlive: 30 * time.Second}
	return dialPublicWith(ctx, network, address, net.DefaultResolver.LookupNetIP, dialer.DialContext)
}

func dialPublicWith(
	ctx context.Context,
	network, address string,
	resolve func(context.Context, string, string) ([]netip.Addr, error),
	dial func(context.Context, string, string) (net.Conn, error),
) (net.Conn, error) {
	// The transport detaches connection establishment from request timeouts.
	// Bound resolution and all connection attempts with a separate deadline.
	ctx, cancel := context.WithTimeout(ctx, publicDialTimeout)
	defer cancel()
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	addresses, err := resolve(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	var public []netip.Addr
	for _, ip := range addresses {
		if publicAddress(ip) {
			public = append(public, ip.Unmap())
		}
	}
	deadline, _ := ctx.Deadline()
	var connectionErrors []error
	for i, ip := range public {
		// Reserve time for subsequent addresses when the first is unreachable.
		budget := time.Until(deadline) / time.Duration(len(public)-i)
		attempt, cancel := context.WithTimeout(ctx, budget)
		conn, err := dial(attempt, network, net.JoinHostPort(ip.String(), port))
		cancel()
		if err == nil {
			return conn, nil
		}
		connectionErrors = append(connectionErrors, err)
	}
	if len(connectionErrors) == 0 {
		return nil, fmt.Errorf("host %q has no permitted public address", host)
	}
	return nil, errors.Join(connectionErrors...)
}
