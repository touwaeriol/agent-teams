package engine_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
)

// mergedCase is a done thread whose pull request took in sha-thread, on a GitHub that refuses updates that
// are no fast-forward.
type mergedCase struct {
	*acceptCase
	tm *team
}

func newMergedCase(t *testing.T) *mergedCase {
	c := newAcceptCase(t, "manual", "review")
	m := &mergedCase{acceptCase: c, tm: &team{w: c.w, b: c.b, projectID: c.thread.ProjectID}}
	c.set(func(gh *fakeGitHub) {
		gh.onlyFF = true
		pr := gh.pulls[fmt.Sprintf("o/r#%d", c.pr)]
		pr.merged, pr.mergedHead = true, "sha-thread"
	})
	m.tm.exec(t, `UPDATE at_threads SET status = 'done', pr_state = 'merged' WHERE id = $1`, c.thread.ID)
	m.tm.exec(t, `UPDATE at_thread_repos SET pr_state = 'merged' WHERE thread_id = $1`, c.thread.ID)
	return m
}

// jobLater keeps the job a reopen queues from running for now.
func (m *mergedCase) jobLater(t *testing.T) {
	m.tm.exec(t, `CREATE FUNCTION later() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		NEW.state := 'scheduled'; NEW.scheduled_at := now() + interval '1 hour'; RETURN NEW; END $$`)
	m.tm.exec(t, `CREATE TRIGGER later BEFORE INSERT ON river_job FOR EACH ROW WHEN (NEW.kind LIKE 'merged_branch%') EXECUTE FUNCTION later()`)
}

func (m *mergedCase) jobDone(t *testing.T) bool {
	return m.tm.count(t, `SELECT count(*) FROM river_job WHERE kind LIKE 'merged_branch%' AND state = 'completed'`) > 0
}

func (m *mergedCase) ensure(t *testing.T) error {
	p, err := m.w.e.Orch.Project(m.w.ctx, m.tm.projectID)
	if err != nil {
		return err
	}
	th, err := core.ThreadByID(m.w.ctx, m.w.e.Core.Pool, m.thread.ID)
	if err != nil {
		return err
	}
	return m.w.e.Orch.EnsureThreadBranch(m.w.ctx, th, m.w.e.Orch.Repos(m.w.ctx, p)[0])
}

// work merges a new commit into the thread branch.
func (m *mergedCase) work(t *testing.T) {
	t.Helper()
	at, ok := m.gh.ref(m.thread.Branch)
	if !ok || at == "sha-thread" {
		t.Fatalf("new work would build on %q", at)
	}
	m.gh.commit("sha-new", at)
	m.gh.setRef(m.thread.Branch, "sha-new")
}

// writes reports a request that deletes or moves the thread branch.
func (m *mergedCase) writes(r *http.Request) bool {
	return (r.Method == http.MethodDelete || r.Method == http.MethodPatch) && strings.HasSuffix(r.URL.Path, "/git/refs/heads/"+m.thread.Branch)
}

// TestLateBranchRequestLosesNoWork: GitHub carries out the first request that deletes or moves the merged
// thread branch only after the branch was started again and got new work, which must survive: the request
// of the job a reopen queues, or of another delivery at the same time.
func TestLateBranchRequestLosesNoWork(t *testing.T) {
	for _, from := range []string{"job", "delivery"} {
		t.Run(from, func(t *testing.T) {
			m := newMergedCase(t)
			var held atomic.Bool
			release, late := make(chan struct{}), make(chan error, 1)
			m.set(func(gh *fakeGitHub) {
				gh.intercept = func(_ http.ResponseWriter, r *http.Request) bool {
					if m.writes(r) && held.CompareAndSwap(false, true) {
						<-release
					}
					return false
				}
			})
			if from == "delivery" {
				m.jobLater(t)
			}
			m.tm.batch(t, "reopen", m.thread.ID)
			if from == "delivery" {
				go func() { late <- m.ensure(t) }()
				eventually(t, "the first delivery's request is held", held.Load)
			} else {
				late <- nil
				eventually(t, "the job's request is held, or it sends none", func() bool { return held.Load() || m.jobDone(t) })
				held.Store(true)
			}
			err := m.ensure(t)
			if err == nil {
				m.work(t)
			}
			close(release)
			if err != nil {
				t.Fatal(err)
			}
			if err := <-late; err != nil {
				t.Fatalf("the late delivery: %v", err)
			}
			eventually(t, "the job ran", func() bool { return from == "delivery" || m.jobDone(t) })
			if sha, _ := m.gh.ref(m.thread.Branch); sha != "sha-new" {
				t.Fatalf("the thread branch is at %q: the new work is lost", sha)
			}
		})
	}
}

// TestCommitsAfterTheMergeAreKept: commits pushed to the thread branch after its pull request merged survive
// a reopen, whether the job or a delivery finds them; the lead is told once and open_pr delivers them.
func TestCommitsAfterTheMergeAreKept(t *testing.T) {
	for _, from := range []string{"job", "delivery"} {
		t.Run(from, func(t *testing.T) {
			m := newMergedCase(t)
			lead, _ := expectOpen(t, m.w, m.n, "lead-1")
			m.gh.commit("sha-late", "sha-thread")
			m.gh.setRef(m.thread.Branch, "sha-late")
			if from == "delivery" {
				m.jobLater(t)
			}
			m.tm.batch(t, "reopen", m.thread.ID)
			if from == "delivery" {
				if err := m.ensure(t); err != nil {
					t.Fatal(err)
				}
				m.tm.exec(t, `UPDATE river_job SET state = 'available', scheduled_at = now() WHERE kind LIKE 'merged_branch%'`)
			}
			eventually(t, "the job ran", func() bool { return m.jobDone(t) })
			if sha, _ := m.gh.ref(m.thread.Branch); sha != "sha-late" {
				t.Fatalf("the thread branch is at %q", sha)
			}
			if told := m.tm.told(t, m.thread.ID, "sha-late"); len(told) != 1 || !strings.Contains(told[0], "open_pr") {
				t.Fatalf("lead told %q", told)
			}
			if v := m.view(t); !v.Repos[0].BranchCreated || v.Repos[0].PRNumber != nil {
				t.Fatalf("repos %+v", v.Repos)
			}
			if res := lead.call("open_pr", map[string]any{"title": "补交", "body": "合并后的提交"}); !res.Ok {
				t.Fatalf("open_pr %s", text(res))
			}
			if pr, ok := m.gh.prOf("o/r", m.thread.Branch); !ok || m.view(t).PRNumber == nil || *m.view(t).PRNumber == m.pr {
				t.Fatalf("no second pull request: %+v", pr)
			}
		})
	}
}

// TestWorkMergedElsewhereIsKept: the pull request took all of the thread branch, but into another branch than
// the thread's base now: the work is not in the base, so new work goes on from it instead of from the base.
func TestWorkMergedElsewhereIsKept(t *testing.T) {
	for name, c := range map[string]struct{ into, base string }{
		"merged into another branch": {"release", "main"},
		"base changed afterwards":    {"main", "develop"},
	} {
		for _, from := range []string{"job", "delivery"} {
			t.Run(name+"/"+from, func(t *testing.T) {
				m := newMergedCase(t)
				m.set(func(gh *fakeGitHub) {
					gh.pulls[fmt.Sprintf("o/r#%d", m.pr)].base = c.into
					gh.refs["o/r:"+c.base] = "sha-base"
				})
				m.tm.exec(t, `UPDATE at_thread_repos SET base_branch = $2 WHERE thread_id = $1`, m.thread.ID, c.base)
				if from == "delivery" {
					m.jobLater(t)
				}
				m.tm.batch(t, "reopen", m.thread.ID)
				if from == "delivery" {
					if err := m.ensure(t); err != nil {
						t.Fatal(err)
					}
				} else {
					eventually(t, "the job ran", func() bool { return m.jobDone(t) })
				}
				if sha, _ := m.gh.ref(m.thread.Branch); sha != "sha-thread" {
					t.Fatalf("the thread branch is at %q: its tree lost the work", sha)
				}
				if v := m.view(t); !v.Repos[0].BranchCreated || v.Repos[0].PRNumber != nil || v.Repos[0].BaseBranch != c.base {
					t.Fatalf("repos %+v", v.Repos)
				}
				if told := m.tm.told(t, m.thread.ID, "合并进了 "+c.into+"。"); len(told) != 1 || !strings.Contains(told[0], "基准分支 "+c.base) {
					t.Fatalf("lead told %q", told)
				}
			})
		}
	}
}

// TestWorkMergedElsewhereAndInTheBase: the other branch has reached the base since: new work starts from it.
func TestWorkMergedElsewhereAndInTheBase(t *testing.T) {
	m := newMergedCase(t)
	m.gh.commit("sha-main-2", "sha-main", "sha-thread")
	m.set(func(gh *fakeGitHub) {
		gh.pulls[fmt.Sprintf("o/r#%d", m.pr)].base = "release"
		gh.refs["o/r:main"] = "sha-main-2"
	})
	m.jobLater(t)
	m.tm.batch(t, "reopen", m.thread.ID)
	if err := m.ensure(t); err != nil {
		t.Fatal(err)
	}
	if sha, _ := m.gh.ref(m.thread.Branch); sha != "sha-main-2" {
		t.Fatalf("the thread branch is at %q", sha)
	}
}

// TestAbsorbedBranchIsStartedAgain: finish forgets a branch whose work reached the base without a pull request
// of its own and sends GitHub nothing about it, which could come late; new work starts from the base.
func TestAbsorbedBranchIsStartedAgain(t *testing.T) {
	m := newMergedCase(t)
	m.tm.exec(t, `UPDATE at_threads SET status = 'running', pr_state = '', pr_number = NULL WHERE id = $1`, m.thread.ID)
	m.tm.exec(t, `UPDATE at_thread_repos SET pr_state = '', pr_number = NULL, pr_url = NULL WHERE thread_id = $1`, m.thread.ID)
	var writes atomic.Int32
	m.set(func(gh *fakeGitHub) {
		clear(gh.pulls)
		same := []map[string]string{{"filename": "a.go", "status": "modified", "sha": "blob-a"}}
		gh.changed["o/r:"+m.thread.Branch], gh.changed["o/r:sha-thread"] = same, same
		gh.blobs["o/r:main:a.go"] = "blob-a"
		gh.intercept = func(_ http.ResponseWriter, r *http.Request) bool {
			if m.writes(r) {
				writes.Add(1)
			}
			return false
		}
	})
	if left, err := m.w.e.Delivery.ForgetAbsorbed(m.w.ctx, m.thread.ID); err != nil || len(left) != 0 {
		t.Fatalf("left %v %v", left, err)
	}
	if m.view(t).Repos[0].BranchCreated || writes.Load() != 0 {
		t.Fatalf("%d requests changed the branch, repos %+v", writes.Load(), m.view(t).Repos)
	}
	if err := m.ensure(t); err != nil {
		t.Fatal(err)
	}
	sha, _ := m.gh.ref(m.thread.Branch)
	if m.gh.treeOf(sha) != "tree-sha-main" || !m.gh.isAncestor("sha-thread", sha) {
		t.Fatalf("the thread branch at %q does not start again from main", sha)
	}
	m.work(t)
}

// TestMergedBranchIsNotBuiltOn: while GitHub fails to read or change the merged thread branch, a delivery
// fails instead of building on it; the next one starts from the base.
func TestMergedBranchIsNotBuiltOn(t *testing.T) {
	m := newMergedCase(t)
	m.jobLater(t)
	m.tm.batch(t, "reopen", m.thread.ID)
	for what, down := range map[string]func(*http.Request) bool{
		"change": m.writes,
		"read":   func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/git/ref/heads/"+m.thread.Branch) },
	} {
		m.set(func(gh *fakeGitHub) { gh.intercept = failing(down) })
		if err := m.ensure(t); ghops.Status(err) != 502 {
			t.Fatalf("%s: %v", what, err)
		}
		if m.view(t).Repos[0].BranchCreated {
			t.Fatalf("%s: the merged branch is the thread's again", what)
		}
	}
	m.set(func(gh *fakeGitHub) { gh.intercept = nil })
	if err := m.ensure(t); err != nil {
		t.Fatal(err)
	}
	m.work(t)
}

// failing answers 502 to the requests down picks.
func failing(down func(*http.Request) bool) func(http.ResponseWriter, *http.Request) bool {
	return func(w http.ResponseWriter, r *http.Request) bool {
		if !down(r) {
			return false
		}
		write(w, 502, map[string]string{"message": "Bad gateway"})
		return true
	}
}

// runBranches gives the case's thread n finished runs, each with a branch.
func (m *mergedCase) runBranches(t *testing.T, n int) []string {
	t.Helper()
	var out []string
	m.tm.inTx(t, func(tx *core.Tx) error {
		for range n {
			run, err := core.InsertAgentRun(m.w.ctx, tx, core.NewAgentRun{ThreadID: m.thread.ID, ProjectID: m.tm.projectID, UserID: m.tm.ownerID(t),
				ParentID: "x", DefKind: core.RunDefRole, DefName: "dev", BranchPrefix: m.thread.Branch + "/agent/"})
			if err != nil {
				return err
			}
			out = append(out, run.Branch)
			m.gh.setRef(run.Branch, "sha-r")
		}
		return nil
	})
	m.tm.exec(t, `UPDATE at_agent_runs SET status = 'completed' WHERE thread_id = $1`, m.thread.ID)
	return out
}

func (m *mergedCase) branchesLeft(names []string) (n int) {
	for _, b := range names {
		if _, ok := m.gh.ref(b); ok {
			n++
		}
	}
	return n
}

// cleanUp queues the cleanup of an ended thread.
func (m *mergedCase) cleanUp(t *testing.T) {
	t.Helper()
	m.tm.inTx(t, func(tx *core.Tx) error { return m.w.e.Delivery.ThreadEnded(m.w.ctx, tx, m.thread.ID) })
}

func (m *mergedCase) cleaned(t *testing.T, kind string) bool {
	return m.tm.count(t, `SELECT count(*) FROM river_job WHERE kind = $1 AND state = 'completed'`, kind) == 1
}

// usedNode records a checkout of the thread on the case's node; cleanups counts the commands to clean it.
func (m *mergedCase) usedNode(t *testing.T) {
	m.tm.exec(t, `INSERT INTO at_thread_nodes (thread_id, node_id, paths) SELECT $1, id, '{projects/p/threads/1/x}' FROM at_nodes LIMIT 1
		ON CONFLICT (thread_id, node_id) DO UPDATE SET paths = EXCLUDED.paths, cleaned_at = NULL`, m.thread.ID)
}

func (m *mergedCase) cleanups(t *testing.T) int {
	return m.tm.count(t, `SELECT count(*) FROM at_node_commands WHERE type = 'git.cleanup' AND meta->>'thread_id' = $1`, m.thread.ID)
}

// TestBranchDeletionIsRetried: a branch GitHub fails to delete is deleted by a later attempt, the others by
// the first.
func TestBranchDeletionIsRetried(t *testing.T) {
	m := newMergedCase(t)
	names := m.runBranches(t, 3)
	var failed atomic.Int32
	m.set(func(gh *fakeGitHub) {
		gh.intercept = failing(func(r *http.Request) bool {
			return r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, names[0]) && failed.Add(1) == 1
		})
	})
	m.cleanUp(t)
	eventually(t, "every branch deleted", func() bool { return m.branchesLeft(names) == 0 })
	eventually(t, "the job completed", func() bool { return m.cleaned(t, "thread_branches_delete") })
	if failed.Load() != 2 {
		t.Fatalf("%d attempts", failed.Load())
	}
}

// TestCleanupSkipsAThreadGoingAgain: a thread that is going again when its cleanup runs keeps its
// checkouts and branches.
func TestCleanupSkipsAThreadGoingAgain(t *testing.T) {
	m := newMergedCase(t)
	names := m.runBranches(t, 2)
	m.usedNode(t)
	m.tm.exec(t, `UPDATE at_threads SET status = 'running' WHERE id = $1`, m.thread.ID)
	m.cleanUp(t)
	eventually(t, "both jobs ran", func() bool { return m.cleaned(t, "thread_branches_delete") && m.cleaned(t, "thread_checkouts_clean") })
	if left, sent := m.branchesLeft(names), m.cleanups(t); left != 2 || sent != 0 {
		t.Fatalf("%d of 2 branches left, %d git.cleanup", left, sent)
	}
}

// TestCleanupStopsWhenTheThreadGoesOn: the thread goes on while its cleanup runs: no git.cleanup is queued
// after that, and no further branch is deleted.
func TestCleanupStopsWhenTheThreadGoesOn(t *testing.T) {
	const goOn = `UPDATE at_threads SET status = 'running' WHERE id = $1`
	t.Run("checkouts", func(t *testing.T) {
		m := newMergedCase(t)
		m.usedNode(t)
		m.tm.inTx(t, func(tx *core.Tx) error {
			if _, err := core.LockThread(m.w.ctx, tx, m.thread.ID); err != nil {
				return err
			}
			m.cleanUp(t)
			m.tm.lockWaiting(t)
			return tx.Gorm(m.w.ctx).Exec(strings.Replace(goOn, "$1", "?", 1), m.thread.ID).Error
		})
		eventually(t, "the job ran", func() bool { return m.cleaned(t, "thread_checkouts_clean") })
		if n := m.cleanups(t); n != 0 {
			t.Fatalf("%d git.cleanup", n)
		}
	})
	t.Run("branches", func(t *testing.T) {
		m := newMergedCase(t)
		names := m.runBranches(t, 3)
		var once atomic.Bool
		m.set(func(gh *fakeGitHub) {
			gh.intercept = func(_ http.ResponseWriter, r *http.Request) bool {
				if r.Method == http.MethodDelete && once.CompareAndSwap(false, true) {
					m.tm.exec(t, goOn, m.thread.ID)
				}
				return false
			}
		})
		m.cleanUp(t)
		eventually(t, "the job ran", func() bool { return m.cleaned(t, "thread_branches_delete") })
		if n := m.branchesLeft(names); n != 2 {
			t.Fatalf("%d of 3 branches left", n)
		}
	})
}

// TestDeleteLocksBeforeTheProject: deleting a thread that waits for its pull request's row (being merged) or
// for a subthread (which it frees) does not hold the project, which their holder's own event needs next.
func TestDeleteLocksBeforeTheProject(t *testing.T) {
	for _, held := range []string{"pull request", "subthread"} {
		t.Run(held, func(t *testing.T) {
			tm, _ := lockTeam(t)
			ctx, id, sub := tm.w.ctx, tm.thread.ID, tm.subthread(t, "甲").ID
			tm.exec(t, `UPDATE at_thread_repos SET pr_number = 7, pr_state = 'accepting' WHERE thread_id = $1`, id)
			got := make(chan error, 1)
			tm.inTx(t, func(tx *core.Tx) error {
				var err error
				if held == "subthread" {
					_, err = core.LockThread(ctx, tx, sub)
				} else {
					err = core.SetThreadRepoPRState(ctx, tx, id, "o/r", "merged")
				}
				if err != nil {
					return err
				}
				go func() {
					code, raw := tm.b.do("DELETE", "/api/threads/"+id, nil)
					got <- answered(code, raw, 204)
				}()
				tm.lockWaiting(t)
				if err := tx.Gorm(ctx).Exec(`SET LOCAL lock_timeout = '500ms'`).Error; err != nil {
					return err
				}
				return tx.EmitThread(ctx, sub)
			})
			if err := <-got; err != nil {
				t.Fatal(err)
			}
			if n := tm.count(t, `SELECT count(*) FROM at_threads WHERE id = $1`, id); n != 0 {
				t.Fatal("the thread is still there")
			}
		})
	}
}

// TestDeleteLetsASubthreadGoOn: a transaction that holds the project (a session being opened) adds a row of a
// subthread while its parent's delete waits for the project: no deadlock.
func TestDeleteLetsASubthreadGoOn(t *testing.T) {
	tm, _ := lockTeam(t)
	ctx, id, sub := tm.w.ctx, tm.thread.ID, tm.subthread(t, "甲")
	got := make(chan error, 1)
	tm.inTx(t, func(tx *core.Tx) error {
		if err := core.LockProject(ctx, tx, tm.projectID); err != nil {
			return err
		}
		go func() {
			code, raw := tm.b.do("DELETE", "/api/threads/"+id, nil)
			got <- answered(code, raw, 204)
		}()
		tm.lockWaiting(t)
		_, err := core.InsertAgentRun(ctx, tx, core.NewAgentRun{ThreadID: sub.ID, ProjectID: tm.projectID, UserID: tm.ownerID(t),
			ParentID: "x", DefKind: core.RunDefRole, DefName: "dev", BranchPrefix: sub.Branch + "/agent/"})
		return err
	})
	if err := <-got; err != nil {
		t.Fatal(err)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_threads WHERE id = $1 AND parent_id IS NULL`, sub.ID); n != 1 {
		t.Fatal("the subthread is not freed")
	}
}
