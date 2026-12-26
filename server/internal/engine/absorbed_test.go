package engine_test

import (
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

// absorbedCase is a running thread with a thread branch in o/r and no pull request; its lead is
// live on the fake node.
type absorbedCase struct {
	w      *world
	gh     *fakeGitHub
	b      *browser
	lead   *fakeAgent
	thread struct{ ID, Branch string }
}

func newAbsorbedCase(t *testing.T) *absorbedCase {
	t.Helper()
	gh, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	w.signUp("admin-placeholder@example.com")
	b := w.signUp("absorbed@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	n := w.connect(node.Token, nodetest.Options{})
	var conn struct{ ID string }
	b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "abs",
		"repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	c := &absorbedCase{w: w, gh: gh, b: b}
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Abs", "brief": "改"}, &c.thread)
	c.lead, _ = expectOpen(t, w, n, "lead-1")
	gh.setRef(c.thread.Branch, "sha-thread")
	if err := w.e.Core.InTx(w.ctx, func(tx *core.Tx) error {
		return core.MarkThreadBranch(w.ctx, tx, c.thread.ID, "o/r", "main")
	}); err != nil {
		t.Fatal(err)
	}
	return c
}

// changed makes compare main...<thread branch> list path with blob sha at the thread branch, and
// gives main blob baseBlob for it ("" = main lacks the file).
func (c *absorbedCase) changed(path, blob, baseBlob string) {
	c.gh.mu.Lock()
	defer c.gh.mu.Unlock()
	c.gh.changed["o/r:"+c.thread.Branch] = append(c.gh.changed["o/r:"+c.thread.Branch], map[string]string{"filename": path, "status": "modified", "sha": blob})
	if baseBlob != "" {
		c.gh.blobs["o/r:main:"+path] = baseBlob
	}
}

func (c *absorbedCase) status(t *testing.T) string {
	t.Helper()
	th, err := core.ThreadByID(c.w.ctx, c.w.e.Core.Pool, c.thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	return th.Status
}

// TestFinishWithChangesAlreadyInBase: the members merged their own PRs into the base, so every
// file the thread branch changed already has the same content there: finish needs no PR, the
// thread branch is forgotten, and the thread ends when the lead's turn does. The branch stays on GitHub and
// new work after a reopen starts from the base.
func TestFinishWithChangesAlreadyInBase(t *testing.T) {
	c := newAbsorbedCase(t)
	c.changed("src/a.go", "blob-a2", "blob-a2")
	c.changed("src/b.go", "blob-b2", "blob-b2")
	turnStarted(c.lead)
	res := c.lead.mustCall("finish", map[string]string{"summary": "成员 PR 已合进 main"})
	if !strings.Contains(text(res), "already in the base branch") {
		t.Fatalf("finish result %q", text(res))
	}
	tr, err := core.ThreadRepoOf(c.w.ctx, c.w.e.Core.Pool, c.thread.ID, "o/r")
	if err != nil || tr.BranchCreated {
		t.Fatalf("thread branch still recorded: %+v %v", tr, err)
	}
	finalReply(c.lead, "最终汇报")
	eventually(t, "thread done", func() bool { return c.status(t) == "done" })
	if sha, _ := c.gh.ref(c.thread.Branch); sha != "sha-thread" {
		t.Fatalf("the thread branch is at %q", sha)
	}
}

// TestFinishWithChangesNotInBase: one file differs in the base, so the lead is still told to open
// the PR and the thread branch stays.
func TestFinishWithChangesNotInBase(t *testing.T) {
	c := newAbsorbedCase(t)
	c.changed("src/a.go", "blob-a2", "blob-a2")
	c.changed("src/b.go", "blob-b2", "blob-b1")
	res := c.lead.mustCall("finish", map[string]string{"summary": "做完了"})
	if !strings.Contains(text(res), "call open_pr") {
		t.Fatalf("finish result %q", text(res))
	}
	tr, _ := core.ThreadRepoOf(c.w.ctx, c.w.e.Core.Pool, c.thread.ID, "o/r")
	if !tr.BranchCreated {
		t.Fatal("thread branch forgotten")
	}
	if c.status(t) != "running" {
		t.Fatalf("status %s", c.status(t))
	}
}

// TestCoordinatorClosesThread: close_thread marks a running thread done, with the reason as its
// summary; an ended thread is reported as such.
func TestCoordinatorClosesThread(t *testing.T) {
	tm := startTeam(t)
	_, coord := projectChat(t, tm, tm.coordinatorConv(t), map[string]any{"content": "把 #1 关掉"})
	res := coord.mustCall("close_thread", map[string]any{"no": 1, "reason": "用户要求关闭"})
	if !strings.Contains(text(res), "closed (done)") {
		t.Fatalf("close_thread %q", text(res))
	}
	if st, _ := threadStatus(tm); st != "done" {
		t.Fatalf("status %s", st)
	}
	th, _ := core.ThreadByID(tm.w.ctx, tm.w.e.Core.Pool, tm.thread.ID)
	if th.Summary != "用户要求关闭" {
		t.Fatalf("summary %q", th.Summary)
	}
	if res := coord.mustCall("close_thread", map[string]any{"no": 1}); !strings.Contains(text(res), "already ended") {
		t.Fatalf("second close %q", text(res))
	}
}
