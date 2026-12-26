package engine_test

import (
	"encoding/json"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

// holdMergeJob takes the merge-queue job's lock until the test ends: a background run beside
// the Tick a test calls itself would settle the same merge twice (in production the lock keeps
// two runs apart).
func holdMergeJob(t *testing.T, w *world) {
	t.Helper()
	conn, err := w.e.Core.Pool.SQL().Conn(w.ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := conn.ExecContext(w.ctx, `SELECT pg_advisory_lock(hashtext('agent-teams:job:merge-queue'))`); err != nil {
		t.Fatal(err)
	}
}

// branchMergeCase is a thread over o/r and o/web whose lead merges feature/x (pushed to both).
type branchMergeCase struct {
	w        *world
	gh       *fakeGitHub
	b        *browser
	lead     *fakeAgent
	leadOpen protocol.SessionOpen
	thread   core.ThreadView
}

func newBranchMergeCase(t *testing.T, delivery map[string]any) *branchMergeCase {
	t.Helper()
	gh, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	b := w.signUp("merge-branch@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	b.must(200, "GET", "/api/roles", nil, nil)
	var conn struct{ ID string }
	b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "shop", "delivery": delivery,
		"repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}, {"repo": "o/web", "git_connection_id": conn.ID}}}, &project)
	n := w.connect(node.Token, nodetest.Options{})
	c := &branchMergeCase{w: w, gh: gh, b: b}
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Cart", "brief": "购物车"}, &c.thread)
	c.lead, c.leadOpen = expectOpen(t, w, n, "lead-1")
	prepares(t, w, n, 2)
	gh.setRefIn("o/r", "feature/x", "sha-x-r")
	gh.setRefIn("o/web", "feature/x", "sha-x-web")
	return c
}

// runBranch is a run's branch, pushed to both repositories by runBranch().
const runBranch = "thread/1/agent/a1"

func (c *branchMergeCase) runBranch() {
	c.gh.setRefIn("o/r", runBranch, "sha-x-r")
	c.gh.setRefIn("o/web", runBranch, "sha-x-web")
}

func sendText(s protocol.SessionSend) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func mergeResult(t *testing.T, res protocol.ToolResult) protocol.MergeBranchResult {
	t.Helper()
	var out protocol.MergeBranchResult
	if res.Structured == nil || json.Unmarshal(*res.Structured, &out) != nil {
		t.Fatalf("merge_branch result %+v", res)
	}
	return out
}

// newTickedMergeCase is newBranchMergeCase for a test that calls Tick itself.
func newTickedMergeCase(t *testing.T, delivery map[string]any) *branchMergeCase {
	t.Helper()
	c := newBranchMergeCase(t, delivery)
	holdMergeJob(t, c.w)
	return c
}

// mergeRows reads merge_branch's at_merge_queue rows of a handle: repo → status.
func (c *branchMergeCase) mergeRows(t *testing.T, handle string) map[string]string {
	t.Helper()
	var rows []struct{ Repo, Status string }
	if err := c.w.e.Core.Pool.Gorm(c.w.ctx).Table("at_merge_queue").Select("repo, status").
		Where("thread_id = ? AND handle = ?", c.thread.ID, handle).Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range rows {
		out[r.Repo] = r.Status
	}
	return out
}

func (c *branchMergeCase) noTrials(t *testing.T) {
	t.Helper()
	for _, repo := range []string{"o/r", "o/web"} {
		if sha, ok := c.gh.refIn(repo, "mq/1/mg1"); ok {
			t.Fatalf("trial branch left in %s: %s", repo, sha)
		}
	}
}

// TestMergeBranchConflictMovesNothing: without a blocking CI gate merge_branch merges at once; a
// conflict in one repository leaves every target where it was (the other repository's trial
// merge is not promoted) and names the repository and a hint; once it is solved both merge.
func TestMergeBranchConflictMovesNothing(t *testing.T) {
	c := newBranchMergeCase(t, map[string]any{"gates": map[string]any{"merge_queue": false}})
	c.gh.setConflict("o/web", "feature/x", true)
	res := c.lead.call("merge_branch", map[string]any{"source": "feature/x"})
	out := mergeResult(t, res)
	if res.Ok || out.Status != protocol.MergeBranchResultStatusConflict || out.Repo == nil || *out.Repo != "o/web" || out.Hint == nil ||
		!strings.HasPrefix(*out.Hint, "什么都没有合并。") {
		t.Fatalf("conflict result ok=%v %+v", res.Ok, out)
	}
	if sha, _ := c.gh.refIn("o/r", c.thread.Branch); sha != "sha-main" {
		t.Fatalf("o/r thread branch moved on a conflict in o/web: %q", sha)
	}
	c.noTrials(t)
	if rows := c.mergeRows(t, "mg1"); rows["o/r"] != "conflict" || rows["o/web"] != "conflict" {
		t.Fatalf("mg1 rows %v", rows)
	}

	c.gh.setConflict("o/web", "feature/x", false)
	res = c.lead.call("merge_branch", map[string]any{"source": "feature/x"})
	out = mergeResult(t, res)
	if !res.Ok || out.Status != protocol.MergeBranchResultStatusMerged || len(out.Repos) != 2 {
		t.Fatalf("merge result ok=%v %+v", res.Ok, out)
	}
	for repo, base := range map[string]string{"o/r": "sha-main", "o/web": "sha-web-main"} {
		if sha, _ := c.gh.refIn(repo, c.thread.Branch); sha == base || sha != out.Repos[repo] {
			t.Fatalf("%s thread branch %q, result %v", repo, sha, out.Repos)
		}
	}
	if rows := c.mergeRows(t, "mg2"); rows["o/r"] != "merged" || rows["o/web"] != "merged" {
		t.Fatalf("mg2 rows %v", rows)
	}
	if res := c.lead.call("merge_branch", map[string]any{"source": "feature/x", "into": "main"}); res.Ok {
		t.Fatal("merge_branch merged into the base branch")
	}
}

// TestMergeBranchCIGate: with the CI gate merge_branch answers ci_running at once; the merge loop
// fast-forwards every repository once all trial heads are green and tells the lead
// "[Merge mg1 · merged]"; a red check leaves the targets alone and reports ci_failed.
func TestMergeBranchCIGate(t *testing.T) {
	t.Run("green", func(t *testing.T) {
		c := newTickedMergeCase(t, map[string]any{"ci": map[string]any{"mode": "checks"}})
		out := mergeResult(t, c.lead.mustCall("merge_branch", map[string]any{"source": "feature/x"}))
		if out.Status != protocol.MergeBranchResultStatusCiRunning || out.MergeID == nil || *out.MergeID != "mg1" {
			t.Fatalf("gated result %+v", out)
		}
		c.w.e.Delivery.Tick(c.w.ctx)
		c.lead.expectSend("[Merge mg1 · merged]")
		for repo, base := range map[string]string{"o/r": "sha-main", "o/web": "sha-web-main"} {
			if sha, _ := c.gh.refIn(repo, c.thread.Branch); sha == base || !strings.HasPrefix(sha, "sha-merge-") {
				t.Fatalf("%s thread branch %q after green CI", repo, sha)
			}
		}
		c.noTrials(t)
		if rows := c.mergeRows(t, "mg1"); rows["o/r"] != "merged" || rows["o/web"] != "merged" {
			t.Fatalf("rows %v", rows)
		}
	})
	t.Run("red", func(t *testing.T) {
		c := newTickedMergeCase(t, map[string]any{"ci": map[string]any{"mode": "checks"}})
		c.gh.mu.Lock()
		c.gh.anyChecks = []map[string]any{{"name": "verify", "status": "completed", "conclusion": "failure", "html_url": "https://ci/2"}}
		c.gh.mu.Unlock()
		out := mergeResult(t, c.lead.mustCall("merge_branch", map[string]any{"source": "feature/x"}))
		if out.Status != protocol.MergeBranchResultStatusCiRunning {
			t.Fatalf("gated result %+v", out)
		}
		c.w.e.Delivery.Tick(c.w.ctx)
		c.lead.expectSend("[Merge mg1 · ci_failed]")
		if sha, _ := c.gh.refIn("o/r", c.thread.Branch); sha != "sha-main" {
			t.Fatalf("o/r thread branch moved after red CI: %q", sha)
		}
		c.noTrials(t)
		if rows := c.mergeRows(t, "mg1"); rows["o/r"] != "ci_failed" || rows["o/web"] != "ci_failed" {
			t.Fatalf("rows %v", rows)
		}
	})
}

// TestMergeBranchTargetMoved: another merge fast-forwards the thread branch between this one's
// trial merge and its promotion (GitHub answers 422); merge_branch trial-merges again on the new
// head and merges, without the lead calling it again; with the CI gate the new trial waits for
// CI anew first. The lead hears every repository merged and the run's branch goes in all of them,
// also in those fast-forwarded before the retrial.
func TestMergeBranchTargetMoved(t *testing.T) {
	for _, tc := range []struct {
		name     string
		delivery map[string]any
		repo     string // the repository whose thread branch another merge moves
	}{
		{"at once", map[string]any{"ci": map[string]any{"mode": "off"}}, "o/r"},
		{"at once, second repo", map[string]any{"ci": map[string]any{"mode": "off"}}, "o/web"},
		{"ci gate", map[string]any{"ci": map[string]any{"mode": "checks"}}, "o/r"},
		// o/r is fast-forwarded before o/web races: only o/web is trial-merged and waits again.
		{"ci gate, second repo", map[string]any{"ci": map[string]any{"mode": "checks"}}, "o/web"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newTickedMergeCase(t, tc.delivery)
			c.runBranch()
			c.gh.mu.Lock()
			c.gh.raceOnUpdate = map[string]string{tc.repo + ":" + c.thread.Branch: "sha-other"}
			c.gh.parents["sha-other"] = []string{map[string]string{"o/r": "sha-main", "o/web": "sha-web-main"}[tc.repo]}
			c.gh.mu.Unlock()
			out := mergeResult(t, c.lead.mustCall("merge_branch", map[string]any{"source": runBranch}))
			if tc.delivery["ci"].(map[string]any)["mode"] == "checks" {
				if out.Status != protocol.MergeBranchResultStatusCiRunning {
					t.Fatalf("gated result %+v", out)
				}
				c.w.e.Delivery.Tick(c.w.ctx) // the target races: trial-merged again, back to CI
				if tc.repo == "o/web" {
					// o/r is merged already; a later merge moves it on, which this one must leave alone.
					r, _ := c.gh.refIn("o/r", c.thread.Branch)
					c.gh.mu.Lock()
					c.gh.parents["sha-r-later"] = []string{r}
					c.gh.mu.Unlock()
					c.gh.setRefIn("o/r", c.thread.Branch, "sha-r-later")
				}
				c.w.e.Delivery.Tick(c.w.ctx)
				note := sendText(c.lead.expectSend("[Merge mg1 · merged]"))
				if !strings.Contains(note, "o/r ") || !strings.Contains(note, "o/web ") {
					t.Fatalf("merged note does not name both repositories: %s", note)
				}
				if r, _ := c.gh.refIn("o/r", c.thread.Branch); tc.repo == "o/web" && r != "sha-r-later" {
					t.Fatalf("o/r thread branch %q: the merged repository was moved again", r)
				}
			} else if out.Status != protocol.MergeBranchResultStatusMerged || len(out.Repos) != 2 {
				t.Fatalf("result %+v", out)
			}
			for _, repo := range []string{"o/r", "o/web"} {
				if sha, ok := c.gh.refIn(repo, runBranch); ok {
					t.Fatalf("run branch left in %s: %s", repo, sha)
				}
			}
			sha, _ := c.gh.refIn(tc.repo, c.thread.Branch)
			if sha == "sha-other" || !c.gh.isAncestor("sha-other", sha) {
				t.Fatalf("%s thread branch %q does not build on the other merge", tc.repo, sha)
			}
			if rows := c.mergeRows(t, "mg1"); rows["o/r"] != "merged" || rows["o/web"] != "merged" {
				t.Fatalf("rows %v", rows)
			}
		})
	}
}

// TestMergeBranchRetryOutcome: with the CI gate o/r is fast-forwarded and o/web, whose target moved,
// is trial-merged again. A red check on the new trial reports o/r as merged and o/web as not; a
// target that holds feature/x already leaves nothing to wait for, and the lead still hears
// "[Merge mg1 · merged]", once. A conflict on the retrial says o/r is in, at once or behind CI.
func TestMergeBranchRetryOutcome(t *testing.T) {
	moves := func(c *branchMergeCase, parent string, conflict bool) {
		c.gh.mu.Lock()
		defer c.gh.mu.Unlock()
		c.gh.raceOnUpdate = map[string]string{"o/web:" + c.thread.Branch: "sha-other"}
		c.gh.parents["sha-other"] = []string{parent}
		c.gh.upToDate = true
		if conflict {
			c.gh.conflictOnRace = "o/web:feature/x"
		}
	}
	race := func(c *branchMergeCase, parent string, conflict bool) {
		moves(c, parent, conflict)
		out := mergeResult(c.w.t, c.lead.mustCall("merge_branch", map[string]any{"source": "feature/x"}))
		if out.Status != protocol.MergeBranchResultStatusCiRunning {
			c.w.t.Fatalf("gated result %+v", out)
		}
	}
	mergedOR := func(t *testing.T, text string) {
		t.Helper()
		if !strings.Contains(text, "已经合并的仓库保留：o/r ") || strings.Contains(text, "什么都没有合并") {
			t.Fatalf("note does not say o/r is in: %s", text)
		}
	}
	t.Run("red after retrial", func(t *testing.T) {
		c := newTickedMergeCase(t, map[string]any{"ci": map[string]any{"mode": "checks"}})
		race(c, "sha-web-main", false)
		c.w.e.Delivery.Tick(c.w.ctx) // o/r merged, o/web trial-merged again
		c.gh.mu.Lock()
		c.gh.anyChecks = []map[string]any{{"name": "verify", "status": "completed", "conclusion": "failure", "html_url": "https://ci/3"}}
		c.gh.mu.Unlock()
		c.w.e.Delivery.Tick(c.w.ctx)
		mergedOR(t, sendText(c.lead.expectSend("[Merge mg1 · ci_failed]")))
		if rows := c.mergeRows(t, "mg1"); rows["o/r"] != "merged" || rows["o/web"] != "ci_failed" {
			t.Fatalf("rows %v", rows)
		}
	})
	t.Run("nothing left", func(t *testing.T) {
		c := newTickedMergeCase(t, map[string]any{"ci": map[string]any{"mode": "checks"}})
		race(c, "sha-x-web", false) // the other merge brought feature/x into o/web already
		c.w.e.Delivery.Tick(c.w.ctx)
		note := sendText(c.lead.expectSend("[Merge mg1 · merged]"))
		if !strings.Contains(note, "o/r ") || !strings.Contains(note, "o/web sha-oth") {
			t.Fatalf("merged note: %s", note)
		}
		if rows := c.mergeRows(t, "mg1"); rows["o/r"] != "merged" || rows["o/web"] != "merged" {
			t.Fatalf("rows %v", rows)
		}
		c.w.e.Delivery.Tick(c.w.ctx)
		var notes int
		if err := c.w.e.Core.Pool.Gorm(c.w.ctx).Raw(`SELECT count(*) FROM at_messages WHERE meta->>'merge_id' = 'mg1'`).Scan(&notes).Error; err != nil || notes != 1 {
			t.Fatalf("merge notes %d (%v)", notes, err)
		}
	})
	t.Run("conflict after retrial", func(t *testing.T) {
		c := newTickedMergeCase(t, map[string]any{"ci": map[string]any{"mode": "checks"}})
		race(c, "sha-web-main", true)
		c.w.e.Delivery.Tick(c.w.ctx)
		mergedOR(t, sendText(c.lead.expectSend("[Merge mg1 · conflict]")))
		if rows := c.mergeRows(t, "mg1"); rows["o/r"] != "merged" || rows["o/web"] != "conflict" {
			t.Fatalf("rows %v", rows)
		}
	})
	t.Run("conflict after retrial at once", func(t *testing.T) {
		c := newTickedMergeCase(t, map[string]any{"ci": map[string]any{"mode": "off"}})
		moves(c, "sha-web-main", true)
		out := mergeResult(t, c.lead.call("merge_branch", map[string]any{"source": "feature/x"}))
		if out.Status != protocol.MergeBranchResultStatusConflict || out.Hint == nil || out.Repos["o/r"] == "" {
			t.Fatalf("result %+v", out)
		}
		mergedOR(t, *out.Hint)
	})
}
