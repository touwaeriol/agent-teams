package ghops

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// relinkEvery bounds the on-demand Relink a node's credential request may trigger per repository:
// a repository no connection can reach must not cost GitHub calls on every git command.
const relinkEvery = time.Minute

var lastRelink sync.Map // "user id|owner/name" → time.Time of the last on-demand Relink

// Relink re-attaches the user's project repositories that lost their GitHub connection (the
// user removed it, e.g. to authorize again, and the foreign key set it to NULL) to one of the
// user's connections that can reach them: App installations first, newest first. Returns how
// many project rows were re-attached. Running sessions pick this up on their next credential
// request: tokens are minted per request from the project's current connection.
func (g *GitHub) Relink(ctx context.Context, userID string) (int64, error) {
	orphans, err := g.Store.OrphanRepos(ctx, userID)
	if err != nil || len(orphans) == 0 {
		return 0, err
	}
	conns, err := g.Store.Connections(ctx, userID)
	if err != nil {
		return 0, err
	}
	sort.SliceStable(conns, func(i, j int) bool {
		if a, b := conns[i].Kind == "app", conns[j].Kind == "app"; a != b {
			return a
		}
		return conns[i].CreatedAt.After(conns[j].CreatedAt)
	})
	var linked int64
	for _, slug := range orphans {
		for _, c := range conns {
			if !g.reaches(ctx, userID, c, slug) {
				continue
			}
			n, err := g.Store.LinkOrphanRepo(ctx, userID, slug, c.ID)
			if err != nil {
				return linked, err
			}
			linked += n
			break
		}
	}
	return linked, nil
}

// RelinkSoon is Relink for a credential request naming slug (owner/name, ".git" allowed): only
// when that repository is one of the user's orphans, at most once per relinkEvery per repository.
func (g *GitHub) RelinkSoon(ctx context.Context, userID, slug string) (int64, error) {
	want := strings.ToLower(strings.TrimSuffix(strings.Trim(slug, "/"), ".git"))
	orphans, err := g.Store.OrphanRepos(ctx, userID)
	if err != nil || !slices.Contains(orphans, want) {
		return 0, err
	}
	key, now := userID+"|"+want, time.Now()
	if t, ok := lastRelink.Load(key); ok && now.Sub(t.(time.Time)) < relinkEvery {
		return 0, nil
	}
	lastRelink.Store(key, now)
	return g.Relink(ctx, userID)
}

// reaches reports whether the connection can read the repository (an installation token cannot
// even be minted for a repository outside the installation).
func (g *GitHub) reaches(ctx context.Context, userID string, c store.GitConnection, slug string) bool {
	r := Repo{Slug: slug, conn: c, project: store.Project{UserID: userID}}
	tok, err := g.Token(ctx, r, ScopeFull)
	if err != nil {
		return false
	}
	_, err = g.Client.Repo(ctx, tok, slug)
	return err == nil
}

// RelinkAll is Relink for every user with an orphaned repository (the git-relink job): a session
// whose workspace lacks the repository never asks for a credential, so nothing else would trigger it.
func (g *GitHub) RelinkAll(ctx context.Context) (string, error) {
	users, err := g.Store.OrphanRepoUsers(ctx)
	if err != nil {
		return "", err
	}
	var linked int64
	for _, u := range users {
		n, err := g.Relink(ctx, u)
		if err != nil {
			return fmt.Sprintf("re-attached %d", linked), err
		}
		linked += n
	}
	if linked == 0 {
		return "", nil
	}
	return fmt.Sprintf("re-attached %d", linked), nil
}
