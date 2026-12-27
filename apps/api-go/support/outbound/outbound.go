// Package outbound keeps requests to an address a customer chose off the platform's own
// network: the host is looked up once, must be public, and the connection goes to the
// address that was checked.
package outbound

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"
)

var (
	// ErrUnresolved is a host with no usable answer; trying again later may help.
	ErrUnresolved = errors.New("The host did not resolve to permitted IPv4 addresses.")
	// ErrNotPublic is a host with an address that is not on the public internet.
	ErrNotPublic = errors.New("The host resolves to a non-public address.")
)

// Resolve is how a host is looked up; tests may stand in for DNS.
var Resolve = func(ctx context.Context, host string) ([]string, error) {
	addresses, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	out := make([]string, 0, len(addresses))
	for _, address := range addresses {
		out = append(out, address.String())
	}

	return out, err
}

// Public is the address to connect to for a host, every one of whose addresses is public.
func Public(ctx context.Context, host string) (string, error) {
	addresses, err := Resolve(ctx, host)
	if err != nil || len(addresses) == 0 || len(addresses) > 32 {
		return "", ErrUnresolved
	}
	for _, address := range addresses {
		if !publicIPv4(address) {
			return "", ErrNotPublic
		}
	}

	return addresses[0], nil
}

// notPublic are the IPv4 ranges never reached: PHP's private and reserved ranges, and
// those the PHP application's WebhookDestination named besides.
var notPublic = func() []netip.Prefix {
	var out []netip.Prefix
	for _, text := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "0.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "240.0.0.0/4",
		"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4"} {
		out = append(out, netip.MustParsePrefix(text))
	}

	return out
}()

func publicIPv4(text string) bool {
	address, err := netip.ParseAddr(text)
	if err != nil || !address.Is4() {
		return false
	}
	for _, prefix := range notPublic {
		if prefix.Contains(address) {
			return false
		}
	}

	return true
}

// Transport connects only to the address that was checked, never after a second lookup,
// and through no proxy. The host's certificate is still what is asked for.
func Transport(address, port string) *http.Transport {
	return transport(net.JoinHostPort(address, port))
}

// Direct is Transport to wherever the request names, for a receiver of the operator's own.
func Direct() *http.Transport { return transport("") }

func transport(to string) *http.Transport {
	dialer := &net.Dialer{Timeout: 3 * time.Second}

	return &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, where string) (net.Conn, error) {
			if to != "" {
				where = to
			}

			return dialer.DialContext(ctx, "tcp4", where)
		},
		TLSHandshakeTimeout: 3 * time.Second,
		DisableKeepAlives:   true,
	}
}
