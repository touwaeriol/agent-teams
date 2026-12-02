package delivery

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/scheduler"
)

// Panel branches (#93 §4.2, §4.3, §4.5): the remote side. The rows are written in the transactions
// that assign a landing task or drop a group (scheduler/panel.go); here, after the commit and on
// every tick until done, the branch is created (ready), an empty absorb is made and queued, a
// landing task's push is checked and mirrored onto the panel branch, and a merge ends the branch.
// Remote calls never run in a transaction that holds rows; they are idempotent, and a failure is
// retried by the next pass.

// PushWaitMax is how long an empty absorb waits for the pushes of the candidates it cancelled.
const PushWaitMax = 2 * time.Minute

// maxPanelBackoff caps the wait between two tries of a failing panel branch.
const maxPanelBackoff = 30 * time.Minute

// panelState is what the engine remembers of a panel branch between passes.
type panelState struct {
	busy      bool      // a pass works on it now
	next      time.Time // no retry before
	waitSince time.Time // first pass that found cancelled candidates' pushes out
}

// panels keeps panelState by thread and branch.
type panels struct {
	mu sync.Mutex
	m  map[string]*panelState
}

func (ps *panels) take(p core.Panel, force bool, now time.Time) (*panelState, bool) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.m == nil {
		ps.m = map[string]*panelState{}
	}
	k := core.GroupKey(p.ConversationID, p.Branch)
	st := ps.m[k]
	if st == nil {
		st = &panelState{}
		ps.m[k] = st
	}
	if st.busy || (!force && now.Before(st.next)) {
		return st, false
	}
	st.busy = true
	return st, true
}

func (ps *panels) done(st *panelState) {
	ps.mu.Lock()
	st.busy = false
	ps.mu.Unlock()
}

// SettlePanels does the remote work left on a thread's panel branches now (after the commit that
// asked for it; a repeated drop_group retries at once).
func (e *Engine) SettlePanels(ctx context.Context, threadID string) {
	e.settlePanels(ctx, threadID, true)
}

// panelTick retries the panel branches with remote work left, each after its backoff.
func (e *Engine) panelTick(ctx context.Context) { e.settlePanels(ctx, "", false) }

func (e *Engine) settlePanels(ctx context.Context, threadID string, force bool) {
	pending, err := core.PendingPanels(ctx, e.core.Pool, threadID)
	if err != nil {
		e.log.Warn("panel branches", "err", err)
		return
	}
	for _, p := range pending {
		st, ok := e.panels.take(p, force, e.now())
		if !ok {
			continue
		}
		e.settlePanel(ctx, p, st)
		e.panels.done(st)
	}
}

func (e *Engine) settlePanel(ctx context.Context, p core.Panel, st *panelState) {
	t, err := core.ThreadByID(ctx, e.core.Pool, p.ConversationID)
	if err != nil {
		return
	}
	_, repos, err := e.reposOf(ctx, t.ProjectID)
	switch {
	case err != nil:
	case p.Absorb == core.AbsorbPending:
		err = e.absorbEmpty(ctx, t, p, repos, st)
	case !p.Ready:
		err = e.makePanel(ctx, t, p, repos)
	}
	if err != nil {
		e.panelFailed(ctx, t, p, st, err)
	}
}

// makePanel creates the branch and marks it ready.
func (e *Engine) makePanel(ctx context.Context, t core.Thread, p core.Panel, repos []ghops.Repo) error {
	if err := e.createPanel(ctx, t, p, repos); err != nil {
		return err
	}
	return e.panelReady(ctx, t, p)
}

// createPanel creates the panel branch in every repository at the thread branch's head (the
// base branch's before anything was merged); an existing branch counts as created.
func (e *Engine) createPanel(ctx context.Context, t core.Thread, p core.Panel, repos []ghops.Repo) error {
	for _, r := range repos {
		if _, err := e.gh.RefSHA(ctx, r, p.Branch); err == nil {
			continue
		}
		start, err := e.gh.RefSHA(ctx, r, e.threadRef(ctx, t, r))
		if err != nil {
			return fmt.Errorf("%s：读讨论串分支：%w", r.Slug, err)
		}
		if err := e.gh.CreateRef(ctx, r, p.Branch, start); err != nil {
			return fmt.Errorf("%s：%w", r.Slug, err)
		}
	}
	return nil
}

// threadRef is the thread branch of a repository, or its base branch while the thread branch
// does not exist yet (it is created lazily by the first merge).
func (e *Engine) threadRef(ctx context.Context, t core.Thread, r ghops.Repo) string {
	if _, err := e.gh.RefSHA(ctx, r, t.Branch); ghops.Status(err) == http.StatusNotFound {
		return e.orch.BaseFor(ctx, e.core.Pool, t, r)
	}
	return t.Branch
}

// panelReady marks the branch created: its landing tasks become claimable.
func (e *Engine) panelReady(ctx context.Context, t core.Thread, p core.Panel) error {
	err := e.core.InTx(ctx, func(tx *core.Tx) error {
		return core.UpdatePanel(ctx, tx, p, map[string]any{"ready": true, "remote_err": ""})
	})
	if err == nil {
		e.sched.Kick(ctx, t.ProjectID)
	}
	return err
}

// panelFailed records a remote failure (only for the note and the backoff) and tells the lead
// once: when the branch could not be created the first time, when the empty absorb failed three
// times. The rows of the work it failed stay as they are: the next pass tries again.
func (e *Engine) panelFailed(ctx context.Context, t core.Thread, p core.Panel, st *panelState, cause error) {
	attempts := p.Attempts + 1
	st.next = e.now().Add(min(time.Duration(1<<min(p.Attempts, 5))*time.Minute, maxPanelBackoff))
	what, tell := "建立失败", p.RemoteErr == ""
	if p.Ready {
		what, tell = "空吸收失败", attempts == 3
	}
	err := e.core.InTx(ctx, func(tx *core.Tx) error {
		if err := core.UpdatePanel(ctx, tx, p, map[string]any{"remote_err": clip(cause.Error(), 500), "attempts": attempts}); err != nil || !tell {
			return err
		}
		return e.sched.NotifyLead(ctx, tx, t, fmt.Sprintf("[Panel · %s] %s%s：%s。平台会自动重试；要立即重试，可以再调一次 drop_group（空吸收时）。",
			p.Branch, p.Branch, what, clip(cause.Error(), 300)))
	})
	if err != nil {
		e.log.Warn("panel branch failure", "branch", p.Branch, "err", err)
	}
}

// absorbHead is a candidate's head the panel branch must absorb: a member branch of the groups'
// workers whose remote head is not in the thread branch.
type absorbHead struct {
	Member, SHA string
	Repo        ghops.Repo
}

// absorbSet (§4.3) reads, for every member who took a candidate of the groups (by claimed_by,
// whatever the task's state, whether it recorded a push or not), its member branch head in each
// repository; heads already in the thread branch are left out.
func (e *Engine) absorbSet(ctx context.Context, q core.DB, t core.Thread, groups []string, repos []ghops.Repo) ([]absorbHead, error) {
	workers, err := core.GroupWorkers(ctx, q, t.ID, groups)
	if err != nil || len(workers) == 0 {
		return nil, err
	}
	var out []absorbHead
	for _, r := range repos {
		base := e.threadRef(ctx, t, r)
		for _, m := range workers {
			head, err := e.gh.RefSHA(ctx, r, orchestrator.MemberBranch(t.No, m))
			if ghops.Status(err) == http.StatusNotFound {
				continue
			}
			if err != nil {
				return nil, err
			}
			in, err := e.gh.IsAncestor(ctx, r, head, base)
			if err != nil {
				return nil, err
			}
			if !in {
				out = append(out, absorbHead{Member: m, SHA: head, Repo: r})
			}
		}
	}
	return out, nil
}

// absorbEmpty makes the empty absorb of a dropped panel branch (§4.3, §4.5): ① wait (at most
// PushWaitMax) for the pushes of the candidates the drop cancelled, ② the absorb set (empty: the
// branch ends without being created), ③ the branch when it is not there yet, then per
// repository a commit with the thread branch's tree whose parents are its head and the heads not
// in it yet (absorbInto), fast-forwarded onto the branch, ④ a platform task queues the branch for merging. Nothing
// to absorb: the branch ends at once.
func (e *Engine) absorbEmpty(ctx context.Context, t core.Thread, p core.Panel, repos []ghops.Repo, st *panelState) error {
	e.deleteTrials(ctx, t, p, repos)
	if wait, err := e.pushesOut(ctx, t, p, st); err != nil || wait {
		return err
	}
	heads, err := e.absorbSet(ctx, e.core.Pool, t, p.Groups, repos)
	if err != nil {
		return err
	}
	if len(heads) == 0 { // nothing to absorb: no branch, no merge
		return e.core.InTx(ctx, func(tx *core.Tx) error { return e.queueAbsorb(ctx, tx, t, p, nil) })
	}
	if !p.Ready {
		if err := e.makePanel(ctx, t, p, repos); err != nil {
			return err
		}
	}
	pushed := map[string]string{}
	for _, r := range repos {
		sha, err := e.absorbInto(ctx, t, r, p, headsIn(heads, r))
		if err != nil {
			return fmt.Errorf("%s：%w", r.Slug, err)
		}
		if sha != "" {
			pushed[r.Slug] = sha
		}
	}
	return e.core.InTx(ctx, func(tx *core.Tx) error { return e.queueAbsorb(ctx, tx, t, p, pushed) })
}

// deleteTrials deletes the trial branches the drop's cancelled entries left (a missing one counts
// as deleted; a failure is only logged).
func (e *Engine) deleteTrials(ctx context.Context, t core.Thread, p core.Panel, repos []ghops.Repo) {
	entries, err := core.CancelledTrials(ctx, e.core.Pool, t.ID, p.Branch)
	if err != nil {
		e.log.Warn("delete trial branches", "branch", p.Branch, "err", err)
	}
	for _, m := range entries {
		i := slices.IndexFunc(repos, func(r ghops.Repo) bool { return r.Slug == m.Repo })
		if i < 0 {
			continue
		}
		if err := e.gh.DeleteRef(ctx, repos[i], m.TrialBranch); err != nil {
			e.log.Warn("delete trial branch", "branch", m.TrialBranch, "err", err)
		}
	}
}

func headsIn(heads []absorbHead, r ghops.Repo) []string {
	var out []string
	for _, h := range heads {
		if h.Repo.Slug == r.Slug {
			out = append(out, h.SHA)
		}
	}
	return out
}

// pushesOut: the drop cancelled candidates whose last push has not reported yet, and PushWaitMax
// has not passed since this was first seen: the pass waits.
func (e *Engine) pushesOut(ctx context.Context, t core.Thread, p core.Panel, st *panelState) (bool, error) {
	n, err := core.PendingPushes(ctx, e.core.Pool, t.ID, p.Groups)
	if err != nil || n == 0 {
		return false, err
	}
	if st.waitSince.IsZero() {
		st.waitSince = e.now()
	}
	return e.now().Sub(st.waitSince) < PushWaitMax, nil
}

// absorbInto makes the panel branch of a repository contain heads without bringing any content
// into the thread branch, and returns its head ("" when there was nothing to absorb there): a
// commit with the thread branch's tree whose parents are the panel head, the thread branch head
// and the heads not in the panel yet. So what a landing mirrored onto a dropped branch never
// merges. A retry after a fast-forward that went through (every head in it, the thread's
// content) makes no second commit.
func (e *Engine) absorbInto(ctx context.Context, t core.Thread, r ghops.Repo, p core.Panel, heads []string) (string, error) {
	if len(heads) == 0 {
		return "", nil
	}
	head, err := e.gh.RefSHA(ctx, r, p.Branch)
	if err != nil {
		return "", err
	}
	base, err := e.gh.RefSHA(ctx, r, e.threadRef(ctx, t, r))
	if err != nil {
		return "", err
	}
	parents, err := e.notIn(ctx, r, head, append([]string{base}, heads...))
	if err != nil {
		return "", err
	}
	if len(parents) == 0 {
		if same, err := e.gh.SameTree(ctx, r, head, base); err != nil || same {
			return head, err
		}
	}
	sha, err := e.gh.CreateCommit(ctx, r, base, append([]string{head}, parents...), "absorb the candidates of "+p.Branch+" (no content change)")
	if err != nil {
		return "", err
	}
	return sha, e.gh.UpdateRef(ctx, r, p.Branch, sha, false)
}

// notIn are the heads (once each) not in the history of commit.
func (e *Engine) notIn(ctx context.Context, r ghops.Repo, commit string, heads []string) ([]string, error) {
	var out []string
	for _, h := range heads {
		in, err := e.gh.IsAncestor(ctx, r, h, commit)
		if err != nil {
			return nil, err
		}
		if !in && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return out, nil
}

// queueAbsorb is step ④: under the thread's panel lock and the row's, still pending, a platform
// task carries the absorb into the merge queue; with nothing absorbed the branch ends at once.
func (e *Engine) queueAbsorb(ctx context.Context, tx *core.Tx, t core.Thread, p core.Panel, pushed map[string]string) error {
	if err := core.LockPanels(ctx, tx, t.ID); err != nil {
		return err
	}
	p, err := core.LockPanel(ctx, tx, t.ID, p.Branch)
	if err != nil || p.Absorb != core.AbsorbPending {
		return ignoreMissing(err) // the other of a tick and a repeated drop_group queued it
	}
	if len(pushed) == 0 {
		e.kickAfter(tx, t.ProjectID)
		return core.UpdatePanel(ctx, tx, p, map[string]any{"state": core.PanelMerged, "absorb": "", "remote_err": ""})
	}
	task, err := core.InsertTask(ctx, tx, core.NewTask{Thread: t, Kind: "work", CreatedBy: "platform", TargetBranch: p.Branch,
		Instruction: "吸收候选（无内容变化）：" + p.Branch})
	if err != nil {
		return err
	}
	if task, err = core.UpdateTask(ctx, tx, task, map[string]any{"status": "review", "claimed_by": "platform", "branch": p.Branch,
		"pushed": pushed}); err != nil {
		return err
	}
	if _, _, err := e.Enqueue(ctx, tx, t, task, MergeRequest{}); err != nil {
		return err
	}
	return core.UpdatePanel(ctx, tx, p, map[string]any{"absorb": core.AbsorbQueued, "remote_err": ""})
}

func (e *Engine) kickAfter(tx *core.Tx, projectID string) {
	tx.AfterCommit(func(ctx context.Context) { e.sched.Kick(ctx, projectID) })
}

// errLanding refuses a landing task's complete_task; the task stays as it was.
func errLanding(format string, a ...any) error {
	return fmt.Errorf("%w：%s", scheduler.ErrTaskState, fmt.Sprintf(format, a...))
}

// MirrorPanel (§4.2 step 4; outside any transaction): every candidate head of the panel's groups
// must be in the pushed head of its repository, then the panel branch fast-forwards to it.
func (e *Engine) MirrorPanel(ctx context.Context, threadID, taskID string, pushed map[string]string) error {
	t, err := core.ThreadByID(ctx, e.core.Pool, threadID)
	if err != nil {
		return err
	}
	task, err := core.TaskByID(ctx, e.core.Pool, threadID, taskID)
	if err != nil {
		return err
	}
	p, err := core.PanelByBranch(ctx, e.core.Pool, t.ID, task.TargetBranch)
	switch {
	case err != nil:
		return errLanding("汇总分支 %s 不存在", task.TargetBranch)
	case p.Ended():
		return errLanding("汇总分支 %s 已结束（%s），不能再落地", p.Branch, p.State)
	}
	_, repos, err := e.reposOf(ctx, t.ProjectID)
	if err != nil {
		return err
	}
	if n, err := core.PendingPushes(ctx, e.core.Pool, t.ID, p.Groups); err != nil || n > 0 {
		return cmp.Or(err, errLanding("候选还有 %d 次推送没回报，过一会儿再 complete_task", n))
	}
	heads, err := e.absorbSet(ctx, e.core.Pool, t, p.Groups, repos)
	if err != nil {
		return errLanding("平台暂时读不了候选分支（%v），请稍后重新 complete_task", err)
	}
	for _, r := range repos { // every repository checked before any branch moves
		if err := e.checkAbsorbed(ctx, t, r, pushed[r.Slug], heads); err != nil {
			return err
		}
	}
	for _, r := range repos {
		if err := e.movePanel(ctx, r, p, pushed[r.Slug]); err != nil {
			return err
		}
	}
	return nil
}

// checkAbsorbed: the pushed head of a repository holds every candidate head of the panel there.
func (e *Engine) checkAbsorbed(ctx context.Context, t core.Thread, r ghops.Repo, head string, heads []absorbHead) error {
	var missing []string
	for _, h := range heads {
		if h.Repo.Slug != r.Slug {
			continue
		}
		in := false
		if head != "" {
			var err error
			if in, err = e.gh.IsAncestor(ctx, r, h.SHA, head); err != nil {
				return errLanding("平台暂时检查不了吸收情况（%v），请稍后重新 complete_task", err)
			}
		}
		if !in {
			missing = append(missing, absorbCommands(t, h))
		}
	}
	if len(missing) > 0 {
		return errLanding("仓库 %s 还没吸收全部候选，先把它们合进你的分支（采纳的正常 merge，不采纳的用 -s ours），推送后再 complete_task：\n%s",
			r.Slug, strings.Join(missing, "\n"))
	}
	return nil
}

// movePanel fast-forwards the panel branch of a repository to the landing's pushed head.
func (e *Engine) movePanel(ctx context.Context, r ghops.Repo, p core.Panel, head string) error {
	if head == "" {
		return nil
	}
	err := e.gh.UpdateRef(ctx, r, p.Branch, head, false)
	switch {
	case ghops.Status(err) == http.StatusUnprocessableEntity:
		return errLanding("%s 已经被别的落地任务推进，不能快进：先 git fetch origin %s，再 git merge origin/%s，推送后重新 complete_task",
			p.Branch, p.Branch, p.Branch)
	case err != nil:
		return errLanding("平台暂时推不了汇总分支 %s（%v），请稍后重新 complete_task", p.Branch, err)
	}
	return nil
}

func absorbCommands(t core.Thread, h absorbHead) string {
	branch := orchestrator.MemberBranch(t.No, h.Member)
	return fmt.Sprintf("git fetch origin %s\ngit merge origin/%s   # 或不采纳：git merge -s ours origin/%s -m \"absorb %s\"",
		branch, branch, branch, h.Member)
}

// deletePanelBranches deletes a thread's panel branches when it ends (a missing branch counts as deleted).
func (e *Engine) deletePanelBranches(ctx context.Context, t core.Thread, ps []core.Panel, repos []ghops.Repo) {
	for _, r := range repos {
		for _, p := range ps {
			if err := e.gh.DeleteRef(ctx, r, p.Branch); err != nil {
				e.log.Warn("delete panel branch", "thread_id", t.ID, "repo", r.Slug, "branch", p.Branch, "err", err)
			}
		}
	}
}

// CheckCandidates (enqueue_merge; outside any transaction): the task's branch head must not carry a
// candidate of the groups not absorbed yet (a head of the absorb set in its history).
func (e *Engine) CheckCandidates(ctx context.Context, t core.Thread, task core.Task, groups []string) error {
	_, repos, err := e.reposOf(ctx, t.ProjectID)
	if err != nil {
		return err
	}
	heads, err := e.absorbSet(ctx, e.core.Pool, t, groups, repos)
	if err != nil {
		return errLanding("平台暂时读不了候选分支（%v），请稍后再 enqueue_merge", err)
	}
	for _, h := range heads {
		head, err := e.taskHead(ctx, task, h.Repo)
		if err != nil || head == "" {
			return err
		}
		carries, err := e.gh.IsAncestor(ctx, h.Repo, h.SHA, head)
		if err != nil {
			return errLanding("平台暂时检查不了候选（%v），请稍后再 enqueue_merge", err)
		}
		if carries {
			return fmt.Errorf("%w：%s 的分支里带着未会审的候选（组 %s，%s 的 %s），等它的汇总分支合并后再入队",
				scheduler.ErrGroupRule, task.ClaimedBy, strings.Join(groups, "、"), h.Member, h.SHA)
		}
	}
	return nil
}

// taskHead is the commit a task would merge in a repository: what it pushed, else its branch head
// ("" when the branch is not there).
func (e *Engine) taskHead(ctx context.Context, task core.Task, r ghops.Repo) (string, error) {
	if sha := task.Pushed[r.Slug]; sha != "" {
		return sha, nil
	}
	sha, err := e.gh.RefSHA(ctx, r, task.Branch)
	if ghops.Status(err) == http.StatusNotFound {
		return "", nil
	}
	return sha, err
}
