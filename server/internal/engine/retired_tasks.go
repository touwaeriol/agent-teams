package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// noticeRetiredTasks tells the lead of each thread whose open tasks migration 00830 cancelled,
// once per thread (at_task_retirements.notified_at): one thread per transaction, so a failing
// delivery leaves the others told and is retried by the next round.
func (e *Engine) noticeRetiredTasks(ctx context.Context) (string, error) {
	told := 0
	for {
		done := false
		err := e.Core.InTx(ctx, func(tx *core.Tx) error {
			r, err := core.PendingTaskRetirementForUpdate(ctx, tx)
			if errors.Is(err, core.ErrNotFound) {
				done = true
				return nil
			}
			if err != nil {
				return err
			}
			if err := e.tellRetired(ctx, tx, r); err != nil {
				return err
			}
			return core.TaskRetirementNotified(ctx, tx, r.ThreadID)
		})
		if err != nil || done {
			return toldSummary(told), err
		}
		told++
	}
}

func toldSummary(told int) string {
	if told == 0 {
		return ""
	}
	return fmt.Sprintf("told %d leads", told)
}

// tellRetired posts the notice to the thread's lead; a thread that ended meanwhile, or has no
// lead, is not told.
func (e *Engine) tellRetired(ctx context.Context, tx *core.Tx, r core.TaskRetirement) error {
	t, err := core.ThreadByID(ctx, tx, r.ThreadID)
	if err != nil || t.Status == "done" || t.Status == "failed" || t.Status == "archived" {
		return ignoreMissing(err)
	}
	ev := core.SystemEvent{Type: core.EventNotice, Title: "任务机制已下线"}
	_, err = e.Orch.PostToLead(ctx, tx, t, retiredText(t.No, r), "next", ev, nil)
	return ignoreMissing(err)
}

// retiredText is the lead's notice: the cancelled tasks, and the member branches whose pushed
// commits can be a spawn's repos.base.
func retiredText(no int, r core.TaskRetirement) string {
	text := "（平台）任务机制已下线，所有组长改用子代理。本讨论串未完成的任务 " + strings.Join(r.TaskIDs, "、") + " 已取消，请用 spawn_agent 重新派出"
	if len(r.Members) == 0 {
		return text + "。"
	}
	branches := make([]string, len(r.Members))
	for i, m := range r.Members {
		branches[i] = fmt.Sprintf("thread/%d/%s", no, m)
	}
	return text + "（成员分支 " + strings.Join(branches, "、") + " 上已推送的提交还在，可以作为 repos.base）。"
}
