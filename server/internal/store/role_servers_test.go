package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// projectGrants maps a project's server names to their roles.
func (f *sshFixture) projectGrants(t *testing.T, project string) map[string][]string {
	t.Helper()
	list, err := f.s.ProjectServers(context.Background(), f.user, project)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, ps := range list {
		out[ps.Server.Name] = ps.Roles
	}
	return out
}

func (f *sshFixture) templateRoles(t *testing.T) map[string][]string {
	t.Helper()
	got, err := f.s.ServerTemplateRoles(context.Background(), f.user)
	if err != nil {
		t.Fatal(err)
	}
	for _, roles := range got {
		slices.Sort(roles)
	}
	return got
}

func sameGrants(a, b map[string][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if !slices.Equal(v, b[k]) {
			return false
		}
	}
	return true
}

func TestRoleTemplateServers(t *testing.T) {
	ctx := context.Background()
	f := newSSHFixture(t)
	web := f.server(t, f.user, "web", "web.example.com")
	db := f.server(t, f.user, "db", "db.example.com")
	foreign := f.server(t, f.other, "web", "x.example.com")

	// Templates tick servers; any role may (#125), unknown ones cannot.
	if err := f.s.SetServerTemplateRoles(ctx, f.user, web.ID, []string{"sx-review", "lead"}); err != nil {
		t.Fatalf("tier roles: %v", err)
	}
	if err := f.s.SetServerTemplateRoles(ctx, f.user, web.ID, []string{"sx-dev", "sx-qa", "sx-dev"}); err != nil {
		t.Fatal(err)
	}
	if err := f.s.SetServerTemplateRoles(ctx, f.user, web.ID, []string{"nobody"}); !errors.Is(err, store.ErrRoleNotGrantable) {
		t.Fatalf("tick nobody: %v", err)
	}
	if err := f.s.SetServerTemplateRoles(ctx, f.user, foreign.ID, []string{"sx-dev"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("foreign server: %v", err)
	}
	if got := f.templateRoles(t); !sameGrants(got, map[string][]string{"web": {"sx-dev", "sx-qa"}}) {
		t.Fatalf("template roles %v", got)
	}

	// Applying overwrites: p1's project-only db grant goes (its certificate is revoked), the
	// template's web grant comes (sx-qa too, though read-only in p1's copy).
	if _, err := f.s.SetProjectServers(ctx, f.user, f.project, []store.ProjectServerSetting{{ServerID: db.ID, Roles: []string{"sx-ops"}}}); err != nil {
		t.Fatal(err)
	}
	cert, err := f.s.InsertSSHCert(ctx, store.SSHCert{SessionID: "s_x", OpenGen: 1, NodeID: "n", ProjectID: f.project, Role: "sx-ops",
		PubkeyFP: "SHA256:k", Principals: []string{"db"}, ValidAfter: time.Now(), ValidBefore: time.Now().Add(10 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	ids, revoked, err := f.s.ApplyRoleServersAll(ctx, f.user)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{f.project, f.project2}; len(ids) != 2 || !slices.Contains(ids, want[0]) || !slices.Contains(ids, want[1]) {
		t.Fatalf("projects %v", ids)
	}
	if !slices.Equal(revoked, []int64{cert.Serial}) {
		t.Fatalf("revoked %v", revoked)
	}
	if got := f.projectGrants(t, f.project); !sameGrants(got, map[string][]string{"web": {"sx-dev", "sx-qa"}}) {
		t.Fatalf("p1 %v", got)
	}
	if got := f.projectGrants(t, f.project2); !sameGrants(got, map[string][]string{"web": {"sx-dev", "sx-qa"}}) {
		t.Fatalf("p2 %v", got)
	}
	if got := f.projectGrants(t, f.otherPrj); len(got) != 0 {
		t.Fatalf("other user's project %v", got)
	}

	// A new project takes the templates at creation.
	if err := f.s.SetServerTemplateRoles(ctx, f.user, db.ID, []string{"sx-ops"}); err != nil {
		t.Fatal(err)
	}
	prj, err := f.s.CreateProject(ctx, f.user, store.NewProject{Name: "p3", WorkMode: "worktree"})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.projectGrants(t, prj.ID); !sameGrants(got, map[string][]string{"web": {"sx-dev", "sx-qa"}, "db": {"sx-ops"}}) {
		t.Fatalf("new project %v", got)
	}

	// Renaming a server renames it in the templates; deleting it takes it off them.
	if _, _, err := f.s.UpdateRemoteServer(ctx, f.user, web.ID, store.RemoteServerPatch{Name: new("www")}, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.templateRoles(t); !sameGrants(got, map[string][]string{"www": {"sx-dev", "sx-qa"}, "db": {"sx-ops"}}) {
		t.Fatalf("after rename %v", got)
	}
	if _, err := f.s.DeleteRemoteServer(ctx, f.user, db.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.templateRoles(t); !sameGrants(got, map[string][]string{"www": {"sx-dev", "sx-qa"}}) {
		t.Fatalf("after delete %v", got)
	}
	// Unticking every role clears the server from the templates.
	if err := f.s.SetServerTemplateRoles(ctx, f.user, web.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.templateRoles(t); len(got) != 0 {
		t.Fatalf("after clearing %v", got)
	}
}
