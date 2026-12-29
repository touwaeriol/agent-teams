package delivery

import (
	"context"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

const (
	defaultChecksTimeout = 5 * time.Second // the page waits for it
	defaultChecksTTL     = 15 * time.Second
)

// checksCache keeps what PRChecks read for a moment, and one read at a time for each thread.
type checksCache struct {
	flight singleflight.Group
	mu     sync.Mutex
	items  map[string]checksEntry // by thread id
}

type checksEntry struct {
	checks  []core.CheckView
	expires time.Time
}

func (c *checksCache) get(id string, now time.Time) ([]core.CheckView, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	it, ok := c.items[id]
	return it.checks, ok && now.Before(it.expires)
}

// put stores an answer and drops those that expired.
func (c *checksCache) put(id string, checks []core.CheckView, now time.Time, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = map[string]checksEntry{}
	}
	for k, it := range c.items {
		if !now.Before(it.expires) {
			delete(c.items, k)
		}
	}
	c.items[id] = checksEntry{checks: checks, expires: now.Add(ttl)}
}

// PRChecks reads the GitHub checks of the thread's pull requests, for the page: nothing else in the platform
// looks at them. An answer serves for ChecksTTL, and requests at the same time share one read. What cannot be
// read, or not within ChecksTimeout, is left out.
func (e *Engine) PRChecks(ctx context.Context, t core.Thread) []core.CheckView {
	if checks, ok := e.checks.get(t.ID, e.now()); ok {
		return checks
	}
	v, _, _ := e.checks.flight.Do(t.ID, func() (any, error) {
		// Shared: one page going away does not end the read for the others.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), e.ChecksTimeout)
		defer cancel()
		checks := e.readChecks(ctx, t)
		e.checks.put(t.ID, checks, e.now(), e.ChecksTTL)
		return checks, nil
	})
	return v.([]core.CheckView)
}

func (e *Engine) readChecks(ctx context.Context, t core.Thread) []core.CheckView {
	out := []core.CheckView{}
	rows, err := core.ThreadRepos(ctx, e.core.Pool, t.ID)
	if err != nil {
		e.log.Warn("pr checks", "thread_id", t.ID, "err", err)
	}
	for _, tr := range rows {
		if tr.PRNumber == nil {
			continue
		}
		checks, err := e.checksOf(ctx, t, tr)
		if err != nil {
			e.log.Warn("pr checks", "thread_id", t.ID, "repo", tr.Repo, "err", err)
		}
		out = append(out, checks...)
	}
	return out
}

func (e *Engine) checksOf(ctx context.Context, t core.Thread, tr core.ThreadRepo) ([]core.CheckView, error) {
	repo, err := e.repoIn(ctx, t.ProjectID, tr.Repo)
	if err != nil {
		return nil, err
	}
	pr, err := e.gh.GetPR(ctx, repo, *tr.PRNumber)
	if err != nil {
		return nil, err
	}
	return e.gh.CheckRuns(ctx, repo, pr.Head.SHA)
}
