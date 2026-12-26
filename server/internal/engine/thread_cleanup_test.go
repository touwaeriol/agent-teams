package engine_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// lockWaiting waits until a query of the test database waits for a lock.
func (tm *team) lockWaiting(t *testing.T) {
	t.Helper()
	eventually(t, "a query waits for a lock", func() bool {
		var yes bool
		return store.QueryRow(tm.w.ctx, tm.w.e.Core.Pool, `SELECT count(*) > 0 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&yes) == nil && yes
	})
}

// TestArchiveLocksPullRequestsBeforeTheProject: an archive that waits for a pull request's row (its own or
// a subthread's, being merged) does not hold the project, which the merge's own event needs next.
func TestArchiveLocksPullRequestsBeforeTheProject(t *testing.T) {
	tm, _ := lockTeam(t)
	w, parent, sub := tm.w, tm.thread.ID, tm.subthread(t, "甲").ID
	tm.exec(t, `INSERT INTO at_thread_repos (thread_id, repo, base_branch) VALUES ($1, 'o/r', 'main')`, sub)
	for name, archive := range tm.archiveWays(parent) {
		for _, merging := range []string{parent, sub} {
			tm.exec(t, `UPDATE at_threads SET status = 'review', pr_state = 'accepting', pr_number = 7 WHERE id = $1`, merging)
			tm.exec(t, `UPDATE at_thread_repos SET pr_number = 7, pr_state = 'accepting' WHERE thread_id = $1`, merging)
			got := make(chan error, 1)
			tm.inTx(t, func(tx *core.Tx) error { // delivery.mergeOne
				if err := core.SetThreadRepoPRState(w.ctx, tx, merging, "o/r", "merged"); err != nil {
					return err
				}
				go func() {
					code, raw := archive()
					got <- answered(code, raw, 200)
				}()
				tm.lockWaiting(t)
				if err := tx.Gorm(w.ctx).Exec(`SET LOCAL lock_timeout = '500ms'`).Error; err != nil {
					return err
				}
				if err := tx.EmitThread(w.ctx, merging); err != nil {
					return fmt.Errorf("%s, merging the parent's %v: %w", name, merging == parent, err)
				}
				return nil
			})
			if err := <-got; err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if s := tm.statusOf(t, sub); s != "archived" {
				t.Fatalf("%s left the subthread %s", name, s)
			}
			tm.batch(t, "unarchive", parent, sub)
		}
	}
}

// TestClosedPullRequestWaitsForTheThread: the webhook of a closed PR waits for the thread before it takes
// the PR's row, which the thread's holder (an archive) may go on to change.
func TestClosedPullRequestWaitsForTheThread(t *testing.T) {
	c := newAcceptCase(t, "manual", "review")
	tm := &team{w: c.w, b: c.b}
	got := make(chan error, 1)
	tm.inTx(t, func(tx *core.Tx) error {
		if _, err := core.LockThread(c.w.ctx, tx, c.thread.ID); err != nil {
			return err
		}
		go func() {
			payload, _ := json.Marshal(map[string]any{"action": "closed", "pull_request": map[string]any{"html_url": prURL("o/r", c.pr), "merged": false}})
			got <- c.w.e.Delivery.GitHubEvent(c.w.ctx, "pull_request", payload)
		}()
		tm.lockWaiting(t)
		if err := tx.Gorm(c.w.ctx).Exec(`SET LOCAL lock_timeout = '500ms'`).Error; err != nil {
			return err
		}
		return core.SetThreadPRStates(c.w.ctx, tx, c.thread.ID, "open")
	})
	if err := <-got; err != nil {
		t.Fatal(err)
	}
	if v := c.view(t); v.PRState != "closed" || v.Repos[0].PRState != "closed" {
		t.Fatalf("PR %s, %+v", v.PRState, v.Repos)
	}
}

// TestCleanupOutlivesTheRequest: the client going away right after the commit loses no cleanup.
func TestCleanupOutlivesTheRequest(t *testing.T) {
	tm := startTeam(t)
	var nodeID string
	if err := store.QueryRow(tm.w.ctx, tm.w.e.Core.Pool, `SELECT id FROM at_nodes LIMIT 1`).Scan(&nodeID); err != nil {
		t.Fatal(err)
	}
	tm.exec(t, `INSERT INTO at_thread_nodes (thread_id, node_id, paths) VALUES ($1, $2, '{projects/p/threads/1/x}')
		ON CONFLICT (thread_id, node_id) DO UPDATE SET paths = EXCLUDED.paths, cleaned_at = NULL`, tm.thread.ID, nodeID)
	ctx, cancel := context.WithCancel(tm.w.ctx)
	if err := tm.w.e.Core.InTx(ctx, func(tx *core.Tx) error {
		tx.AfterCommit(func(context.Context) { cancel() })
		_, err := tm.w.e.Orch.Archive(ctx, tx, tm.thread.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "git.cleanup queued", func() bool {
		return tm.count(t, `SELECT count(*) FROM at_node_commands WHERE type = 'git.cleanup' AND meta->>'thread_id' = $1`, tm.thread.ID) > 0
	})
}

// TestBatchDoesNotWaitForGitHub: reopening 50 merged threads and archiving them again answers before a slow
// GitHub deleted their branches; all of them go in the end.
func TestBatchDoesNotWaitForGitHub(t *testing.T) {
	c := newAcceptCase(t, "manual", "review")
	tm := &team{w: c.w, b: c.b, projectID: c.thread.ProjectID}
	const n, latency = 50, 100 * time.Millisecond
	ids := make([]string, n)
	owner := tm.ownerID(t)
	tm.inTx(t, func(tx *core.Tx) error {
		for i := range ids {
			th, err := core.CreateThread(c.w.ctx, tx, core.NewThread{ProjectID: tm.projectID, UserID: owner, Title: fmt.Sprint("慢", i)})
			if err != nil {
				return err
			}
			ids[i] = th.ID
			run, err := core.InsertAgentRun(c.w.ctx, tx, core.NewAgentRun{ThreadID: th.ID, ProjectID: tm.projectID, UserID: owner,
				ParentID: "x", DefKind: core.RunDefRole, DefName: "dev", BranchPrefix: fmt.Sprintf("thread/%d/agent/", th.No)})
			if err != nil {
				return err
			}
			for _, stmt := range []string{
				`UPDATE at_threads SET status = 'done', pr_state = 'merged', pr_number = 9 WHERE id = $1`,
				`UPDATE at_agent_runs SET status = 'completed' WHERE thread_id = $1`,
				`INSERT INTO at_thread_repos (thread_id, repo, base_branch, branch_created, pr_number, pr_state) VALUES ($1, 'o/r', 'main', true, 9, 'merged')`,
			} {
				if _, err := store.Exec(c.w.ctx, tx, stmt, th.ID); err != nil {
					return err
				}
			}
			c.gh.setRef(th.Branch, "sha-m")
			c.gh.setRef(run.Branch, "sha-r")
		}
		return nil
	})
	left := func() (n int) {
		c.set(func(gh *fakeGitHub) {
			for k := range gh.refs {
				if strings.HasPrefix(k, "o/r:thread/") && k != "o/r:"+c.thread.Branch {
					n++
				}
			}
		})
		return n
	}
	if left() != 2*n {
		t.Fatalf("%d branches", left())
	}
	c.setLatency(latency)
	for _, action := range []string{"reopen", "archive"} {
		start := time.Now()
		if r := tm.batch(t, action, ids...); len(r.Done) != n {
			t.Fatalf("%s %+v", action, r)
		}
		took := time.Since(start)
		t.Logf("%s of %d answered in %v with GitHub at %v a request", action, n, took, latency)
		if took > n*latency/2 {
			t.Fatalf("%s took %v", action, took)
		}
	}
	eventually(t, "every branch deleted", func() bool { return left() == 0 })
}

// TestReopenedBranchIsCutAnew: work delivered while the merged branch still waits to be deleted starts from
// the base, not from the merged branch, and the late job leaves it alone.
func TestReopenedBranchIsCutAnew(t *testing.T) {
	c := newAcceptCase(t, "manual", "review")
	tm := &team{w: c.w, b: c.b, projectID: c.thread.ProjectID}
	tm.exec(t, `UPDATE at_threads SET status = 'done', pr_state = 'merged' WHERE id = $1`, c.thread.ID)
	tm.exec(t, `UPDATE at_thread_repos SET pr_state = 'merged' WHERE thread_id = $1`, c.thread.ID)
	tm.exec(t, `CREATE FUNCTION later() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		NEW.state := 'scheduled'; NEW.scheduled_at := now() + interval '1 hour'; RETURN NEW; END $$`)
	tm.exec(t, `CREATE TRIGGER later BEFORE INSERT ON river_job FOR EACH ROW WHEN (NEW.kind = 'merged_branch_delete') EXECUTE FUNCTION later()`)
	tm.batch(t, "reopen", c.thread.ID)
	p, err := c.w.e.Orch.Project(c.w.ctx, tm.projectID)
	if err != nil {
		t.Fatal(err)
	}
	th, err := core.ThreadByID(c.w.ctx, c.w.e.Core.Pool, c.thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.w.e.Orch.EnsureThreadBranch(c.w.ctx, th, c.w.e.Orch.Repos(c.w.ctx, p)[0]); err != nil {
		t.Fatal(err)
	}
	if sha, _ := c.gh.ref(c.thread.Branch); sha != "sha-main" {
		t.Fatalf("the thread branch is at %s", sha)
	}
	tm.exec(t, `UPDATE river_job SET state = 'available', scheduled_at = now() WHERE kind = 'merged_branch_delete'`)
	eventually(t, "the job ran", func() bool {
		return tm.count(t, `SELECT count(*) FROM river_job WHERE kind = 'merged_branch_delete' AND state = 'completed'`) == 1
	})
	if _, ok := c.gh.ref(c.thread.Branch); !ok {
		t.Fatal("the late job deleted the new branch")
	}
}

// TestBatchReportFollowsAnEndedParent: the parent ends while the summary for its lead waits: the
// coordinator gets it.
func TestBatchReportFollowsAnEndedParent(t *testing.T) {
	tm := startTeam(t)
	w := tm.w
	subs := []string{tm.subthread(t, "甲").ID, tm.subthread(t, "乙").ID}
	got := make(chan struct{})
	tm.inTx(t, func(tx *core.Tx) error {
		cur, err := core.LockThread(w.ctx, tx, tm.thread.ID)
		if err != nil {
			return err
		}
		go func() {
			defer close(got)
			_, _ = tm.b.do("POST", "/api/projects/"+tm.projectID+"/threads/batch", map[string]any{"action": "complete", "ids": subs})
		}()
		eventually(t, "the subthreads are done", func() bool { return tm.statusOf(t, subs[0]) == "done" && tm.statusOf(t, subs[1]) == "done" })
		tm.lockWaiting(t)
		return w.e.Orch.SetStatus(w.ctx, tx, cur, "failed", "")
	})
	<-got
	if n := len(tm.told(t, tm.coordinatorConv(t), "[Threads · 2]")); n != 1 {
		t.Fatalf("coordinator told %d times", n)
	}
}
