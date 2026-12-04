package httpapi

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/auth"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func TestRegisterLoginLogout(t *testing.T) {
	h := newHarness(t)
	admin, first := h.signUp("first@example.com")
	if first.Role != "admin" {
		t.Fatalf("first user role %s", first.Role)
	}
	if admin.cookie(SessionCookie) == "" || admin.cookie(CSRFCookie) == "" {
		t.Fatal("cookies not set")
	}
	_, second := h.signUp("second@example.com")
	_, boss := h.signUp("Boss@Example.com")
	if second.Role != "user" || boss.Role != "admin" || boss.Email != "boss@example.com" {
		t.Fatalf("roles %s %s", second.Role, boss.Role)
	}
	c := h.client()
	if r := c.do("POST", "/auth/register", Credentials{"second@example.com", "password123"}); r.Status != 409 {
		t.Fatalf("duplicate = %d", r.Status)
	}
	if r := c.do("POST", "/auth/register", Credentials{"bad", "password123"}); r.Status != 422 || r.apiError(t).Detail != "请输入有效的邮箱地址" {
		t.Fatalf("bad email = %d %s", r.Status, r.Body)
	}
	if r := c.do("POST", "/auth/login", Credentials{"second@example.com", "wrong-pass"}); r.Status != 401 || r.apiError(t).Detail != "邮箱或密码不对" {
		t.Fatalf("wrong password = %d %s", r.Status, r.Body)
	}
	if r := c.do("GET", "/api/me", nil); r.Status != 401 || r.apiError(t).Detail != "请先登录" {
		t.Fatalf("anonymous me = %d %s", r.Status, r.Body)
	}
	var me UserView
	c.must(200, "POST", "/auth/login", Credentials{"SECOND@example.com", "password123"}, nil)
	c.must(200, "GET", "/api/me", nil, &me)
	if me.ID != second.ID {
		t.Fatal("wrong user")
	}
	c.must(204, "POST", "/auth/logout", nil, nil)
	if r := c.do("GET", "/api/me", nil); r.Status != 401 {
		t.Fatalf("after logout = %d", r.Status)
	}
}

func TestCSRFAndBearer(t *testing.T) {
	h := newHarness(t)
	c, _ := h.signUp("a@example.com")
	c.noCSRF = true
	r := c.do("POST", "/api/projects", map[string]string{"name": "x"})
	if r.Status != 403 || r.apiError(t).Code != "csrf" {
		t.Fatalf("write without token = %d %s", r.Status, r.Body)
	}
	c.noCSRF = false
	c.must(201, "POST", "/api/projects", map[string]string{"name": "x"}, nil)
	bearer := h.client()
	bearer.bearer, bearer.noCSRF = c.cookie(SessionCookie), true
	r2 := bearer.must(201, "POST", "/api/projects", map[string]string{"name": "y"}, nil)
	if r2.Header.Get(MediaTicketHeader) == "" {
		t.Fatal("Bearer response lacks X-Media-Ticket")
	}

	// Bundled client login (X-Client-Auth: bearer) receives X-Session-Token and X-Media-Ticket;
	// plain browser login receives neither.
	plainResp := h.client().must(200, "POST", "/auth/login", Credentials{"a@example.com", "password123"}, nil)
	if plainResp.Header.Get(SessionTokenHeader) != "" {
		t.Fatal("browser login should not expose X-Session-Token")
	}
	native := h.client()
	nativeResp := native.must(200, "POST", "/auth/login", Credentials{"a@example.com", "password123"}, nil, ClientAuthHeader, "bearer")
	tok := nativeResp.Header.Get(SessionTokenHeader)
	ticket := nativeResp.Header.Get(MediaTicketHeader)
	if tok == "" || ticket == "" {
		t.Fatalf("native login missing headers: tok=%q ticket=%q", tok, ticket)
	}
	nativeAPI := h.client()
	nativeAPI.bearer, nativeAPI.noCSRF = tok, true
	nativeAPI.must(200, "GET", "/api/me", nil, nil)
	// Media ticket is honored only on media GET routes, never on JSON API routes.
	if res := h.client().do("GET", "/api/me?ticket="+ticket, nil); res.Status != 401 {
		t.Fatalf("/api/me with media ticket = %d, want 401", res.Status)
	}
	if res := h.client().do("GET", "/api/attachments/missing_id?ticket="+ticket, nil); res.Status != 404 {
		t.Fatalf("/api/attachments with media ticket = %d, want 404 (authenticated)", res.Status)
	}
}

func TestV1SessionKeepsWorkingAndGetsCSRF(t *testing.T) {
	h := newHarness(t)
	_, u := h.signUp("a@example.com")
	ctx := context.Background()
	// A session row written by v1: no csrf secret, expiring in 2 days.
	token, hash := auth.NewToken()
	if _, err := store.Exec(ctx, h.db.Pool, `INSERT INTO at_sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '2 days')`, hash, u.ID); err != nil {
		t.Fatal(err)
	}
	c := h.client()
	c.bearer = "" // cookie auth
	c.http.Jar.SetCookies(mustURL(h.srv.URL), []*httpCookie{{Name: SessionCookie, Value: token}})
	var me UserView
	r := c.must(200, "GET", "/api/me", nil, &me)
	if me.ID != u.ID || c.cookie(CSRFCookie) == "" {
		t.Fatalf("v1 session: %s csrf=%q", r.Body, c.cookie(CSRFCookie))
	}
	var expires time.Time
	_ = store.QueryRow(ctx, h.db.Pool, `SELECT expires_at FROM at_sessions WHERE token_hash = $1`, hash).Scan(&expires)
	if time.Until(expires) < 29*24*time.Hour {
		t.Fatalf("session not renewed: %v", expires)
	}
	c.must(201, "POST", "/api/projects", map[string]string{"name": "after-upgrade"}, nil)
}

func TestRegistrationClosedAndRateLimit(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.signUp("a@example.com")
	var s AdminSettings
	admin.must(200, "GET", "/api/admin/settings", nil, &s)
	s.RegistrationOpen = false
	admin.must(200, "PUT", "/api/admin/settings", s, nil)
	c := h.client()
	if r := c.do("POST", "/auth/register", Credentials{"b@example.com", "password123"}); r.Status != 403 {
		t.Fatalf("closed registration = %d", r.Status)
	}
	var last response
	for i := 0; i < 12; i++ {
		last = c.do("POST", "/auth/login", Credentials{"nobody@example.com", "password123"})
	}
	if last.Status != 429 || last.Header.Get("Retry-After") == "" {
		t.Fatalf("rate limit = %d %v", last.Status, last.Header)
	}
}

// TestLoginLimitIgnoresSpoofedHeaders: a client-chosen True-Client-IP / X-Real-IP does not
// open a fresh per-IP bucket, and rotating proxy-reported IPs still hits the per-account limit.
func TestLoginLimitIgnoresSpoofedHeaders(t *testing.T) {
	h := newHarness(t)
	c := h.client()
	var last response
	for i := 0; i < 12; i++ {
		ip := fmt.Sprintf("203.0.113.%d", i)
		last = c.do("POST", "/auth/login", Credentials{fmt.Sprintf("n%d@example.com", i), "password123"},
			"X-Forwarded-For", "192.0.2.77", "True-Client-IP", ip, "X-Real-IP", ip)
	}
	if last.Status != 429 {
		t.Fatalf("spoofed headers bypassed the IP limit: %d", last.Status)
	}
	for i := 0; i < 31; i++ {
		last = c.do("POST", "/auth/login", Credentials{"victim@example.com", "password123"}, "X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i))
	}
	if last.Status != 429 {
		t.Fatalf("per-account limit = %d", last.Status)
	}
}

func TestPasswordChangeAndSessions(t *testing.T) {
	h := newHarness(t)
	c1, _ := h.signUp("a@example.com")
	c2 := h.client()
	c2.must(200, "POST", "/auth/login", Credentials{"a@example.com", "password123"}, nil)
	var sessions []SessionView
	c1.must(200, "GET", "/api/me/sessions", nil, &sessions)
	if len(sessions) != 2 {
		t.Fatalf("sessions %d", len(sessions))
	}
	if r := c1.do("POST", "/api/me/password", map[string]string{"current": "nope", "new": "newpassword1"}); r.Status != 422 {
		t.Fatalf("wrong current = %d", r.Status)
	}
	c1.must(204, "POST", "/api/me/password", map[string]string{"current": "password123", "new": "newpassword1"}, nil)
	if r := c2.do("GET", "/api/me", nil); r.Status != 401 {
		t.Fatal("other session survived a password change")
	}
	c1.must(200, "GET", "/api/me", nil, nil)
	c1.must(200, "GET", "/api/me/sessions", nil, &sessions)
	if len(sessions) != 1 || !sessions[0].Current {
		t.Fatalf("sessions %+v", sessions)
	}
	if r := c1.do("DELETE", "/api/me/sessions/0000000000000000", nil); r.Status != 404 {
		t.Fatalf("delete unknown = %d", r.Status)
	}
	c1.must(204, "DELETE", "/api/me/sessions/"+sessions[0].ID, nil, nil)
	if r := c1.do("GET", "/api/me", nil); r.Status != 401 {
		t.Fatal("deleted session still works")
	}
}

func TestAdminPasswordResetForcesChange(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.signUp("a@example.com")
	_, u := h.signUp("b@example.com")
	var out struct {
		TempPassword string `json:"temp_password"`
	}
	admin.must(200, "POST", "/api/admin/users/"+u.ID+"/password-reset", nil, &out)
	c := h.client()
	var me UserView
	c.must(200, "POST", "/auth/login", Credentials{"b@example.com", out.TempPassword}, &me)
	if !me.MustChangePassword {
		t.Fatal("must_change_password not set")
	}
	if r := c.do("GET", "/api/projects", nil); r.Status != 403 || r.apiError(t).Code != "password_change_required" {
		t.Fatalf("blocked = %d %s", r.Status, r.Body)
	}
	c.must(204, "POST", "/api/me/password", map[string]string{"current": out.TempPassword, "new": "brandnew123"}, nil)
	c.must(200, "GET", "/api/projects", nil, nil)
}
