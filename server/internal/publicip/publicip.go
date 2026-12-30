// Package publicip tells public addresses from inside ones: the one rule for what the employees' browsers
// (browserd/egress) and the console (an external browser) may connect to.
package publicip

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// notPublic4 is every IPv4 range that is not public unicast (IANA special-purpose registry,
// multicast, reserved).
var notPublic4 = prefixes("0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
	"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15",
	"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4")

// public6 is the only IPv6 range handed out for public unicast; notPublic6 are its parts that embed
// an IPv4 address or are not routed (Teredo and other protocol assignments, documentation, 6to4).
var (
	public6    = netip.MustParsePrefix("2000::/3")
	notPublic6 = prefixes("2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20")
)

func prefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, s := range list {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

// Is reports whether a is a public unicast address outside deny.
func Is(a netip.Addr, deny []netip.Prefix) bool {
	if a.Zone() != "" {
		return false
	}
	a = a.Unmap()
	if within(deny, a) {
		return false
	}
	if a.Is4() {
		return !within(notPublic4, a)
	}
	return public6.Contains(a) && !within(notPublic6, a) && !isatap(a)
}

// isatap reports an interface id of the form [02]00:5efe:<IPv4> (RFC 5214), under any prefix.
func isatap(a netip.Addr) bool {
	b := a.As16()
	return b[8]&^2 == 0 && b[9] == 0 && b[10] == 0x5e && b[11] == 0xfe
}

func within(list []netip.Prefix, a netip.Addr) bool {
	for _, p := range list {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// ParseDeny reads the machine's own public addresses (BROWSER_DENY): IPs and CIDRs separated by
// commas or spaces. A bare IPv6 address stands for its /64, all of which is routed to the machine.
func ParseDeny(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		p, err := parseDeny(item)
		if err != nil {
			return nil, fmt.Errorf("BROWSER_DENY: %q is not an IP address or CIDR", item)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func parseDeny(item string) (netip.Prefix, error) {
	if strings.Contains(item, "/") {
		p, err := netip.ParsePrefix(item)
		if err == nil && p.Addr().Is4In6() { // Is compares unmapped addresses: such a range would match none
			return p.Addr().Unmap().Prefix(p.Bits() - 96) // an error below /96
		}
		return p, err
	}
	a, err := netip.ParseAddr(item)
	if err != nil {
		return netip.Prefix{}, err
	}
	if a.Zone() != "" {
		return netip.Prefix{}, errors.New("an address with a zone is not public")
	}
	if a = a.Unmap(); a.Is4() {
		return a.Prefix(32)
	}
	return a.Prefix(64)
}
