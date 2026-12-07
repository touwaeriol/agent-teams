package httpapi

import (
	"testing"
)

// TestAccountDeletionRequest: a user asks with their password and may withdraw; /api/me and the
// admin list show the request; an admin rejects it or confirms it through the admin deletion, which
// removes the account with its sessions and node links.
func TestAccountDeletionRequest(t *testing.T) {
	h := newHarness(t)
	admin, me := h.signUp("a@example.com")
	user, u := h.signUp("b@example.com")
	other := h.client()
	other.must(200, "POST", "/auth/login", Credentials{"b@example.com", "password123"}, nil)
	var n createdNode
	user.must(201, "POST", "/api/nodes", map[string]string{"name": "n1"}, &n)
	ask := map[string]string{"password": "password123"}

	if r := user.do("POST", "/api/me/deletion-request", map[string]string{"password": "wrong-password"}); r.Status != 422 {
		t.Fatalf("wrong password = %d", r.Status)
	}
	var view UserView
	user.must(200, "POST", "/api/me/deletion-request", ask, &view)
	if view.DeletionRequestedAt == nil {
		t.Fatal("request not recorded")
	}
	first := *view.DeletionRequestedAt
	user.must(200, "POST", "/api/me/deletion-request", ask, &view)
	if !view.DeletionRequestedAt.Equal(first) {
		t.Fatalf("asking again moved the time: %v -> %v", first, view.DeletionRequestedAt)
	}
	user.must(200, "DELETE", "/api/me/deletion-request", nil, &view)
	if view.DeletionRequestedAt != nil {
		t.Fatal("withdraw kept the request")
	}

	// Rejected by an admin: the user still signs in, without a request.
	user.must(200, "POST", "/api/me/deletion-request", ask, nil)
	if got := requested(t, admin); len(got) != 1 || got[0] != u.ID {
		t.Fatalf("admin sees requests %v", got)
	}
	admin.must(204, "DELETE", "/api/admin/users/"+u.ID+"/deletion-request", nil, nil)
	user.must(200, "GET", "/api/me", nil, &view)
	if view.DeletionRequestedAt != nil {
		t.Fatal("reject kept the request")
	}
	if r := user.do("DELETE", "/api/admin/users/"+me.ID+"/deletion-request", nil); r.Status != 403 {
		t.Fatalf("user rejects = %d", r.Status)
	}

	// Confirmed by an admin: the account goes, every device is signed out, its node dropped.
	user.must(200, "POST", "/api/me/deletion-request", ask, nil)
	admin.must(204, "DELETE", "/api/admin/users/"+u.ID, nil, nil)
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
}

// TestAccountDeletionLastAdmin: the only admin cannot ask (no one would be left to confirm); with
// a second admin they can.
func TestAccountDeletionLastAdmin(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.signUp("a@example.com")
	ask := map[string]string{"password": "password123"}
	if r := admin.do("POST", "/api/me/deletion-request", ask); r.Status != 409 {
		t.Fatalf("last admin request = %d", r.Status)
	}
	_, s := h.signUp("c@example.com")
	admin.must(200, "PATCH", "/api/admin/users/"+s.ID, map[string]any{"role": "admin"}, nil)
	admin.must(200, "POST", "/api/me/deletion-request", ask, nil)
	if r := h.client().do("POST", "/api/me/deletion-request", ask); r.Status != 401 {
		t.Fatalf("anonymous request = %d", r.Status)
	}
}

// requested lists the ids of the accounts with a deletion request, as the admin list shows them.
func requested(t *testing.T, admin *client) []string {
	t.Helper()
	var users []AdminUserView
	admin.must(200, "GET", "/api/admin/users", nil, &users)
	var out []string
	for _, x := range users {
		if x.DeletionRequestedAt != nil {
			out = append(out, x.ID)
		}
	}
	return out
}
