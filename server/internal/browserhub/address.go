package browserhub

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

// Addresses: which ones a page may be sent to, and localhost, which in a shared browser means a
// different machine for every employee. A node's localhost is http://<host label>.localhost there.

// HostLabel is the node's name in browsers (session.open.browser.host_label): always the same, so
// that sign-ins of local pages last, and derived from the node's random id, so nobody else can tell it.
func HostLabel(nodeID string) string {
	sum := sha256.Sum256([]byte("browser-host:" + nodeID))
	return "n" + hex.EncodeToString(sum[:8])
}

const localSuffix = ".localhost"

// labelOf is the host label of a <label>.localhost name, "" for any other host.
func labelOf(host string) string {
	label, ok := strings.CutSuffix(strings.ToLower(strings.TrimSuffix(host, ".")), localSuffix)
	if !ok || strings.Contains(label, ".") {
		return ""
	}
	return label
}

// bareLocal reports localhost itself, by name or address.
func bareLocal(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if host == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && (a.Unmap().IsLoopback() || a.IsUnspecified())
}

var (
	errBadURL    = errors.New("Cannot navigate to invalid URL")
	errBadScheme = errors.New("This address is not allowed here: only http, https, about:blank, data and blob")
)

// checkURL parses an address a page is sent to and refuses the ones that lead out of the web
// (files, Chrome's own pages).
func checkURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" {
		return nil, errBadURL
	}
	switch u.Scheme {
	case "http", "https":
		if u.Hostname() == "" {
			return nil, errBadURL
		}
		return u, nil
	case "data", "blob":
		return u, nil
	case "about":
		if u.Opaque == "blank" {
			return u, nil
		}
	}
	return nil, errBadScheme
}

// withLabel is the address with a bare localhost named after the node; others stay as they are.
func withLabel(raw, label string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !bareLocal(u.Hostname()) {
		return raw
	}
	u.Host = strings.TrimSuffix(label+localSuffix+":"+u.Port(), ":")
	return u.String()
}

// hostOf is the host of an address, "" when it has none.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

var (
	bareOrigin    = regexp.MustCompile(`(?i)//(localhost|127\.0\.0\.1|\[::1\])(:|/|$)`)
	labelOrigin   = regexp.MustCompile(`(?i)//[a-z0-9-]+\.localhost(:|/|$)`)
	localhostOnly = regexp.MustCompile(`(?i);\s*domain=\.?(localhost|127\.0\.0\.1)\s*(;|$)`)
)

// toBare turns the labelled host of an Origin, Referer or Location into localhost, toLabelled back.
func toBare(v string) string { return labelOrigin.ReplaceAllString(v, "//localhost$1") }

func toLabelled(v, label string) string {
	return bareOrigin.ReplaceAllString(v, "//"+label+localSuffix+"$2")
}
