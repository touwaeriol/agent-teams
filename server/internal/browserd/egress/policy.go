package egress

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// ErrDenied is returned for an address browsers must not reach.
var ErrDenied = errors.New("address not allowed")

// networksTTL is how long the last list of Docker networks counts; without a newer one everything is denied.
const networksTTL = 45 * time.Second

// denied4 is every IPv4 range that is not public unicast (IANA special-purpose registry, multicast, reserved).
var denied4 = prefixes("0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
	"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16", "198.18.0.0/15",
	"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4")

// public6 is the only IPv6 range handed out for public unicast: NAT64 (64:ff9b::/96), IPv4-compatible,
// unique local, link-local and multicast addresses are all outside it.
var public6 = netip.MustParsePrefix("2000::/3")

// denied6 are the parts of public6 that embed an IPv4 address or are not routed: Teredo and the other
// protocol assignments, documentation, 6to4.
var denied6 = prefixes("2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20")

func prefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, s := range list {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

// Resolver looks up a host name (*net.Resolver).
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Policy decides which addresses browsers may reach.
type Policy struct {
	host     []netip.Prefix // the machine's own public addresses
	resolver Resolver

	mu       sync.RWMutex
	networks []netip.Prefix // the machine's Docker networks
	until    time.Time
}

// NewPolicy denies everything until SetNetworks is called.
func NewPolicy(host []netip.Prefix, r Resolver) *Policy { return &Policy{host: host, resolver: r} }

// SetNetworks replaces the Docker networks; ok=false (they could not be read) denies everything.
func (p *Policy) SetNetworks(nets []netip.Prefix, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.networks, p.until = nets, time.Time{}
	if ok {
		p.until = time.Now().Add(networksTTL)
	}
}

// Check returns ErrDenied unless a is a public address outside this machine.
func (p *Policy) Check(a netip.Addr) error {
	if a.Zone() != "" {
		return ErrDenied
	}
	a = a.Unmap()
	p.mu.RLock()
	defer p.mu.RUnlock()
	if time.Now().After(p.until) || !public(a) || contains(p.host, a) || contains(p.networks, a) {
		return ErrDenied
	}
	return nil
}

func public(a netip.Addr) bool {
	if a.Is4() {
		return !contains(denied4, a)
	}
	return public6.Contains(a) && !contains(denied6, a) && !isatap(a)
}

// isatap reports an interface id of the form [02]00:5efe:<IPv4> (RFC 5214), under any prefix.
func isatap(a netip.Addr) bool {
	b := a.As16()
	return b[8]&^2 == 0 && b[9] == 0 && b[10] == 0x5e && b[11] == 0xfe
}

func contains(list []netip.Prefix, a netip.Addr) bool {
	for _, p := range list {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// Resolve returns the addresses of host that may be connected to; ErrDenied when it has only others.
func (p *Policy) Resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	addrs := []netip.Addr{}
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = append(addrs, a)
	} else if addrs, err = p.resolver.LookupNetIP(ctx, "ip", host); err != nil {
		return nil, err
	}
	var ok []netip.Addr
	for _, a := range addrs {
		if p.Check(a) == nil {
			ok = append(ok, a.Unmap())
		}
	}
	if len(ok) == 0 {
		return nil, ErrDenied
	}
	return ok, nil
}

// ParseDeny reads the machine's public addresses: comma-separated IPs and CIDRs. A bare IPv6
// address stands for its /64, all of which is routed to the machine.
func ParseDeny(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, item := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		p, err := parseDeny(item)
		if err != nil {
			return nil, fmt.Errorf("%q is not an IP address or CIDR", item)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func parseDeny(item string) (netip.Prefix, error) {
	if strings.Contains(item, "/") {
		return netip.ParsePrefix(item)
	}
	a, err := netip.ParseAddr(item)
	if err != nil {
		return netip.Prefix{}, err
	}
	if a = a.Unmap(); a.Is4() {
		return a.Prefix(32)
	}
	return a.Prefix(64)
}

// loopback reports localhost, *.localhost and loopback addresses: they mean the employee's node.
func loopback(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.Unmap().IsLoopback()
}
