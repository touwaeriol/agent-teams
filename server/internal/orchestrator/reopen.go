package orchestrator

import (
	"context"
	"fmt"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
)

// ReopenByCoordinator is Reopen's cause when the coordinator messages a finished thread.
const ReopenByCoordinator = "coordinator"

// ReopenByParent is Reopen's cause when the parent thread's lead messages its finished subthread.
const ReopenByParent = "parent"

// ReopenBySchedule is Reopen's cause when a scheduled task wakes a finished thread's lead.
const ReopenBySchedule = "schedule"

// Reopen puts a finished (done or failed) thread back to work. An archived thread is refused
// (ErrArchived): it is unarchived first, which keeps it finished, then reopened. No session
// starts here: the lead resumes its old conversation (SDK session id, recap when the node lost
// it) with the next message; its sub-agent runs restart when it messages or spawns them.
//
// The status goes back to running (queued when the user's running-thread limit is reached),
// the old summary moves into a note in the thread chat and is cleared and finished_at is cleared.
// Pull requests that are merged or closed are
// history: their rows lose the PR so open_pr opens a new one and finish works again. A
// repository whose PR merged also forgets its thread branch, and that branch is deleted on the
// host after the commit (its work is in the base): new work cuts the thread branch again from
// the updated base. A closed (unmerged) PR keeps its branch and its commits.
// The coordinator is told "[Thread #n · 标题 · running] 用户重新打开了任务 #n。", unless it
// reopened the thread itself (ReopenByCoordinator).
func (o *Orchestrator) Reopen(ctx context.Context, tx *core.Tx, t core.Thread, cause string) error {
	next, err := o.reopenThread(ctx, tx, t, cause)
	if err != nil || next == "" || cause == ReopenByCoordinator || cause == ReopenBySchedule || cause == ReopenByParent {
		// The coordinator reopened it itself (message_thread), or the coordinator's or user's own
		// scheduled task did: telling the coordinator again costs it a turn.
		return err
	}
	if err := tx.Savepoint(ctx, func(sub *core.Tx) error { return o.notifyCoordinator(ctx, sub, t, next, reopenedLine(t)) }); err != nil {
		o.log.Warn("notify coordinator", "thread_id", t.ID, "status", next, "err", err)
	}
	return nil
}

// reopenedLine is the line the coordinator is told about a thread the user reopened.
func reopenedLine(t core.Thread) string {
	return fmt.Sprintf("用户重新打开了任务 #%d。", t.No)
}

// reopenThread is Reopen without telling the coordinator; it returns the new status ("": the thread is still
// going, nothing to reopen).
func (o *Orchestrator) reopenThread(ctx context.Context, tx *core.Tx, t core.Thread, cause string) (string, error) {
	if t.Status == "archived" {
		return "", ErrArchived
	}
	if !core.ThreadEnded(t.Status) {
		return "", nil
	}
	merged, err := o.forgetFinishedPRs(ctx, tx, t)
	if err != nil {
		return "", err
	}
	if err := o.reopenNote(ctx, tx, t, cause); err != nil {
		return "", err
	}
	if err := core.UpdateThread(ctx, tx, t.ID, map[string]any{"summary": "", "finished_at": nil, "done_pending_at": nil, "finish_nudged_at": nil, "finish_escalated_at": nil,
		"stall_nudged_at": nil, "stalled_at": nil}); err != nil {
		return "", err
	}
	next := "running"
	if free, err := o.threadSlotFree(ctx, tx, t.UserID); err != nil {
		return "", err
	} else if !free {
		next = "queued"
	}
	if err := o.setStatus(ctx, tx, t, next, ""); err != nil {
		return "", err
	}
	if len(merged) > 0 {
		tx.AfterCommit(func(ctx context.Context) { o.DeleteThreadBranches(context.WithoutCancel(ctx), t, merged) })
	}
	return next, nil
}

// forgetFinishedPRs clears the merged and closed pull requests of a thread (rows and the
// thread's first-PR columns) and returns the repositories whose PR merged: their thread branch
// is forgotten too, so the next delivery cuts it again from the updated base.
func (o *Orchestrator) forgetFinishedPRs(ctx context.Context, tx *core.Tx, t core.Thread) ([]string, error) {
	repos, err := core.ThreadRepos(ctx, tx, t.ID)
	if err != nil {
		return nil, err
	}
	var merged []string
	for _, r := range repos {
		if r.PRNumber == nil || (r.PRState != "merged" && r.PRState != "closed") {
			continue
		}
		set := map[string]any{"pr_number": nil, "pr_url": nil, "pr_state": ""}
		if r.PRState == "merged" {
			set["branch_created"] = false
			merged = append(merged, r.Repo)
		}
		if err := core.UpdateThreadRepo(ctx, tx, t.ID, r.Repo, set); err != nil {
			return nil, err
		}
	}
	if t.PRState == "merged" || t.PRState == "closed" || t.PRNumber != nil {
		left, err := core.ThreadRepos(ctx, tx, t.ID)
		if err != nil {
			return nil, err
		}
		set := map[string]any{"pr_number": nil, "pr_url": nil, "pr_state": ""}
		for _, r := range left {
			if r.PRNumber != nil { // an open PR survives (failed thread): it stays the thread's first PR
				set = map[string]any{"pr_number": *r.PRNumber, "pr_url": r.PRURL, "pr_state": r.PRState}
				break
			}
		}
		if err := core.UpdateThread(ctx, tx, t.ID, set); err != nil {
			return nil, err
		}
	}
	return merged, nil
}

// reopenNote records the reopening in the thread chat, keeping the old summary there.
func (o *Orchestrator) reopenNote(ctx context.Context, tx *core.Tx, t core.Thread, cause string) error {
	text := "用户重新打开了任务。"
	switch cause {
	case "message":
		text = "用户发来新消息，任务重新打开。"
	case ReopenByCoordinator:
		text = "统筹发来新消息，任务重新打开。"
	case ReopenBySchedule:
		text = "定时任务到点，任务重新打开。"
	case ReopenByParent:
		text = "父任务的组长发来新消息，任务重新打开。"
	}
	meta := map[string]any{"reopened": true, "from": t.Status}
	if s := strings.TrimSpace(t.Summary); s != "" {
		text += "\n\n之前的总结：\n" + s
		meta["previous_summary"] = s
	}
	m, err := core.InsertMessage(ctx, tx, core.NewMessage{ConversationID: t.ID, Role: "system", Author: "platform", Kind: "note",
		Content: text, Meta: meta})
	if err != nil {
		return err
	}
	return tx.EmitMessage(ctx, t.ProjectID, &t.ID, m)
}

// DeleteThreadBranches removes a thread's merged (or absorbed) branches on the host, so the next
// delivery creates them again from the updated base. Failures are logged: a branch left behind
// would be reused by EnsureThreadBranch, so the warning names it.
func (o *Orchestrator) DeleteThreadBranches(ctx context.Context, t core.Thread, slugs []string) {
	if o.gh == nil {
		return
	}
	p, err := o.Project(ctx, t.ProjectID)
	if err != nil {
		return
	}
	repos := o.Repos(ctx, p)
	for _, slug := range slugs {
		r, ok := ghops.Find(repos, slug)
		if !ok {
			continue
		}
		if err := o.gh.DeleteRef(ctx, r, t.Branch); err != nil {
			o.log.Warn("delete merged thread branch", "thread_id", t.ID, "repo", slug, "branch", t.Branch, "err", err)
		}
	}
}
