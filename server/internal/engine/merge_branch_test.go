package engine_test

import (
	"encoding/json"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

// branchMergeCase is a thread over o/r and o/web whose lead merges feature/x (pushed to both).
type branchMergeCase struct {
	w      *world
	gh     *fakeGitHub
	b      *browser
	lead   *fakeAgent
	n      *nodetest.Node
	thread core.ThreadView
}

func newBranchMergeCase(t *testing.T) *branchMergeCase {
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
	b.must(201, "POST", "/api/projects", map[string]any{"name": "shop",
		"repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}, {"repo": "o/web", "git_connection_id": conn.ID}}}, &project)
	n := w.connect(node.Token, nodetest.Options{})
	c := &branchMergeCase{w: w, gh: gh, b: b}
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Cart", "brief": "购物车"}, &c.thread)
	c.lead, _ = expectOpen(t, w, n, "lead-1")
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

func mergeResult(t *testing.T, res protocol.ToolResult) protocol.MergeBranchResult {
	t.Helper()
	var out protocol.MergeBranchResult
	if res.Structured == nil || json.Unmarshal(*res.Structured, &out) != nil {
		t.Fatalf("merge_branch result %+v", res)
	}
	return out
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

// TestMergeBranchConflictMovesNothing: a
// conflict in one repository leaves every target where it was (the other repository's trial
// merge is not promoted) and names the repository and a hint; once it is solved both merge.
func TestMergeBranchConflictMovesNothing(t *testing.T) {
	c := newBranchMergeCase(t)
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

// TestMergeBranchTargetMoved: another merge fast-forwards the thread branch between this one's
// trial merge and its promotion (GitHub answers 422); merge_branch trial-merges again on the new
// head and merges, without the lead calling it again. The run's branch goes in every repository,
// also in those fast-forwarded before the retrial.
func TestMergeBranchTargetMoved(t *testing.T) {
	for _, moved := range []string{"o/r", "o/web"} {
		t.Run(moved, func(t *testing.T) {
			c := newBranchMergeCase(t)
			c.runBranch()
			c.gh.mu.Lock()
			c.gh.raceOnUpdate = map[string]string{moved + ":" + c.thread.Branch: "sha-other"}
			c.gh.parents["sha-other"] = []string{map[string]string{"o/r": "sha-main", "o/web": "sha-web-main"}[moved]}
			c.gh.mu.Unlock()
			out := mergeResult(t, c.lead.mustCall("merge_branch", map[string]any{"source": runBranch}))
			if out.Status != protocol.MergeBranchResultStatusMerged || len(out.Repos) != 2 {
				t.Fatalf("result %+v", out)
			}
			for _, repo := range []string{"o/r", "o/web"} {
				if sha, ok := c.gh.refIn(repo, runBranch); ok {
					t.Fatalf("run branch left in %s: %s", repo, sha)
				}
			}
			sha, _ := c.gh.refIn(moved, c.thread.Branch)
			if sha == "sha-other" || !c.gh.isAncestor("sha-other", sha) {
				t.Fatalf("%s thread branch %q does not build on the other merge", moved, sha)
			}
			if rows := c.mergeRows(t, "mg1"); rows["o/r"] != "merged" || rows["o/web"] != "merged" {
				t.Fatalf("rows %v", rows)
			}
		})
	}
}

// TestMergeBranchRetryConflict: o/r is fast-forwarded, o/web, whose target moved, conflicts when it is
// trial-merged again: the answer says o/r is in.
func TestMergeBranchRetryConflict(t *testing.T) {
	c := newBranchMergeCase(t)
	c.gh.mu.Lock()
	c.gh.raceOnUpdate = map[string]string{"o/web:" + c.thread.Branch: "sha-other"}
	c.gh.parents["sha-other"] = []string{"sha-web-main"}
	c.gh.upToDate = true
	c.gh.conflictOnRace = "o/web:feature/x"
	c.gh.mu.Unlock()
	out := mergeResult(t, c.lead.call("merge_branch", map[string]any{"source": "feature/x"}))
	if out.Status != protocol.MergeBranchResultStatusConflict || out.Hint == nil || out.Repos["o/r"] == "" {
		t.Fatalf("result %+v", out)
	}
	if !strings.Contains(*out.Hint, "已经合并的仓库保留：o/r ") || strings.Contains(*out.Hint, "什么都没有合并") {
		t.Fatalf("hint does not say o/r is in: %s", *out.Hint)
	}
}

// TestCutOffMergeLeavesNoTrial: what a restart cut off, or 2.2.4 left waiting for CI, leaves no trial branch behind.
func TestCutOffMergeLeavesNoTrial(t *testing.T) {
	c := newBranchMergeCase(t)
	for i, repo := range []string{"o/r", "o/web"} {
		c.gh.setRefIn(repo, "mq/1/mg7", "sha-trial")
		if err := c.w.e.Core.Pool.Gorm(c.w.ctx).Exec(`INSERT INTO at_merge_queue (id, thread_id, employee, repo, head_branch, status, handle)
			VALUES (?, ?, 'a1', ?, 'feature/x', ?, 'mg7')`, "mq_"+itoa(i), c.thread.ID, repo, []string{"ci_running", "merged"}[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	c.w.e.Runs.Recover(c.w.ctx)
	c.lead.expectSend("[Merge mg7 · failed] 平台不再等 GitHub CI")
	for _, repo := range []string{"o/r", "o/web"} {
		if _, ok := c.gh.refIn(repo, "mq/1/mg7"); ok {
			t.Errorf("the trial branch stays in %s", repo)
		}
	}
}
