package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// retireTasks finishes the task mechanism's retirement after migration 00830: the resident member
// sessions are closed, and each affected lead is told. Every round may run again harmlessly.
func (e *Engine) retireTasks(ctx context.Context) (string, error) {
	closed, err := e.closeMemberSessions(ctx)
	if err != nil {
		return "", err
	}
	told, err := e.noticeRetiredTasks(ctx)
	return retiredSummary(closed, told), err
}

// closeMemberSessions closes the members' sessions still open: no task will reach them again.
func (e *Engine) closeMemberSessions(ctx context.Context) (int, error) {
	n := 0
	err := e.Core.InTx(ctx, func(tx *core.Tx) error {
		list, err := core.LiveMemberSessions(ctx, tx)
		if err != nil {
			return err
		}
		for _, s := range list {
			if err := e.Orch.CloseSession(ctx, tx, s, string(protocol.SessionCloseReasonEmployeeRemoved)); err != nil {
				return err
			}
		}
		n = len(list)
		return nil
	})
	return n, err
}

// noticeRetiredTasks tells the lead of each thread whose open tasks migration 00830 cancelled,
// once per thread (at_task_retirements.notified_at): one thread per transaction, so a failing
// delivery leaves the others told and is retried by the next round.
func (e *Engine) noticeRetiredTasks(ctx context.Context) (int, error) {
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
			return told, err
		}
		told++
	}
}

func retiredSummary(closed, told int) string {
	var parts []string
	if closed > 0 {
		parts = append(parts, fmt.Sprintf("closed %d member sessions", closed))
	}
	if told > 0 {
		parts = append(parts, fmt.Sprintf("told %d leads", told))
	}
	return strings.Join(parts, ", ")
}

// tellRetired posts the notice to the thread's lead; a thread that ended meanwhile, or has no
// lead, is not told.
func (e *Engine) tellRetired(ctx context.Context, tx *core.Tx, r core.TaskRetirement) error {
	t, err := core.ThreadByID(ctx, tx, r.ThreadID)
	if err != nil || core.ThreadEnded(t.Status) {
		return ignoreMissing(err)
	}
	ev := core.SystemEvent{Type: core.EventNotice, Title: "旧任务机制已下线"}
	_, err = e.Orch.PostToLead(ctx, tx, t, retiredText(t.No, r), "next", ev, nil)
	return ignoreMissing(err)
}

// retiredText is the lead's notice: the cancelled tasks, and the member branches whose pushed
// commits can be a spawn's repos.base.
func retiredText(no int, r core.TaskRetirement) string {
	text := "（平台）旧任务机制已下线，所有组长改用子代理。本任务未完成的旧任务 " + strings.Join(r.TaskIDs, "、") + " 已取消，请用 spawn_agent 重新派出"
	if len(r.Members) == 0 {
		return text + "。"
	}
	branches := make([]string, len(r.Members))
	for i, m := range r.Members {
		branches[i] = fmt.Sprintf("thread/%d/%s", no, m)
	}
	return text + "（成员分支 " + strings.Join(branches, "、") + " 上已推送的提交还在，可以作为 repos.base）。"
}
