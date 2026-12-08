package ghops

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestEmployeeScope: employee tokens are limited to the one repository and send no permissions,
// so they carry everything the installation grants (the user's call, 2026-12-08); read stays
// read-only.
func TestEmployeeScope(t *testing.T) {
	r := Repo{Slug: "o/web", conn: store.GitConnection{Kind: "app", Permissions: map[string]string{"checks": "read"}}}
	emp := request(r, ScopeEmployee)
	if len(emp.Repositories) != 1 || emp.Repositories[0] != "web" {
		t.Fatalf("repositories %v", emp.Repositories)
	}
	if emp.Permissions != nil {
		t.Fatalf("employee permissions %v", emp.Permissions)
	}
	if push := request(r, ScopePush); push.Permissions["workflows"] != "write" || push.Permissions["contents"] != "write" {
		t.Fatalf("push %v", push.Permissions)
	}
	if read := request(r, ScopeRead); read.Permissions["contents"] != "read" || read.Permissions["pull_requests"] != "read" {
		t.Fatalf("read %v", read.Permissions)
	}
}
