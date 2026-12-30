package browserhub

import (
	"cmp"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

func TestHostLabels(t *testing.T) {
	a := HostLabel("node-a")
	if a != HostLabel("node-a") || a == HostLabel("node-b") || !regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`).MatchString(a) {
		t.Fatal(a)
	}
	for in, want := range map[string]string{
		"http://localhost:3000/x?y#z": "http://nx.localhost:3000/x?y#z", "https://127.0.0.1/": "https://nx.localhost/",
		"http://[::1]:5173/": "http://nx.localhost:5173/", "http://0.0.0.0:1/": "http://nx.localhost:1/", "http://LOCALHOST.:2/": "http://nx.localhost:2/",
		"http://localhost.example.com/": "http://localhost.example.com/", "http://ny.localhost:3/": "http://ny.localhost:3/", "about:blank": "about:blank",
	} {
		if got := withLabel(in, "nx"); got != want {
			t.Errorf("withLabel(%s) = %s, want %s", in, got, want)
		}
	}
	for in, want := range map[string]string{"nx.localhost": "nx", "NX.LocalHost.": "nx", "a.b.localhost": "", "localhost": "", "nx.localhost.com": ""} {
		if got := labelOf(in); got != want {
			t.Errorf("labelOf(%s) = %q", in, got)
		}
	}
}

func headers(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return h
}

func TestCrossSite(t *testing.T) {
	own, other, public := "http://nx.localhost:3000", "http://ny.localhost:3000", "https://evil.example"
	for _, c := range []struct {
		name string
		h    http.Header
		want bool
	}{
		{"own page's fetch", headers("Origin", own, "Sec-Fetch-Site", "same-site", "Sec-Fetch-Mode", "cors"), false},
		{"own image", headers("Referer", own+"/", "Sec-Fetch-Site", "same-origin", "Sec-Fetch-Mode", "no-cors"), false},
		{"address bar", headers("Sec-Fetch-Site", "none", "Sec-Fetch-Mode", "navigate"), false},
		{"sign-in coming back", headers("Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "document"), false},
		{"framed by a public page", headers("Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "iframe"), true},
		{"framed by its own page", headers("Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "iframe", "Referer", own+"/"), false},
		{"public form", headers("Method", "POST", "Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "document", "Origin", public), true},
		{"public form, sent on from bare localhost", headers("Method", "POST", "Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "document", "Origin", "null", "Referer", public+"/"), true},
		{"own form", headers("Method", "POST", "Sec-Fetch-Site", "same-origin", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "document", "Origin", own), false},
		{"own form, sent on from bare localhost", headers("Method", "POST", "Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "navigate", "Sec-Fetch-Dest", "document", "Origin", "null", "Referer", own+"/"), false},
		{"public fetch", headers("Origin", public, "Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "cors"), true},
		{"public image", headers("Referer", public+"/", "Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "no-cors"), true},
		{"sandboxed page", headers("Origin", "null", "Sec-Fetch-Mode", "cors"), true},
		{"another node's page", headers("Origin", other, "Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "cors"), true},
		{"no sign of where from", headers(), true},
		{"own WebSocket", headers("Upgrade", "websocket", "Origin", own), false},
		{"public WebSocket", headers("Upgrade", "websocket", "Origin", public), true},
		{"WebSocket without an origin", headers("Upgrade", "websocket"), true},
		{"WebSocket that claims to navigate", headers("Upgrade", "websocket", "Origin", public, "Sec-Fetch-Mode", "navigate"), true},
	} {
		r := &http.Request{Method: cmp.Or(c.h.Get("Method"), "GET"), Header: c.h}
		if got := crossSite(r, "nx"); got != c.want {
			t.Errorf("%s: blocked = %v", c.name, got)
		}
	}
}

func TestResponseHeaders(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r = r.WithContext(contextWith(r, route{label: "nx"}))
	h := headers("Location", "http://localhost:3000/cb?next=http://localhost/", "Access-Control-Allow-Origin", "http://localhost:3001")
	h.Add("Set-Cookie", "a=1; Domain=localhost; Path=/")
	h.Add("Set-Cookie", "b=2; Path=/; domain=.localhost")
	h.Add("Set-Cookie", "c=3; Domain=example.com")
	if err := rewriteResponse(&http.Response{Header: h, Request: r}); err != nil {
		t.Fatal(err)
	}
	if got := h.Get("Location"); got != "http://nx.localhost:3000/cb?next=http://nx.localhost/" {
		t.Errorf("Location %s", got)
	}
	if got := h.Get("Access-Control-Allow-Origin"); got != "http://nx.localhost:3001" {
		t.Errorf("CORS %s", got)
	}
	if c := h["Set-Cookie"]; c[0] != "a=1; Path=/" || c[1] != "b=2; Path=/" || c[2] != "c=3; Domain=example.com" {
		t.Errorf("cookies %q", c)
	}
}

// TestRefusals: the daemon gets a code and words for the employee; only a bad key makes it ask for another.
func TestRefusals(t *testing.T) {
	for err, want := range map[error]string{
		errKey:           `401 {"code":"unauthorized"`,
		browsers.ErrFull: `409 {"code":"browser_full"`,
		fmt.Errorf("up: %w", &http.MaxBytesError{}): `413 {"code":"file_too_large","detail":"the file is larger than 200 MB"`,
		browsers.ErrDiskLow:                         `507 {"code":"disk_low"`,
		&browsers.ServiceError{Status: 502, Code: "x", Detail: "/var/lib/secret"}: `500 {"code":"internal","detail":"something went wrong`,
	} {
		w := httptest.NewRecorder()
		Refuse(w, err)
		if got := fmt.Sprintf("%d %s", w.Code, w.Body); !strings.HasPrefix(got, want) {
			t.Errorf("%v: %s, want %s", err, got, want)
		}
	}
}
