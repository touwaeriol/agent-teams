package engine_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/auth"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// answerGit replies to every pending git.prepare with success (the fake checkout).
func answerPrepares(t *testing.T, w *world, n *nodetest.Node) {
	t.Helper()
	for {
		f, ok := takeNow(n, protocol.TypeGitPrepare)
		if !ok {
			return
		}
		var p protocol.GitPrepare
		_ = f.Decode(&p)
		head := "sha-prep"
		ctx, cancel := w.waitCtx()
		_, err := n.Send(ctx, protocol.TypeGitResult, protocol.GitResult{JobID: p.JobID, Ok: true, HeadSHA: &head})
		cancel()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func takeNow(n *nodetest.Node, typ string) (nodetest.Frame, bool) {
	ctx, cancel := contextShort()
	defer cancel()
	f, err := n.Wait(ctx, typ, nil)
	return f, err == nil
}

// push answers a git.push (a run's branch at its delivery): the fake GitHub gets the branch, the
// console gets git.result.
// before runs while the job is still out (before git.result).
func push(t *testing.T, w *world, gh *fakeGitHub, n *nodetest.Node, branch, sha string, before ...func(protocol.GitPush)) protocol.GitPush {
	t.Helper()
	ctx, cancel := w.waitCtx()
	defer cancel()
	f, err := n.Wait(ctx, protocol.TypeGitPush, nil)
	if err != nil {
		t.Fatal(err)
	}
	var p protocol.GitPush
	if err := f.Decode(&p); err != nil {
		t.Fatalf("push %s: %v", f.Body, err)
	}
	if p.Refspec != "HEAD:refs/heads/"+branch || p.Repo != "o/r" || !strings.HasSuffix(string(p.Cwd), "/o__r") {
		t.Fatalf("push %+v", p)
	}
	gh.setRef(branch, sha)
	for _, f := range before {
		f(p)
	}
	if _, err := n.Send(ctx, protocol.TypeGitResult, protocol.GitResult{JobID: p.JobID, Ok: true, HeadSHA: &sha}); err != nil {
		t.Fatal(err)
	}
	return p
}

func credential(t *testing.T, w *world, n *nodetest.Node, req protocol.CredRequest) protocol.CredResponse {
	t.Helper()
	ctx, cancel := w.waitCtx()
	defer cancel()
	if err := n.SendUnreliable(ctx, protocol.TypeCredRequest, req); err != nil {
		t.Fatal(err)
	}
	f, err := n.Wait(ctx, protocol.TypeCredResponse, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), req.ReqID) })
	if err != nil {
		t.Fatal(err)
	}
	var r protocol.CredResponse
	_ = f.Decode(&r)
	return r
}

// TestDeliveryEndToEnd: a run's delivery pushes its branch, merge_branch merges it through a trial
// branch and the CI gate, a conflict moves nothing until it is solved, then the pull request,
// acceptance with automatic merge, cleanup and a reopened thread's second pull request.
func TestDeliveryEndToEnd(t *testing.T) {
	gh, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	b := w.signUp("dev@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	b.must(200, "GET", "/api/roles", nil, nil)
	var conn struct{ ID string }
	b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{"name": "web", "repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	n := w.connect(node.Token, nodetest.Options{Features: runFeatures})
	events := b.stream("/api/projects/"+project.ID+"/events?topics=thread,deliverable,ci", "")

	var thread core.ThreadView
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Login", "brief": "登录页"}, &thread)
	recordFlows(t, w, thread.ID, "manual")
	if thread.Branch != "thread/1-login" {
		t.Fatalf("branch %s", thread.Branch)
	}
	lead, leadOpen := expectOpen(t, w, n, "lead-1")
	if _, ok := gh.ref("thread/1-login"); ok {
		t.Fatal("the thread branch is created lazily, when something is merged into it")
	}
	if leadOpen.Prepare == nil || !*leadOpen.GitCredentials || leadOpen.Env["AT_PROTECTED_REFS"] != "thread/1-login main" {
		t.Fatalf("lead session needs its worktree prepared: %+v", leadOpen)
	}
	answerPrepares(t, w, n)
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "页面", "status": "doing"}}})

	dev, pushed := deliverRun(t, w, gh, n, lead, "a1", "写表单", func(p protocol.GitPush) { assertJobCredential(t, w, n, p) })
	assertCredentials(t, w, n, dev, pushed)
	if out := mergeResult(t, lead.mustCall("merge_branch", map[string]any{"source": "a1"})); out.Status != protocol.MergeBranchResultStatusCiRunning {
		t.Fatalf("gated merge %+v", out)
	}
	lead.expectSend("[Merge mg1 · merged]")
	if head, _ := gh.ref("thread/1-login"); !strings.HasPrefix(head, "sha-merge-") || !strings.Contains(strings.Join(gh.mergeLog(), ","), "thread/1/agent/a1→mq/1/mg1") {
		t.Fatalf("trial merge not fast-forwarded: head %s log %v", head, gh.mergeLog())
	}
	eventually(t, "merged run branch deleted", func() bool { _, ok := gh.ref("thread/1/agent/a1"); return !ok })

	conflictThenMerge(t, w, gh, n, lead)
	planDone(lead)

	// An employee already opened the thread PR with gh: open_pr adopts it instead of failing.
	if n := gh.openPRByHand("o/r", "thread/1-login", "main"); n != 7 {
		t.Fatalf("hand-made PR #%d", n)
	}
	res := lead.call("open_pr", map[string]any{"title": "登录页", "body": "完成"})
	if !res.Ok || !strings.Contains(string(*res.Structured), "pull/7") {
		t.Fatalf("open_pr %+v", res)
	}
	events.wait(t, "thread", `"status":"review"`, `"pr_number":7`)
	// The PR is tracked on the thread only: no pr deliverable, and its checks count from when it opened.
	var dls struct{ Items []core.DeliverableView }
	b.must(200, "GET", "/api/projects/"+project.ID+"/deliverables", nil, &dls)
	for _, d := range dls.Items {
		if d.Kind == "pr" || strings.Contains(d.URL, "/pull/") {
			t.Fatalf("PR published as a deliverable: %+v", d)
		}
	}
	if tr, err := core.ThreadRepoOf(w.ctx, w.e.Core.Pool, thread.ID, "o/r"); err != nil || tr.PROpenedAt == nil {
		t.Fatalf("pr_opened_at not recorded: %+v %v", tr, err)
	}

	// The lead writes its summary (finish): the thread ends right after the merge.
	if res := lead.call("finish", map[string]any{"summary": "登录页完成"}); !res.Ok {
		t.Fatalf("finish %+v", res)
	}
	b.must(200, "POST", "/api/threads/"+thread.ID+"/accept", nil, nil)
	events.wait(t, "thread", `"status":"done"`, `"pr_state":"merged"`)
	ctx, cancel := w.waitCtx()
	defer cancel()
	if _, err := n.Wait(ctx, protocol.TypeGitCleanup, nil); err != nil {
		t.Fatal(err)
	}
	reopenAfterMerge(t, w, gh, n, b, thread.ID, lead, events)
	if errs := n.Errors(); len(errs) > 0 {
		t.Fatalf("protocol errors: %+v", errs)
	}
}

// deliverRun has the lead spawn a dev run, the run hand in, and answers the push of its branch
// (before runs while the push job is out); the lead gets the result.
func deliverRun(t *testing.T, w *world, gh *fakeGitHub, n *nodetest.Node, lead *fakeAgent, handle, instruction string,
	before ...func(protocol.GitPush)) (*fakeAgent, protocol.GitPush) {
	t.Helper()
	lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": instruction})
	dev, open := expectOpen(t, w, n, handle)
	answerPrepares(t, w, n)
	dev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: open.SessionID, MsgID: open.FirstMessage.MsgID})
	handIn(dev, instruction+"做好了")
	pushed := push(t, w, gh, n, "thread/1/agent/"+handle, "sha-"+handle, before...)
	lead.expectSend("[Agent " + handle + " · completed] " + instruction + "做好了")
	return dev, pushed
}

// reopenAfterMerge: a thread whose PR merged is reopened. The merged PR becomes history (the
// thread has no PR, the merged thread branch is forgotten), the lead resumes its old
// conversation with the user's next message, new work starts again from the
// base and open_pr opens a second pull request.
func reopenAfterMerge(t *testing.T, w *world, gh *fakeGitHub, n *nodetest.Node, b *browser, tid string, lead *fakeAgent, events *sse) {
	t.Helper()
	var got core.ThreadView
	b.must(200, "POST", "/api/threads/"+tid+"/reopen", nil, &got)
	if got.Status != "running" || got.PRNumber != nil || got.PRState != "" {
		t.Fatalf("reopened %s pr=%v %q", got.Status, got.PRNumber, got.PRState)
	}
	if len(got.Repos) != 1 || got.Repos[0].BranchCreated || got.Repos[0].PRNumber != nil {
		t.Fatalf("reopened repos %+v", got.Repos)
	}
	merged, _ := gh.ref("thread/1-login")

	b.must(202, "POST", "/api/conversations/"+tid+"/messages", map[string]any{"content": "再加一个忘记密码链接"}, nil)
	lead2, open := expectOpen(t, w, n, "lead-1")
	if open.Resume == nil || open.Resume.SDKSessionID == nil || *open.Resume.SDKSessionID != "sdk-"+lead.session ||
		!strings.Contains(open.FirstMessage.Text, "重新打开") || !strings.Contains(open.FirstMessage.Text, "忘记密码") {
		t.Fatalf("lead resume %+v %q", open.Resume, open.FirstMessage.Text)
	}
	answerPrepares(t, w, n)
	lead2.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(lead2.session), MsgID: open.FirstMessage.MsgID})
	deliverRun(t, w, gh, n, lead2, "a3", "忘记密码链接")
	if out := mergeResult(t, lead2.mustCall("merge_branch", map[string]any{"source": "a3"})); out.Status != protocol.MergeBranchResultStatusCiRunning {
		t.Fatalf("merge after reopening %+v", out)
	}
	lead2.expectSend("merged]")
	if now, _ := gh.ref("thread/1-login"); !slices.ContainsFunc(gh.created(), func(sha string) bool { // on top of both, with main's tree
		return gh.treeOf(sha) == "tree-sha-main" && gh.isAncestor(merged, sha) && gh.isAncestor(sha, now)
	}) {
		t.Fatalf("thread branch at %s does not start again from main", now)
	}
	res := lead2.call("open_pr", map[string]any{"title": "忘记密码", "body": "补充"})
	if !res.Ok || !strings.Contains(string(*res.Structured), "pull/8") {
		t.Fatalf("second open_pr %+v", res)
	}
	events.wait(t, "thread", `"status":"review"`, `"pr_number":8`)
}

// assertJobCredential: a running push job gets a write token, only for its repository.
func assertJobCredential(t *testing.T, w *world, n *nodetest.Node, pushed protocol.GitPush) {
	t.Helper()
	job := pushed.JobID
	ok := credential(t, w, n, protocol.CredRequest{ReqID: "r1", JobID: &job, Host: "github.com", Path: "o/r.git", Purpose: "push"})
	if !ok.Ok || ok.Password == nil || *ok.Password != "ghp_good" {
		t.Fatalf("push job credential %+v", ok)
	}
	other := credential(t, w, n, protocol.CredRequest{ReqID: "r3", JobID: &job, Host: "github.com", Path: "evil/repo.git", Purpose: "push"})
	if other.Ok {
		t.Fatal("token for a foreign repository")
	}
}

// assertCredentials: once its git.result is in, the push job gets nothing more (#55 N8: an old
// job_id is not a standing grant); employee sessions get the connection's token (a PAT cannot be
// narrowed; the user's own nodes, architecture.md §10.4), only for project repositories.
func assertCredentials(t *testing.T, w *world, n *nodetest.Node, dev *fakeAgent, pushed protocol.GitPush) {
	t.Helper()
	job := pushed.JobID
	done := credential(t, w, n, protocol.CredRequest{ReqID: "r1b", JobID: &job, Host: "github.com", Path: "o/r.git", Purpose: "push"})
	if done.Ok || done.Error == nil || *done.Error != "unknown_job" {
		t.Fatalf("finished push job credential %+v", done)
	}
	sid := protocol.SessionID(dev.session)
	sess := credential(t, w, n, protocol.CredRequest{ReqID: "r2", SessionID: &sid, Host: "github.com", Path: "o/r.git", Purpose: "read"})
	if !sess.Ok || sess.Password == nil || *sess.Password != "ghp_good" {
		t.Fatalf("session credential with a PAT %+v", sess)
	}
	// A PAT has no expiry of its own: the daemon is told to ask again after patTTL (30 min).
	if left := time.Until(*sess.ExpiresAt); left < 25*time.Minute || left > 31*time.Minute {
		t.Fatalf("PAT credential expiry %v (%v left)", *sess.ExpiresAt, left)
	}
	foreign := credential(t, w, n, protocol.CredRequest{ReqID: "r4", SessionID: &sid, Host: "github.com", Path: "evil/repo.git", Purpose: "push"})
	if foreign.Ok || foreign.Error == nil || *foreign.Error != "repo_not_in_project" {
		t.Fatalf("session credential for a foreign repository %+v", foreign)
	}
	assertReconnectCredential(t, w, n, sid)
}

// assertReconnectCredential: the user removed the connection and connected again (a new row, no
// relink by the console yet): the running session's next request re-attaches the repository to
// the new connection and gets its token, without a restart.
func assertReconnectCredential(t *testing.T, w *world, n *nodetest.Node, sid protocol.SessionID) {
	t.Helper()
	var userID, connID string
	if err := store.QueryRow(w.ctx, w.db.Pool, `SELECT user_id, id FROM at_git_connections LIMIT 1`).Scan(&userID, &connID); err != nil {
		t.Fatal(err)
	}
	if err := w.db.DeleteConnection(w.ctx, userID, connID); err != nil {
		t.Fatal(err)
	}
	sealed, err := auth.NewSecretBox(secret).Seal("ghp_good")
	if err != nil {
		t.Fatal(err)
	}
	again, err := w.db.CreateConnection(w.ctx, userID, "again", "octo", sealed, nil)
	if err != nil {
		t.Fatal(err)
	}
	sess := credential(t, w, n, protocol.CredRequest{ReqID: "r5", SessionID: &sid, Host: "github.com", Path: "o/r.git", Purpose: "read"})
	if !sess.Ok || sess.Password == nil || *sess.Password != "ghp_good" {
		t.Fatalf("session credential after reconnecting %+v", sess)
	}
	var linked string
	if err := store.QueryRow(w.ctx, w.db.Pool, `SELECT COALESCE(git_connection_id, '') FROM at_project_repos WHERE repo = 'o/r'`).Scan(&linked); err != nil || linked != again.ID {
		t.Fatalf("repository connection %q, want %q (%v)", linked, again.ID, err)
	}
}

// conflictThenMerge: a conflicting merge_branch moves nothing and names the repository; once the
// conflict is solved the run's branch merges.
func conflictThenMerge(t *testing.T, w *world, gh *fakeGitHub, n *nodetest.Node, lead *fakeAgent) {
	t.Helper()
	deliverRun(t, w, gh, n, lead, "a2", "加记住我")
	gh.setConflict("o/r", "thread/1/agent/a2", true)
	before, _ := gh.ref("thread/1-login")
	res := lead.call("merge_branch", map[string]any{"source": "a2"})
	if out := mergeResult(t, res); res.Ok || out.Status != protocol.MergeBranchResultStatusConflict || out.Hint == nil {
		t.Fatalf("conflict %+v", out)
	}
	if head, _ := gh.ref("thread/1-login"); head != before {
		t.Fatalf("thread branch moved on a conflict: %s → %s", before, head)
	}
	gh.setConflict("o/r", "thread/1/agent/a2", false)
	if out := mergeResult(t, lead.mustCall("merge_branch", map[string]any{"source": "a2"})); out.Status != protocol.MergeBranchResultStatusCiRunning {
		t.Fatalf("merge after the fix %+v", out)
	}
	lead.expectSend("[Merge mg3 · merged]")
}
