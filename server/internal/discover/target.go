// Package discover finds the apps a host on the home network is serving: it
// tries every TCP port, asks each open one for a page over HTTP, and reports
// the ones that answer the way something opened in a browser does. Nothing
// is added by it; a person picks from what it found.
//
// The rules are pure and tested without a network: CleanHost (what may be
// named), Private (what may be scanned), Classify (what counts as an app).
// Scanner is the part that dials.
package discover

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
)

var (
	// ErrInvalid means what was typed does not name a host.
	ErrInvalid = errors.New("invalid host")
	// ErrNotLocal means the host is not on the home network. HomeApps has no
	// login, so it must not be a port scanner anyone can aim at the internet.
	ErrNotLocal = errors.New("not a host on the home network")
	// ErrUnresolved means no address was found for the host's name.
	ErrUnresolved = errors.New("host not found")
)

// CleanHost reduces what someone typed to the host to scan: a lower-case DNS
// name or an IP address. It is forgiving about the rest of an address, since
// people paste them: "http://Pi5.local:8080/x" names pi5.local. Errors wrap
// ErrInvalid and say what to fix.
func CleanHost(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if _, rest, ok := strings.Cut(s, "://"); ok {
		s = rest
	}
	s, _, _ = strings.Cut(s, "/")
	if s == "" {
		return "", fmt.Errorf("%w: a host name or address is required", ErrInvalid)
	}
	if strings.Contains(s, "@") {
		return "", fmt.Errorf("%w: the host must not contain a user name", ErrInvalid)
	}
	if ip, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")); err == nil {
		return cleanIP(ip)
	}
	if h, _, err := net.SplitHostPort(s); err == nil {
		if ip, err := netip.ParseAddr(h); err == nil {
			return cleanIP(ip)
		}
		s = h
	}
	s = strings.ToLower(strings.TrimSuffix(s, "."))
	if s == "" || len(s) > 253 {
		return "", fmt.Errorf("%w: %q is not a host name", ErrInvalid, raw)
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 || strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
			return "", fmt.Errorf("%w: %q is not a host name", ErrInvalid, raw)
		}
	}
	return s, nil
}

func cleanIP(ip netip.Addr) (string, error) {
	if ip.Zone() != "" {
		return "", fmt.Errorf("%w: an address with a zone (%%%s) cannot be opened from another device", ErrInvalid, ip.Zone())
	}
	return ip.Unmap().String(), nil
}

// cgnat is the range Tailscale (and carrier NAT) hands out. A tailnet is a
// home network as far as a launcher is concerned.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// Private reports whether ip is an address a home network uses: loopback,
// RFC 1918 and IPv6 unique-local, link-local, or the 100.64/10 of a tailnet.
func Private(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || cgnat.Contains(ip)
}

// pick chooses the address to scan from what a name resolved to: IPv4 first,
// because that is what a home app listens on. Every address must be private:
// a name that also points outside is not scanned at all.
func pick(host string, ips []netip.Addr) (netip.Addr, error) {
	if len(ips) == 0 {
		return netip.Addr{}, fmt.Errorf("%w: %s", ErrUnresolved, host)
	}
	best := netip.Addr{}
	for _, ip := range ips {
		ip = ip.Unmap()
		if !Private(ip) {
			return netip.Addr{}, fmt.Errorf("%w: %s is %s", ErrNotLocal, host, ip)
		}
		if !best.IsValid() || ip.Is4() && !best.Is4() {
			best = ip
		}
	}
	return best, nil
}
