package store_test

import (
	"context"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestSetProjectReposMovesThreadBases: a repository's new start branch reaches the project's threads
// that follow the old one and have no branch there yet; the others keep theirs.
func TestSetProjectReposMovesThreadBases(t *testing.T) {
	ctx := context.Background()
	f := newSSHFixture(t)
	c := gitCred(t, f, f.user, "gitlab.com", "GitLab")
	repo := func(name string) store.GitRepo {
		r, err := f.s.CreateGitRepo(ctx, store.GitRepo{ID: store.NewID("gr"), UserID: f.user, Slug: "gitlab.com/acme/" + name, URL: "https://gitlab.com/acme/" + name + ".git",
			Transport: "https", Host: "gitlab.com", CredentialID: &c.ID, Provider: "gitlab"})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	web, api := repo("web"), repo("api")
	set := func(user, project, webBase string) error {
		_, err := f.s.SetProjectRepos(ctx, user, project, []store.ProjectRepo{{Repo: web.Slug, GitRepoID: &web.ID, BaseBranch: webBase},
			{Repo: api.Slug, GitRepoID: &api.ID, BaseBranch: "main"}})
		return err
	}
	for _, p := range []string{f.project, f.project2} {
		if err := set(f.user, p, "main"); err != nil {
			t.Fatal(err)
		}
	}
	rows := []struct {
		thread, project, repo, base string
		created                     bool
		want                        string
	}{
		{"th_follow", f.project, "gitlab.com/ACME/web", "main", false, "develop"},
		{"th_follow", f.project, api.Slug, "main", false, "main"},
		{"th_cut", f.project, web.Slug, "main", true, "main"},
		{"th_own", f.project, web.Slug, "release", false, "release"},
		{"th_elsewhere", f.project2, web.Slug, "main", false, "main"},
	}
	for i, r := range rows {
		exec(t, f.s, `INSERT INTO at_conversations (id, user_id, project_id, kind, title) VALUES ($1, $2, $3, 'thread', 't') ON CONFLICT DO NOTHING`, r.thread, f.user, r.project)
		exec(t, f.s, `INSERT INTO at_threads (id, user_id, project_id, no, title, branch) VALUES ($1, $2, $3, $4, 't', 'b') ON CONFLICT (id) DO NOTHING`, r.thread, f.user, r.project, i+1)
		exec(t, f.s, `INSERT INTO at_thread_repos (thread_id, repo, base_branch, branch_created) VALUES ($1, $2, $3, $4)`, r.thread, r.repo, r.base, r.created)
	}
	check := func(when string, want func(i int) string) {
		t.Helper()
		for i, r := range rows {
			var base string
			if err := store.QueryRow(ctx, f.s.Pool, `SELECT base_branch FROM at_thread_repos WHERE thread_id = $1 AND repo = $2`, r.thread, r.repo).Scan(&base); err != nil || base != want(i) {
				t.Fatalf("%s: %s in %s starts from %q (%v), want %q", when, r.thread, r.repo, base, err, want(i))
			}
		}
	}
	before := func(i int) string { return rows[i].base }
	if err := set(f.other, f.project, "develop"); err == nil {
		t.Fatal("another user's project changed")
	}
	check("another user", before)
	if err := set(f.user, f.project, ""); err != nil {
		t.Fatal(err)
	}
	check("no base", before)
	if err := set(f.user, f.project, "main"); err != nil {
		t.Fatal(err)
	}
	if err := set(f.user, f.project, "develop"); err != nil {
		t.Fatal(err)
	}
	check("moved", func(i int) string { return rows[i].want })
}
