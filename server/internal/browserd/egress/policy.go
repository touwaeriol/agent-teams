package egress

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/publicip"
)

// ErrDenied is returned for an address browsers must not reach.
var ErrDenied = errors.New("address not allowed")

// networksTTL is how long the last list of Docker networks counts; without a newer one everything is denied.
const networksTTL = 45 * time.Second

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
	p.mu.RLock()
	defer p.mu.RUnlock()
	if time.Now().After(p.until) || !publicip.Is(a, p.host) || !publicip.Is(a, p.networks) {
		return ErrDenied
	}
	return nil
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

// loopback reports localhost, *.localhost and loopback addresses: they mean the employee's node.
func loopback(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.Unmap().IsLoopback()
}
