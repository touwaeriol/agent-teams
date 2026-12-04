package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/config"
)

func TestCORS(t *testing.T) {
	srv := New(Deps{Config: config.Config{PublicURL: "https://agent.example.com"}}).Handler()

	// Cross-origin preflight is answered 204 without Allow-Credentials.
	pre := httptest.NewRequest(http.MethodOptions, "/api/projects", nil)
	pre.Header.Set("Origin", "capacitor://localhost")
	pre.Header.Set("Access-Control-Request-Method", "POST")
	pre.Header.Set("Access-Control-Request-Headers", "Authorization, Content-Type")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, pre)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("preflight = %d", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("Allow-Origin = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("Allow-Credentials must be empty, got %q", got)
	}
	for _, want := range []string{"Authorization", "X-Client-Auth"} {
		if !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), want) {
			t.Errorf("Allow-Headers lacks %s: %s", want, rec.Header().Get("Access-Control-Allow-Headers"))
		}
	}
	for _, want := range []string{"X-Session-Token", "X-Media-Ticket", "ETag"} {
		if !strings.Contains(rec.Header().Get("Access-Control-Expose-Headers"), want) {
			t.Errorf("Expose-Headers lacks %s: %s", want, rec.Header().Get("Access-Control-Expose-Headers"))
		}
	}

	// Non-CORS OPTIONS on a known route still answers 405.
	plain := httptest.NewRequest(http.MethodOptions, "/healthz", nil)
	rec2 := httptest.NewRecorder()
	srv.ServeHTTP(rec2, plain)
	if rec2.Code != http.StatusMethodNotAllowed {
		t.Fatalf("plain OPTIONS = %d, want 405", rec2.Code)
	}

	// Cross-origin GET gets Allow-Origin + Expose-Headers.
	get := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	get.Header.Set("Origin", "app://bundle")
	rec3 := httptest.NewRecorder()
	srv.ServeHTTP(rec3, get)
	if rec3.Code != http.StatusOK || rec3.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("cross-origin GET = %d, origin = %q", rec3.Code, rec3.Header().Get("Access-Control-Allow-Origin"))
	}
}
