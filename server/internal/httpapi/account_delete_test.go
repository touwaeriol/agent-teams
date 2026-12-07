package httpapi

import (
	"strings"
	"testing"
)

// TestDeleteMyAccount: the password is required, the account goes with its sessions and node
// links (cookies cleared, every device signed out), the last admin stays, and a second admin may
// leave.
func TestDeleteMyAccount(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.signUp("a@example.com")
	user, u := h.signUp("b@example.com")
	other := h.client()
	other.must(200, "POST", "/auth/login", Credentials{"b@example.com", "password123"}, nil)
	var n createdNode
	user.must(201, "POST", "/api/nodes", map[string]string{"name": "n1"}, &n)

	if r := user.do("DELETE", "/api/me", map[string]string{"password": "wrong-password"}); r.Status != 422 {
		t.Fatalf("wrong password = %d", r.Status)
	}
	r := user.must(204, "DELETE", "/api/me", map[string]string{"password": "password123"}, nil)
	if !strings.Contains(strings.Join(r.Header.Values("Set-Cookie"), "\n"), "Max-Age=0") {
		t.Fatalf("cookies not cleared: %v", r.Header.Values("Set-Cookie"))
	}
	for _, c := range []*client{user, other} {
		if r := c.do("GET", "/api/me", nil); r.Status != 401 {
			t.Fatalf("after delete /api/me = %d", r.Status)
		}
	}
	if len(h.nodes.disconnected) != 1 || h.nodes.disconnected[0] != n.Node.ID {
		t.Fatalf("node links not dropped: %v", h.nodes.disconnected)
	}
	if r := h.client().do("POST", "/auth/login", Credentials{"b@example.com", "password123"}); r.Status != 401 {
		t.Fatalf("login after delete = %d", r.Status)
	}
	if r := admin.do("DELETE", "/api/admin/users/"+u.ID, nil); r.Status != 404 {
		t.Fatalf("admin sees deleted user: %d", r.Status)
	}

	// The only admin cannot leave; once someone else is admin they can.
	if r := admin.do("DELETE", "/api/me", map[string]string{"password": "password123"}); r.Status != 409 {
		t.Fatalf("last admin delete = %d", r.Status)
	}
	second, s := h.signUp("c@example.com")
	admin.must(200, "PATCH", "/api/admin/users/"+s.ID, map[string]any{"role": "admin"}, nil)
	admin.must(204, "DELETE", "/api/me", map[string]string{"password": "password123"}, nil)
	var users []AdminUserView
	second.must(200, "GET", "/api/admin/users", nil, &users)
	if len(users) != 1 || users[0].ID != s.ID {
		t.Fatalf("users %+v", users)
	}
	if r := h.client().do("DELETE", "/api/me", map[string]string{"password": "password123"}); r.Status != 401 {
		t.Fatalf("anonymous delete = %d", r.Status)
	}
}
