package engine_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// panelWorld: a project with the repository o/r, two devs and a reviewer (the review gate on), on
// a node that syncs worktrees before a task (git_sync); one thread, its lead started.
type panelWorld struct {
	*team
	gh     *fakeGitHub
	th     core.ThreadView
	lead   *fakeAgent
	agents map[string]*fakeAgent
}

func newPanelWorld(t *testing.T) *panelWorld {
	t.Helper()
	gh, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	tm := &team{w: w, b: w.signUp("panel@example.com")}
	var node nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	reviewer := roles.Roles[2]
	reviewer.ID, reviewer.Role, reviewer.Title, reviewer.Count, reviewer.Gate = "", "reviewer", "审查", 1, "review"
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": append(roles.Roles, reviewer)}, nil)
	var conn struct{ ID string }
	tm.b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "web",
		"repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	tm.projectID = project.ID
	tm.n = w.connect(node.Token, nodetest.Options{Features: reviewFeatures})
	pw := &panelWorld{team: tm, gh: gh, agents: map[string]*fakeAgent{}}
	tm.b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Panel", "brief": "do panel"}, &pw.th)
	pw.lead, _ = expectOpen(t, w, tm.n, "lead-1")
	answerPrepares(t, w, tm.n)
	pw.lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "todo"}}})
	return pw
}

// sync answers the pre-task sync of member (head: the commit it checks out) and returns it.
func (pw *panelWorld) sync(t *testing.T, member, head string) protocol.GitPrepare {
	t.Helper()
	ctx, cancel := pw.w.waitCtx()
	defer cancel()
	f, err := pw.n.Wait(ctx, protocol.TypeGitPrepare, func(f nodetest.Frame) bool {
		return strings.Contains(string(f.Body), `"sync"`) && strings.Contains(string(f.Body), member)
	})
	if err != nil {
		t.Fatalf("no sync for %s: %v", member, err)
	}
	var p protocol.GitPrepare
	_ = f.Decode(&p)
	r := protocol.GitResult{JobID: p.JobID, Ok: true, HeadSHA: &head, Sync: &protocol.GitResultSync{Action: protocol.GitResultSyncActionCheckout, HeadSHA: head}}
	if _, err := pw.n.Send(ctx, protocol.TypeGitResult, r); err != nil {
		t.Fatal(err)
	}
	return p
}

// take waits for the brief of the task (needle): the first time its session opens, later its
// worktree is synced first (returned).
func (pw *panelWorld) take(t *testing.T, member, needle, head string) (*fakeAgent, protocol.GitPrepare) {
	t.Helper()
	if a := pw.agents[member]; a != nil {
		p := pw.sync(t, member, head)
		a.expectSend(needle)
		return a, p
	}
	a, _ := startTask(t, pw.team, member, needle) // a first task: the worktree is created, not synced
	answerPrepares(t, pw.w, pw.n)
	pw.agents[member] = a
	return a, protocol.GitPrepare{}
}

// complete calls complete_task, answers its push to the member branch with sha and returns the result.
func (pw *panelWorld) complete(t *testing.T, member, task, sha string, args ...string) protocol.ToolResult {
	t.Helper()
	extra := ""
	if len(args) > 0 {
		extra = args[0]
	}
	a := pw.agents[member]
	callID := a.startCall("complete_task", `{"task_id":"`+task+`","summary":"done `+task+`"`+extra+`}`)
	push(t, pw.w, pw.gh, pw.n, "thread/1/"+member, sha)
	return a.result(callID)
}

// candidates: t1 (group g1) by dev-1 pushed sha-a, t2 (group g2) by dev-2 pushed sha-b.
func (pw *panelWorld) candidates(t *testing.T, g1, g2 string) {
	t.Helper()
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "cand A", "main": "做", "group": g1})
	pw.take(t, "dev-1", "cand A", "sha-main")
	if res := pw.complete(t, "dev-1", "t1", "sha-a"); !res.Ok {
		t.Fatalf("t1: %s", text(res))
	}
	pw.lead.expectSend("[Task t1 · dev-1 · done] (group " + g1 + ")")
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "cand B", "main": "做", "group": g2})
	pw.take(t, "dev-2", "cand B", "sha-main")
	if res := pw.complete(t, "dev-2", "t2", "sha-b"); !res.Ok {
		t.Fatalf("t2: %s", text(res))
	}
	pw.lead.expectSend("[Task t2 · dev-2 · done] (group " + g2 + ")")
}

func (pw *panelWorld) panel(t *testing.T, branch string) core.Panel {
	t.Helper()
	p, err := core.PanelByBranch(pw.w.ctx, pw.w.e.Core.Pool, pw.th.ID, branch)
	if err != nil {
		t.Fatalf("panel %s: %v", branch, err)
	}
	return p
}

// meetingRow inserts an ended (or waiting) meeting referring to the tasks.
func (pw *panelWorld) meetingRow(t *testing.T, id, state string, tasks ...string) {
	t.Helper()
	refs := make([]core.MeetingRef, len(tasks))
	for i, x := range tasks {
		refs[i] = core.MeetingRef{Task: x}
	}
	pw.sql(t, `INSERT INTO at_meetings (conversation_id, id, topic, refs, participants, writer, host, state, created_by)
		VALUES ($1, $2, 'review', $3, '[]', '{}', '{}', $4, 'lead-1')`, pw.th.ID, id, string(must(json.Marshal(refs))), state)
}

// landReviewed lands g1's candidates (t1, t2) on panel/1/g1 with dev-1 (t3) up to a passed review:
//   - the landing task waits for the branch, then syncs onto it;
//   - a push that misses a candidate is refused with the commands to absorb it;
//   - a push that has both is mirrored onto the panel branch and reviewed there.
func (pw *panelWorld) landReviewed(t *testing.T) {
	t.Helper()
	pw.candidates(t, "g1", "g1")
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "land g1", "main": "做", "target_branch": "panel/1/g1"})
	eventually(t, "panel branch created", func() bool {
		sha, _ := pw.gh.ref("panel/1/g1")
		return pw.panel(t, "panel/1/g1").Ready && sha == "sha-main"
	})
	if _, p := pw.take(t, "dev-1", "land g1", "sha-main"); p.Sync == nil || p.Sync.Ref != "panel/1/g1" {
		t.Fatalf("landing sync %+v", p.Sync)
	}
	pw.gh.commit("sha-l1", "sha-main", "sha-a")
	res := pw.complete(t, "dev-1", "t3", "sha-l1")
	if res.Ok || !strings.Contains(text(res), "git merge origin/thread/1/dev-2") || !strings.Contains(text(res), "-s ours") {
		t.Fatalf("a landing missing t2 was not refused: %s", text(res))
	}
	if task := pw.taskRow(t, pw.th.ID, "t3"); task.Status != "running" {
		t.Fatalf("refused landing is %s", task.Status)
	}
	mustRefuse(t, pw.lead.call("enqueue_merge", map[string]any{"task_id": "t3"}), "还没有 complete_task") // not checked nor mirrored yet
	pw.gh.commit("sha-land", "sha-l1", "sha-b")
	pw.sql(t, `UPDATE at_node_commands SET status = 'acked' WHERE type = 'git.push' AND meta->>'task_id' = 't2'`) // a candidate's push still out
	if res := pw.complete(t, "dev-1", "t3", "sha-land"); res.Ok || !strings.Contains(text(res), "推送没回报") {
		t.Fatalf("a landing passed with a candidate's push out: %s", text(res))
	}
	pw.sql(t, `UPDATE at_node_commands SET status = 'done' WHERE type = 'git.push' AND meta->>'task_id' = 't2'`)
	if res := pw.complete(t, "dev-1", "t3", "sha-land"); !res.Ok {
		t.Fatalf("landing: %s", text(res))
	}
	if sha, _ := pw.gh.ref("panel/1/g1"); sha != "sha-land" || pw.taskRow(t, pw.th.ID, "t3").Branch != "panel/1/g1" {
		t.Fatalf("panel at %s, t3 branch %s", sha, pw.taskRow(t, pw.th.ID, "t3").Branch)
	}
	p := pw.sync(t, "reviewer-1", "sha-land")
	if p.Sync == nil || p.Sync.Ref != "panel/1/g1" || p.Sync.Mode != protocol.GitPrepareSyncModeReview {
		t.Fatalf("review sync %+v", p.Sync)
	}
	rev, _ := startTask(t, pw.team, "reviewer-1", "panel/1/g1")
	answerPrepares(t, pw.w, pw.n)
	rev.mustCall("complete_task", map[string]any{"task_id": "t4", "summary": "通过"})
	pw.lead.expectSend("[Task t3 · dev-1 · done]")
}

// TestPanelLanding (§10 test 8): the landing of a group without a meeting goes through the review
// gate and the merge queue on the panel branch; the merge ends the branch and frees the workers.
func TestPanelLanding(t *testing.T) {
	pw := newPanelWorld(t)
	pw.landReviewed(t)
	mustRefuse(t, pw.lead.call("assign_task", map[string]any{"assignee": "dev-2", "instruction": "x", "main": "做"}), "未吸收")
	mustRefuse(t, pw.lead.call("assign_task", map[string]any{"assignee": "dev", "instruction": "late", "main": "做", "group": "g1"}), "已有汇总分支 panel/1/g1")
	mustRefuse(t, pw.lead.call("assign_task", map[string]any{"assignee": "dev", "instruction": "x", "main": "做", "group": "g9", "target_branch": "panel/1/g1"}), "不能同时带 group")
	mustRefuse(t, pw.lead.call("assign_task", map[string]any{"assignee": "reviewer", "instruction": "x", "main": "做", "kind": "review", "target_branch": "panel/1/g1"}), "只用于 work 或 fix")
	pw.sql(t, `UPDATE at_tasks SET pushed = pushed || '{"o/r2":"sha-land2"}' WHERE conversation_id = $1 AND id = 't3'`, pw.th.ID)
	pw.sql(t, `INSERT INTO at_merge_queue (id, thread_id, task_id, employee, repo, head_branch, head_sha, status, position)
		VALUES ('mq_case', $1, 't3', 'dev-1', 'O/R2', 'panel/1/g1', 'sha-x', 'merged', 9)`, pw.th.ID) // another case is another repository (as BranchMerged)
	mustRefuse(t, pw.lead.call("enqueue_merge", map[string]any{"task_id": "t3", "repo": "o/r"}), "o/r2")
	pw.sql(t, `DELETE FROM at_merge_queue WHERE id = 'mq_case'`)
	pw.sql(t, `UPDATE at_tasks SET pushed = pushed - 'o/r2' WHERE conversation_id = $1 AND id = 't3'`, pw.th.ID)
	pw.lead.mustCall("enqueue_merge", map[string]any{"task_id": "t3"})
	eventually(t, "the landing merged", func() bool { return pw.taskRow(t, pw.th.ID, "t3").Status == "done" })
	if p := pw.panel(t, "panel/1/g1"); p.State != core.PanelMerged {
		t.Fatalf("panel %s after the merge", p.State)
	}
	if !slices.ContainsFunc(pw.gh.merges, func(m string) bool { return strings.HasPrefix(m, "o/r:panel/1/g1→") }) {
		t.Fatalf("merges %v", pw.gh.merges)
	}
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "plain after", "main": "做"})
}

// TestPanelFixInherits (§4.2 step 6): a conflict of a landing in the merge queue gives a fix task on
// the same panel branch, worded with the member branch.
func TestPanelFixInherits(t *testing.T) {
	pw := newPanelWorld(t)
	pw.landReviewed(t)
	pw.gh.setConflict("o/r", "panel/1/g1", true)
	pw.lead.mustCall("enqueue_merge", map[string]any{"task_id": "t3"})
	var fix core.Task
	eventually(t, "a fix task", func() bool {
		for _, x := range pw.threadTasks(t, pw.th.ID) {
			if x.Kind == "fix" && x.Parent == "t3" {
				fix = x
				return true
			}
		}
		return false
	})
	if fix.TargetBranch != "panel/1/g1" || !strings.Contains(fix.Instruction, "你的分支 thread/1/dev-1") {
		t.Fatalf("fix task %+v", fix)
	}
}

// TestPanelBranchRules (§4.2): panel branches of a meeting that timed out or was cancelled; a
// meeting still waiting, a group in another unfinished panel branch, a name without candidates, a
// branch of another thread and a merged branch are refused.
func TestPanelBranchRules(t *testing.T) {
	pw := newPanelWorld(t)
	pw.candidates(t, "g1", "g2")
	pw.meetingRow(t, "m1", core.MeetingTimeout, "t1")
	pw.meetingRow(t, "m2", core.MeetingCancelled, "t2")
	pw.meetingRow(t, "m3", core.MeetingWaiting, "t1")
	for _, branch := range []string{"panel/1/m1", "panel/1/m2"} {
		pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "land " + branch, "main": "做", "target_branch": branch})
	}
	if p := pw.panel(t, "panel/1/m1"); p.MeetingID != "m1" || !slices.Equal(p.Groups, []string{"g1"}) {
		t.Fatalf("m1 panel %+v", p)
	}
	for branch, why := range map[string]string{"panel/1/m3": "还没结束", "panel/1/g1": "panel/1/m1", "panel/1/g9": "没有代码候选",
		"panel/2/g1": "不是本讨论串"} {
		mustRefuse(t, pw.lead.call("assign_task", map[string]any{"assignee": "dev", "instruction": "x", "main": "做", "target_branch": branch}), why)
	}
	var views []core.MeetingView
	pw.b.must(200, "GET", "/api/threads/"+pw.th.ID+"/meetings", nil, &views)
	for _, v := range views {
		want := map[string]string{"m1": "panel/1/m1", "m2": "panel/1/m2", "m3": "panel/1/m1"}[v.ID]
		if v.PanelBranch != want || v.PanelState != core.PanelOpen {
			t.Fatalf("meeting %s shows panel %q %q", v.ID, v.PanelBranch, v.PanelState)
		}
	}
	events := pw.b.stream("/api/projects/"+pw.projectID+"/events?topics=meeting", "")
	pw.lead.mustCall("drop_group", map[string]any{"meeting_id": "m2"})
	events.wait(t, "meeting", `"id":"m2"`, `"panel_branch":"panel/1/m2"`, `"panel_state":"dropped"`)
	pw.sql(t, `UPDATE at_panels SET state = 'merged' WHERE conversation_id = $1 AND branch = 'panel/1/m1'`, pw.th.ID)
	mustRefuse(t, pw.lead.call("assign_task", map[string]any{"assignee": "dev", "instruction": "x", "main": "做", "target_branch": "panel/1/m1"}), "已合并")
	mustRefuse(t, pw.lead.call("assign_task", map[string]any{"assignee": "dev", "instruction": "x", "main": "做", "target_branch": "panel/1/g1"}), "组名不能再用")
}

// TestPanelConcurrentEnsure (§4.2 step 3): a landing on m1 (whose refs hold g1) and one on g1 in
// two interleaved transactions: the second waits for the thread's panel lock and is refused with
// the first one's branch; one row.
func TestPanelConcurrentEnsure(t *testing.T) {
	pw := newPanelWorld(t)
	pw.candidates(t, "g1", "g1")
	pw.meetingRow(t, "m1", core.MeetingDone, "t1", "t2")
	ctx, e := pw.w.ctx, pw.w.e
	th, err := core.ThreadByID(ctx, e.Core.Pool, pw.th.ID)
	if err != nil {
		t.Fatal(err)
	}
	locked, release, firstDone, second := make(chan struct{}), make(chan struct{}), make(chan error, 1), make(chan error, 1)
	go func() {
		firstDone <- e.Core.InTx(ctx, func(tx *core.Tx) error {
			_, err := e.Sched.EnsurePanel(ctx, tx, th, "panel/1/m1")
			close(locked)
			<-release
			return err
		})
	}()
	<-locked
	go func() {
		second <- e.Core.InTx(ctx, func(tx *core.Tx) error {
			_, err := e.Sched.EnsurePanel(ctx, tx, th, "panel/1/g1")
			return err
		})
	}()
	select {
	case err := <-second:
		t.Fatalf("the second transaction did not wait for the panel lock: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
	if err := <-second; err == nil || !strings.Contains(err.Error(), "panel/1/m1") {
		t.Fatalf("second: %v", err)
	}
	if n := pw.count(t, `SELECT count(*) FROM at_panels WHERE conversation_id = ?`, pw.th.ID); n != 1 {
		t.Fatalf("%d panel rows", n)
	}
}

// TestPanelSweepAfterRestart (§4.5): the row is committed but the branch was never created (the
// remote step after the commit did not run): the landing task is not claimable until a tick of
// the delivery engine creates the branch.
func TestPanelSweepAfterRestart(t *testing.T) {
	pw := newPanelWorld(t)
	pw.candidates(t, "g1", "g1")
	settle := pw.w.e.Sched.SettlePanels
	pw.w.e.Sched.SettlePanels = func(context.Context, string) {}
	t.Cleanup(func() { pw.w.e.Sched.SettlePanels = settle })
	if err := pw.w.e.Jobs.SetPaused(pw.w.ctx, "merge-queue", true); err != nil {
		t.Fatal(err)
	}
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "land g1", "main": "做", "target_branch": "panel/1/g1"})
	starve(t, pw.team, pw.th)
	if task := pw.taskRow(t, pw.th.ID, "t3"); task.ClaimedBy != "" || pw.panel(t, "panel/1/g1").Ready {
		sha, ok := pw.gh.ref("panel/1/g1")
		t.Fatalf("landing claimed (%q) before its branch exists: %+v ref %s %v", task.ClaimedBy, pw.panel(t, "panel/1/g1"), sha, ok)
	}
	if _, ok := pw.gh.ref("panel/1/g1"); ok {
		t.Fatal("branch created without a pass")
	}
	pw.w.e.Delivery.Tick(pw.w.ctx)
	eventually(t, "the tick creates the branch", func() bool { return pw.panel(t, "panel/1/g1").Ready })
	eventually(t, "the landing is claimed", func() bool { return pw.taskRow(t, pw.th.ID, "t3").ClaimedBy != "" })
}

// TestPanelDropAbsorb (§4.3): drop_group cancels the running candidate (its last push goes out)
// and the empty absorb waits for that push: the absorb commit's parents are the panel head and
// both candidates' pushed heads; it is queued and merged, which frees the workers. A group nobody
// took needs no branch.
func TestPanelDropAbsorb(t *testing.T) {
	pw := newPanelWorld(t)
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "cand A", "main": "做", "group": "g1"})
	pw.take(t, "dev-1", "cand A", "sha-main")
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "cand B", "main": "做", "group": "g1"})
	pw.take(t, "dev-2", "cand B", "sha-main")
	if res := pw.complete(t, "dev-2", "t2", "sha-b"); !res.Ok {
		t.Fatalf("t2: %s", text(res))
	}
	mustRefuse(t, pw.lead.call("assign_task", map[string]any{"assignee": "dev-2", "instruction": "land", "main": "做", "target_branch": "panel/1/g1"}), "候选 t1 还没结束")
	pw.lead.mustCall("drop_group", map[string]any{"group": "g1", "reason": "都不要"})
	pw.agents["dev-1"].expectSend("请停止")
	time.Sleep(time.Second) // the absorb pass after the commit waits for dev-1's push
	if c := pw.gh.created(); len(c) != 0 || pw.panel(t, "panel/1/g1").Absorb != core.AbsorbPending {
		t.Fatalf("absorbed before the cancelled candidate's push reported: %v", c)
	}
	push(t, pw.w, pw.gh, pw.n, "thread/1/dev-1", "sha-a")
	eventually(t, "the cancel push is recorded", func() bool { return pw.taskRow(t, pw.th.ID, "t1").Pushed["o/r"] == "sha-a" })
	eventually(t, "the absorb commit", func() bool { // a background pass may hold the branch: ask again
		pw.w.e.Delivery.SettlePanels(pw.w.ctx, pw.th.ID)
		return len(pw.gh.created()) > 0
	})
	c := pw.gh.created()
	if len(c) != 1 {
		t.Fatalf("absorb commits %v", c)
	}
	if parents := pw.gh.parentsOf(c[0]); !slices.Equal(parents, []string{"sha-main", "sha-a", "sha-b"}) {
		t.Fatalf("absorb parents %v", parents)
	}
	if sha, _ := pw.gh.ref("panel/1/g1"); sha != c[0] {
		t.Fatalf("panel at %s", sha)
	}
	eventually(t, "the absorb merged", func() bool { return pw.panel(t, "panel/1/g1").State == core.PanelMerged })
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "plain after", "main": "做"})

	pw.lead.mustCall("assign_task", map[string]any{"assignee": "reviewer", "instruction": "nobody", "main": "做", "group": "g2", "kind": "review"})
	pw.lead.mustCall("drop_group", map[string]any{"group": "g2"})
	if n := pw.count(t, `SELECT count(*) FROM at_panels WHERE conversation_id = ? AND jsonb_exists(groups, 'g2')`, pw.th.ID); n != 0 {
		t.Fatalf("a group without candidates got a panel branch")
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// closingMeeting inserts a meeting the lead hosts, ready for end_meeting, referring to the tasks.
func (pw *panelWorld) closingMeeting(t *testing.T, id, lander string, tasks ...string) {
	t.Helper()
	pw.meetingRow(t, id, core.MeetingClosing, tasks...)
	pw.sql(t, `UPDATE at_meetings SET host = '"lead"', lander = $3 WHERE conversation_id = $1 AND id = $2`, pw.th.ID, id, lander)
}

// pushNothing answers the next push as having no commits to deliver.
func (pw *panelWorld) pushNothing(t *testing.T) {
	t.Helper()
	ctx, cancel := pw.w.waitCtx()
	defer cancel()
	f, err := pw.n.Wait(ctx, protocol.TypeGitPush, nil)
	if err != nil {
		t.Fatal(err)
	}
	var p protocol.GitPush
	_ = f.Decode(&p)
	yes := true
	if _, err := pw.n.Send(ctx, protocol.TypeGitResult, protocol.GitResult{JobID: p.JobID, Ok: true, Unchanged: &yes}); err != nil {
		t.Fatal(err)
	}
}

// TestPanelEndMeeting (§4.2, §4.3, §5.8 through end_meeting): a lander who wrote a candidate gets
// the landing (the panel branch is recorded before the assignment); synth=none absorbs without
// changes, and its platform entry that cannot merge is cancelled (nobody to fix it) instead of
// holding the queue; a merged group can be dropped again harmlessly.
func TestPanelEndMeeting(t *testing.T) {
	pw := newPanelWorld(t)
	pw.candidates(t, "g1", "g2")
	pw.gh.commit("sha-a", "sha-main")
	pw.gh.commit("sha-b", "sha-main")

	pw.closingMeeting(t, "m1", "dev-1", "t1")
	pw.lead.mustCall("end_meeting", map[string]any{"meeting_id": "m1", "conclusion": "用 A", "synth": "as_is", "base": "t1", "disputes": []string{}})
	land := pw.taskRow(t, pw.th.ID, "t3")
	if land.Assignee != "dev-1" || land.TargetBranch != "panel/1/m1" || !slices.Equal(pw.panel(t, "panel/1/m1").Groups, []string{"g1"}) {
		t.Fatalf("landing %+v", land)
	}
	eventually(t, "the author lands it", func() bool { return pw.taskRow(t, pw.th.ID, "t3").ClaimedBy == "dev-1" })

	pw.gh.setConflict("o/r", "panel/1/m2", true)
	pw.closingMeeting(t, "m2", "", "t2")
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "late B", "main": "做", "group": "g2"})
	pw.lead.mustCall("end_meeting", map[string]any{"meeting_id": "m2", "conclusion": "都不要", "synth": "none", "disputes": []string{}})
	late := pw.threadTasks(t, pw.th.ID)
	if i := slices.IndexFunc(late, func(x core.Task) bool { return x.Instruction == "late B" }); i < 0 || late[i].Status != "cancelled" {
		t.Fatal("synth=none left a candidate of the group at work")
	}
	eventually(t, "the empty absorb is queued", func() bool { return pw.panel(t, "panel/1/m2").Absorb == core.AbsorbQueued })
	if c := pw.gh.created(); len(c) != 1 || !slices.Equal(pw.gh.parentsOf(c[0]), []string{"sha-main", "sha-b"}) {
		t.Fatalf("absorb commits %v", c)
	}
	pw.lead.expectSend("[Merge · 合并冲突 · platform] panel/1/m2")
	eventually(t, "the platform entry is cancelled, not fixed", func() bool {
		return pw.count(t, `SELECT count(*) FROM at_merge_queue WHERE thread_id = ? AND head_branch = 'panel/1/m2' AND status = 'cancelled'`, pw.th.ID) == 1
	})
	if n := pw.count(t, `SELECT count(*) FROM at_tasks WHERE conversation_id = ? AND kind = 'fix'`, pw.th.ID); n != 0 {
		t.Fatalf("%d fix tasks for the platform's absorb", n)
	}
	pw.gh.setConflict("o/r", "panel/1/m2", false)
	pw.lead.mustCall("drop_group", map[string]any{"meeting_id": "m2"}) // the blocked absorb is cancelled and absorbed again
	eventually(t, "the re-absorb merged", func() bool { return pw.panel(t, "panel/1/m2").State == core.PanelMerged })
	if c := pw.gh.created(); len(c) != 1 {
		t.Fatalf("the retry made another absorb commit: %v", c)
	}

	pw.sql(t, `UPDATE at_panels SET state = 'merged' WHERE conversation_id = $1 AND branch = 'panel/1/m1'`, pw.th.ID)
	if res := pw.lead.call("drop_group", map[string]any{"group": "g1"}); !res.Ok || strings.Contains(text(res), "absorbed") {
		t.Fatalf("drop_group of a merged group: ok=%v %s", res.Ok, text(res))
	}
	if n := pw.count(t, `SELECT count(*) FROM at_panels WHERE conversation_id = ?`, pw.th.ID); n != 2 {
		t.Fatalf("%d panel rows after dropping a merged group", n)
	}
}

// TestPanelNoCode (§4.2 step 1, §4.3 step 4, §10 test 9): candidates without commits get no panel
// branch: a landing on them is refused, a meeting on them lands nothing, and dropping a group whose
// member took it but committed nothing creates no branch and frees the member.
func TestPanelNoCode(t *testing.T) {
	pw := newPanelWorld(t)
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "research A", "main": "做", "group": "g1"})
	pw.take(t, "dev-1", "research A", "sha-main")
	callID := pw.agents["dev-1"].startCall("complete_task", `{"task_id":"t1","summary":"调研结论"}`)
	pw.pushNothing(t)
	if res := pw.agents["dev-1"].result(callID); !res.Ok {
		t.Fatalf("t1: %s", text(res))
	}
	mustRefuse(t, pw.lead.call("assign_task", map[string]any{"assignee": "dev", "instruction": "x", "main": "做", "target_branch": "panel/1/g1"}), "没有代码候选")
	pw.closingMeeting(t, "m1", "dev-2", "t1")
	pw.lead.mustCall("end_meeting", map[string]any{"meeting_id": "m1", "conclusion": "用 A", "synth": "as_is", "base": "t1", "disputes": []string{}})
	if n := pw.count(t, `SELECT count(*) FROM at_tasks WHERE conversation_id = ? AND target_branch <> ''`, pw.th.ID); n != 0 {
		t.Fatal("a meeting without code candidates assigned a landing")
	}

	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "cand B", "main": "做", "group": "g2"})
	pw.take(t, "dev-2", "cand B", "sha-main")
	pw.lead.mustCall("drop_group", map[string]any{"group": "g2"})
	pw.pushNothing(t) // the cancel push: nothing committed
	eventually(t, "the drop ends without a branch", func() bool {
		var n int
		pw.w.e.Core.Pool.Gorm(pw.w.ctx).Raw(`SELECT count(*) FROM at_panels WHERE conversation_id = ? AND state <> 'merged'`, pw.th.ID).Scan(&n)
		pw.w.e.Delivery.SettlePanels(pw.w.ctx, pw.th.ID)
		return n == 0
	})
	if _, ok := pw.gh.ref("panel/1/g2"); ok || len(pw.gh.created()) != 0 {
		t.Fatal("a drop with nothing pushed created a branch")
	}
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "plain after", "main": "做"})
}

// TestPanelDropLanded (§4.3): dropping a panel branch a landing was already mirrored onto cancels
// the landing (nothing on the branch goes on) and the empty absorb carries the thread branch's
// content, not the landing's: its commit has the thread branch's tree, the landed head as parent.
func TestPanelDropLanded(t *testing.T) {
	pw := newPanelWorld(t)
	pw.landReviewed(t)
	pw.lead.mustCall("drop_group", map[string]any{"group": "g1", "reason": "不要了"})
	if task := pw.taskRow(t, pw.th.ID, "t3"); task.Status != "cancelled" {
		t.Fatalf("the landing is %s after the drop", task.Status)
	}
	eventually(t, "the empty absorb is queued", func() bool { return pw.panel(t, "panel/1/g1").Absorb == core.AbsorbQueued })
	c := pw.gh.created()
	if len(c) != 1 || !slices.Equal(pw.gh.parentsOf(c[0]), []string{"sha-land"}) || pw.gh.treeOf(c[0]) != "tree-sha-main" {
		t.Fatalf("absorb commits %v: parents %v, tree %s", c, pw.gh.parentsOf(c[0]), pw.gh.treeOf(c[0]))
	}
	eventually(t, "the absorb merged", func() bool { return pw.panel(t, "panel/1/g1").State == core.PanelMerged })
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "plain after", "main": "做"})
}

// TestPanelPartlyMerged (§4.2 step 8): a panel branch merged in one repository but not the other
// is not merged: ending its last task leaves it open (the workers stay held) and tells the lead;
// it is merged once every repository it was queued for merged it.
func TestPanelPartlyMerged(t *testing.T) {
	pw := newPanelWorld(t)
	pw.landReviewed(t)
	for _, e := range []struct{ id, repo, status string }{{"mq_a", "o/r", "merged"}, {"mq_b", "o/r2", "cancelled"}} {
		pw.sql(t, `INSERT INTO at_merge_queue (id, thread_id, task_id, employee, repo, head_branch, head_sha, status, position)
			VALUES ($1, $2, 't3', 'dev-1', $3, 'panel/1/g1', 'sha-land', $4, 1)`, e.id, pw.th.ID, e.repo, e.status)
	}
	mustRefuse(t, pw.lead.call("drop_group", map[string]any{"group": "g1"}), "已在部分仓库合进讨论串分支")
	pw.lead.mustCall("cancel_task", map[string]any{"task_id": "t3"})
	pw.lead.expectSend("panel/1/g1 的候选还没吸收")
	if p := pw.panel(t, "panel/1/g1"); p.State != core.PanelOpen {
		t.Fatalf("a branch merged in one repository of two is %s", p.State)
	}
	mustRefuse(t, pw.lead.call("assign_task", map[string]any{"assignee": "dev-2", "instruction": "x", "main": "做"}), "未吸收")
	pw.sql(t, `INSERT INTO at_merge_queue (id, thread_id, task_id, employee, repo, head_branch, head_sha, status, position)
		VALUES ('mq_c', $1, 't3', 'dev-1', 'o/r2', 'panel/1/g1', 'sha-land', 'merged', 2)`, pw.th.ID)
	if ok, err := core.BranchMerged(pw.w.ctx, pw.w.e.Core.Pool, pw.th.ID, "panel/1/g1", false); err != nil || !ok {
		t.Fatalf("merged in both repositories: %v %v", ok, err)
	}
}

// TestPanelDropQueued (§4.3): dropping a panel branch whose landing is in the merge queue (its trial
// in CI) cancels the entry, so a green CI afterwards moves nothing; the landing's entries (one
// cancelled earlier in another repository) do not count once dropped: the absorb merging in the
// one repository it needs ends the branch.
func TestPanelDropQueued(t *testing.T) {
	pw := newPanelWorld(t)
	pw.landReviewed(t)
	pw.gh.mu.Lock()
	pw.gh.checks["sha-trial"] = []map[string]any{{"name": "verify", "status": "in_progress"}}
	pw.gh.mu.Unlock()
	pw.sql(t, `UPDATE at_tasks SET status = 'merging' WHERE conversation_id = $1 AND id = 't3'`, pw.th.ID)
	pw.sql(t, `INSERT INTO at_merge_queue (id, thread_id, task_id, employee, repo, head_branch, head_sha, trial_branch, trial_sha, status, position)
		VALUES ('mq_l', $1, 't3', 'dev-1', 'o/r', 'panel/1/g1', 'sha-land', 'mq/1/mq_l', 'sha-trial', 'ci_running', 1),
		('mq_l2', $1, 't3', 'dev-1', 'o/r2', 'panel/1/g1', 'sha-land', '', '', 'cancelled', 1)`, pw.th.ID)
	pw.gh.setRef("mq/1/mq_l", "sha-trial")
	pw.lead.mustCall("drop_group", map[string]any{"group": "g1"})
	if n := pw.count(t, `SELECT count(*) FROM at_merge_queue WHERE id = 'mq_l' AND status = 'cancelled'`); n != 1 {
		t.Fatal("the landing's entry stayed in the merge queue")
	}
	pw.gh.mu.Lock()
	delete(pw.gh.checks, "sha-trial")
	pw.gh.mu.Unlock()
	eventually(t, "the absorb merged", func() bool { return pw.panel(t, "panel/1/g1").State == core.PanelMerged })
	if sha, _ := pw.gh.ref(must(core.ThreadByID(pw.w.ctx, pw.w.e.Core.Pool, pw.th.ID)).Branch); sha == "sha-trial" || pw.taskRow(t, pw.th.ID, "t3").Status != "cancelled" {
		t.Fatalf("thread branch at %s, landing %s", sha, pw.taskRow(t, pw.th.ID, "t3").Status)
	}
	if _, ok := pw.gh.ref("mq/1/mq_l"); ok {
		t.Fatal("the cancelled entry's trial branch is left")
	}
	if code, raw := pw.b.do("POST", "/api/threads/"+pw.th.ID+"/tasks/t3/retry", nil); code != 409 || !strings.Contains(string(raw), "panel/1/g1") {
		t.Fatalf("retry of a landing on an ended panel branch: %d %s", code, raw)
	}
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "plain after", "main": "做"})
}

// taskID finds a task of the thread by its instruction.
func (pw *panelWorld) taskID(t *testing.T, instruction string) string {
	t.Helper()
	for _, x := range pw.threadTasks(t, pw.th.ID) {
		if strings.Contains(x.Instruction, instruction) {
			return x.ID
		}
	}
	t.Fatalf("no task %q", instruction)
	return ""
}

// TestPanelFollowups: a retry of a group's task once the group has a panel branch is refused; a
// synth=none drop the panel rules refuse undoes its cancellations (the meeting still ends); a
// group in several panel rows is named by the latest.
func TestPanelFollowups(t *testing.T) {
	pw := newPanelWorld(t)
	pw.candidates(t, "g1", "g2")
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "spare A", "main": "做", "group": "g1"})
	spare := pw.taskID(t, "spare A")
	pw.lead.mustCall("cancel_task", map[string]any{"task_id": spare})
	pw.sql(t, `UPDATE at_tasks SET claimed_by = '' WHERE conversation_id = $1 AND id = $2`, pw.th.ID, spare)
	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "land g1", "main": "做", "target_branch": "panel/1/g1"})
	if code, raw := pw.b.do("POST", "/api/threads/"+pw.th.ID+"/tasks/"+spare+"/retry", nil); code != 409 || !strings.Contains(string(raw), "已有汇总分支 panel/1/g1") {
		t.Fatalf("retry of a group task after its panel branch: %d %s", code, raw)
	}

	pw.lead.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "late B", "main": "做", "group": "g2"})
	pw.closingMeeting(t, "m3", "", "t1", "t2")
	pw.lead.mustCall("end_meeting", map[string]any{"meeting_id": "m3", "conclusion": "都不要", "synth": "none", "disputes": []string{}})
	if task := pw.taskRow(t, pw.th.ID, pw.taskID(t, "late B")); task.Status == "cancelled" {
		t.Fatal("a refused drop kept its cancellations")
	}
	if n := pw.count(t, `SELECT count(*) FROM at_panels WHERE conversation_id = ? AND branch = 'panel/1/m3'`, pw.th.ID); n != 0 {
		t.Fatal("a refused drop recorded a panel branch")
	}

	pw.sql(t, `INSERT INTO at_panels (conversation_id, branch, groups, state, created_at) VALUES
		($1, 'panel/1/old8', '["g8"]', 'merged', now() - interval '1 hour'), ($1, 'panel/1/new8', '["g8"]', 'open', now())`, pw.th.ID)
	mustRefuse(t, pw.lead.call("assign_task", map[string]any{"assignee": "dev", "instruction": "x", "main": "做", "group": "g8"}), "已有汇总分支 panel/1/new8")
}
