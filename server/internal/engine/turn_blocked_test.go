package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/scheduler"
	"github.com/touwaeriol/agent-teams/server/internal/timers"
)

func endMemberTurn(a *fakeAgent) {
	a.event("turn_ended", func(e *protocol.SessionEvent) {
		sub, isErr, turns, ms := "success", false, 1, 10
		usage := json.RawMessage(`{"input_tokens":10,"output_tokens":5}`)
		cost := 0.01
		e.ResultSubtype, e.IsError, e.NumTurns, e.DurationMS, e.Usage, e.CostUSD = &sub, &isErr, &turns, &ms, &usage, &cost
	})
}

// TestMemberWakeUpSkipsNudgeAndBlocked: while a member has an active one-off schedule bound to its
// task (e.g. waiting on CI or a long test), ended turns neither send nudges nor mark the task blocked.
func TestMemberWakeUpSkipsNudgeAndBlocked(t *testing.T) {
	tm := startTeam(t)
	res := tm.dev.mustCall("schedule_create", map[string]any{"name": "等全量测试", "in_minutes": 20, "message": "检查测试结果"})
	id := scheduleID.FindString(text(res))

	for range scheduler.BlockAfterNudges + 1 {
		endMemberTurn(tm.dev)
	}
	ctx, cancel := context.WithTimeout(tm.w.ctx, 400*time.Millisecond)
	defer cancel()
	if f, err := tm.n.Wait(ctx, protocol.TypeSessionSend, func(f nodetest.Frame) bool {
		return tm.dev.mine(f) && strings.Contains(string(f.Body), "平台提醒")
	}); err == nil {
		t.Fatalf("member with active wake-up was nudged: %s", f.Body)
	}
	var row core.Task
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Where("conversation_id = ? AND id = 't1'", tm.thread.ID).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Status != "running" || row.Nudges != 0 {
		t.Fatalf("task with active wake-up: status=%s nudges=%d", row.Status, row.Nudges)
	}

	// Once the one-off wake-up fires (status becomes done), subsequent idle turn ends count nudges normally.
	dueNow(t, tm, id)
	fireDue(t, tm)
	tm.dev.expectSend("【定时唤醒：等全量测试】")
	if s := scheduleOf(t, tm, id); s.Status != timers.StatusDone {
		t.Fatalf("fired schedule status=%s", s.Status)
	}
	endMemberTurn(tm.dev)
	tm.dev.expectSend("[平台提醒] 任务 t1 还没有完成")
}

// TestBlockedMemberResumesOnActivity: a member marked blocked after BlockAfterNudges ended turns
// automatically returns to running with nudges=0 upon a tool call or new turn activity.
func TestBlockedMemberResumesOnActivity(t *testing.T) {
	for _, how := range []string{"turn_started", "tool_started", "mcp_tool"} {
		t.Run(how, func(t *testing.T) {
			tm := startTeam(t)
			endMemberTurn(tm.dev)
			tm.dev.expectSend("[平台提醒] 任务 t1 还没有完成")
			endMemberTurn(tm.dev)
			tm.dev.expectSend("schedule_create")
			endMemberTurn(tm.dev)
			tm.lead.expectSend("[Task t1 · dev-1 · 需要关注]")

			load := func() core.Task {
				var row core.Task
				if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Where("conversation_id = ? AND id = 't1'", tm.thread.ID).Take(&row).Error; err != nil {
					t.Fatal(err)
				}
				return row
			}
			if got := load(); got.Status != "blocked" || got.Nudges != scheduler.BlockAfterNudges {
				t.Fatalf("before activity: status=%s nudges=%d", got.Status, got.Nudges)
			}

			switch how {
			case "turn_started":
				turnStarted(tm.dev)
			case "tool_started":
				tm.dev.event("tool_started", func(e *protocol.SessionEvent) {
					tool, cat, id, sum := "Bash", "shell", "tu1", "go test ./..."
					e.Tool, e.Category, e.ToolUseID, e.Summary = &tool, &cat, &id, &sum
				})
			case "mcp_tool":
				tm.dev.mustCall("report_progress", map[string]any{"text": "继续收尾"})
			}

			eventually(t, "resumed via "+how, func() bool {
				got := load()
				return got.Status == "running" && got.Nudges == 0
			})
		})
	}
}

// TestCancelledTaskClearsResiduals: cancelling a blocked or nudged task leaves status=cancelled and
// clears nudges and wake-ups, without reviving to running when the stop notice runs a turn.
func TestCancelledTaskClearsResiduals(t *testing.T) {
	tm := startTeam(t)
	endMemberTurn(tm.dev)
	tm.dev.expectSend("[平台提醒] 任务 t1 还没有完成")
	endMemberTurn(tm.dev)
	tm.dev.expectSend("schedule_create")
	endMemberTurn(tm.dev)
	tm.lead.expectSend("[Task t1 · dev-1 · 需要关注]")

	tm.lead.mustCall("cancel_task", map[string]any{"task_id": "t1", "reason": "方案调整"})
	tm.dev.expectSend("[Task t1 · cancelled]")

	// The stop notice triggers a turn on dev-1: t1 must stay cancelled with nudges=0.
	turnStarted(tm.dev)
	endMemberTurn(tm.dev)
	eventually(t, "turn recorded", func() bool {
		var n int64
		_ = tm.w.e.Core.Pool.Gorm(tm.w.ctx).Table("at_usage").Where("thread_id = ?", tm.thread.ID).Count(&n).Error
		return n >= 4
	})

	var row core.Task
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Where("conversation_id = ? AND id = 't1'", tm.thread.ID).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Status != "cancelled" || row.Nudges != 0 || row.FinishedAt == nil {
		t.Fatalf("after cancel: status=%s nudges=%d finished_at=%v", row.Status, row.Nudges, row.FinishedAt)
	}
}

// TestBlockedTaskWakeUpDeliversAndResumes: if a task held by the member is already blocked when its
// bound wake-up fires, holds() still treats it as the member's, delivers the wake-up (not skipped),
// and transitions the task back to running with nudges=0.
func TestBlockedTaskWakeUpDeliversAndResumes(t *testing.T) {
	tm := startTeam(t)
	res := tm.dev.mustCall("schedule_create", map[string]any{"name": "检查 PR CI", "in_minutes": 20, "message": "查看 CI 状态"})
	id := scheduleID.FindString(text(res))

	// Simulate a task already in blocked (e.g. pre-existing row before upgrade).
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Table("at_tasks").
		Where("conversation_id = ? AND id = 't1'", tm.thread.ID).
		Updates(map[string]any{"status": "blocked", "nudges": 2}).Error; err != nil {
		t.Fatal(err)
	}

	dueNow(t, tm, id)
	fireDue(t, tm)
	send := tm.dev.expectSend("【定时唤醒：检查 PR CI】")
	if !strings.Contains(send.Text, "查看 CI 状态") {
		t.Fatalf("wake-up text %q", send.Text)
	}
	if send.Anchor != nil {
		t.Fatalf("wake-up cleared or overwrote session anchor: %q", *send.Anchor)
	}
	if runs := runsOf(t, tm, id); len(runs) != 1 || runs[0].Outcome != timers.RunDelivered {
		t.Fatalf("runs %+v", runs)
	}
	var row core.Task
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Where("conversation_id = ? AND id = 't1'", tm.thread.ID).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Status != "running" || row.Nudges != 0 {
		t.Fatalf("after wake-up on blocked task: status=%s nudges=%d", row.Status, row.Nudges)
	}
}

// TestMergeBlockedWakeUpSkipped: a task in status=blocked with nudges=0 (e.g. merge-queue conflict
// or cancelled entry after complete_task), or while the member already holds another running task,
// is NOT treated as held by holds(): its wake-up is skipped and the task stays blocked.
func TestMergeBlockedWakeUpSkipped(t *testing.T) {
	t.Run("nudges_zero", func(t *testing.T) {
		tm := startTeam(t)
		res := tm.dev.mustCall("schedule_create", map[string]any{"name": "合并后查 CI", "in_minutes": 60, "message": "查 CI"})
		id := scheduleID.FindString(text(res))

		// Simulate complete_task (nudges=0) followed by merge-queue block (status=blocked, nudges=0).
		if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Table("at_tasks").
			Where("conversation_id = ? AND id = 't1'", tm.thread.ID).
			Updates(map[string]any{"status": "blocked", "nudges": 0}).Error; err != nil {
			t.Fatal(err)
		}

		dueNow(t, tm, id)
		fireDue(t, tm)
		if runs := runsOf(t, tm, id); len(runs) != 1 || runs[0].Outcome != timers.RunSkipped {
			t.Fatalf("expected skipped run for nudges=0 blocked task, got %+v", runs)
		}
		if s := scheduleOf(t, tm, id); s.Status != timers.StatusCancelled {
			t.Fatalf("expected cancelled schedule, got %s", s.Status)
		}
		var row core.Task
		if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Where("conversation_id = ? AND id = 't1'", tm.thread.ID).Take(&row).Error; err != nil {
			t.Fatal(err)
		}
		if row.Status != "blocked" {
			t.Fatalf("merge-blocked task was moved to %s", row.Status)
		}
	})

	t.Run("member_holds_another_task", func(t *testing.T) {
		tm := startTeam(t)
		res := tm.dev.mustCall("schedule_create", map[string]any{"name": "旧任务唤醒", "in_minutes": 60, "message": "查旧任务"})
		id := scheduleID.FindString(text(res))

		if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Table("at_tasks").
			Where("conversation_id = ? AND id = 't1'", tm.thread.ID).
			Updates(map[string]any{"status": "blocked", "nudges": 3}).Error; err != nil {
			t.Fatal(err)
		}
		// Assign and claim a second task on dev-1 while t1 is blocked.
		tm.lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "fix conflict", "main": "做"})
		brief := tm.dev.expectSend("[Task t2")
		tm.dev.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{
			SessionID: protocol.SessionID(tm.dev.session), MsgID: brief.MsgID,
		})
		eventually(t, "t2 running", func() bool {
			t2, err := core.TaskByID(tm.w.ctx, tm.w.e.Core.Pool, tm.thread.ID, "t2")
			return err == nil && t2.Status == "running"
		})

		dueNow(t, tm, id)
		fireDue(t, tm)
		if runs := runsOf(t, tm, id); len(runs) != 1 || runs[0].Outcome != timers.RunSkipped {
			t.Fatalf("expected skipped run while member holds t2, got %+v", runs)
		}
		t1, err := core.TaskByID(tm.w.ctx, tm.w.e.Core.Pool, tm.thread.ID, "t1")
		if err != nil || t1.Status != "blocked" {
			t.Fatalf("t1 after skipped wake-up: %+v err=%v", t1, err)
		}
	})
}

// TestReportProgressResetsNudges: calling report_progress on a running task clears nudges so prior
// idle turn ends do not accumulate into an unexpected block.
func TestReportProgressResetsNudges(t *testing.T) {
	tm := startTeam(t)
	endMemberTurn(tm.dev)
	tm.dev.expectSend("[平台提醒] 任务 t1 还没有完成")
	endMemberTurn(tm.dev)
	tm.dev.expectSend("schedule_create")

	tm.dev.mustCall("report_progress", map[string]any{"text": "已完成一半测试"})
	var row core.Task
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Where("conversation_id = ? AND id = 't1'", tm.thread.ID).Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Status != "running" || row.Nudges != 0 {
		t.Fatalf("after report_progress: status=%s nudges=%d", row.Status, row.Nudges)
	}

	// Next idle ended turn starts back at nudge 1 (no schedule_create hint, not blocked).
	endMemberTurn(tm.dev)
	nudge := tm.dev.expectSend("[平台提醒] 任务 t1 还没有完成")
	if strings.Contains(nudge.Text, "schedule_create") {
		t.Fatalf("expected 1st nudge after reset, got %q", nudge.Text)
	}
}

// TestBlockedWakeUpMovesSharedMemberBack: if a shared member's task in thread #1 becomes blocked,
// the member works on thread #2's task and finishes it (staying idle in #2), and #1's wake-up then
// fires, the member is moved back to #1 (closing #2's session with switch_thread), the wake-up is
// recorded in #1 and opens a fresh #1 session carrying t1's anchor, and #1's t1 returns to running.
func TestBlockedWakeUpMovesSharedMemberBack(t *testing.T) {
	tm := sharedTeam(t)
	one, lead1 := tm.openThread(t, "One", nil)
	lead1.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "task of one", "main": "做"})
	dev1One, _ := startTask(t, tm, "dev-1", "task of one")
	res := dev1One.mustCall("schedule_create", map[string]any{"name": "回看一", "in_minutes": 30, "message": "检查讨论串一的测试"})
	id := scheduleID.FindString(text(res))

	// Simulate #1's t1 having been marked blocked by TurnEnded, freeing dev-1 for #2.
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Table("at_tasks").
		Where("conversation_id = ? AND id = 't1'", one.ID).
		Updates(map[string]any{"status": "blocked", "nudges": scheduler.BlockAfterNudges}).Error; err != nil {
		t.Fatal(err)
	}

	two, lead2 := tm.openThread(t, "Two", nil)
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "task of two", "main": "做"})
	ctx, cancel := tm.w.waitCtx()
	defer cancel()
	if _, err := tm.n.Wait(ctx, protocol.TypeSessionClose, dev1One.mine); err != nil {
		t.Fatalf("close #1 session on switch to #2: %v", err)
	}
	dev1Two, _ := startTask(t, tm, "dev-1", "task of two")
	dev1Two.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "two done"})
	lead2.expectSend("[Task t1 · dev-1 · done] two done")

	// dev-1 is now idle in #2 with a live #2 session; firing #1's wake-up must switch it back to #1.
	dueNow(t, tm, id)
	fireDue(t, tm)
	if _, err := tm.n.Wait(ctx, protocol.TypeSessionClose, dev1Two.mine); err != nil {
		t.Fatalf("close #2 session on wake-up switch back to #1: %v", err)
	}
	_, open := expectOpen(t, tm.w, tm.n, "dev-1")
	if open.Cwd != protocol.RelPath("projects/"+tm.projectID+"/threads/1/dev-1") {
		t.Fatalf("reopened cwd = %s, want thread 1", open.Cwd)
	}
	if open.FirstMessage == nil || !strings.Contains(open.FirstMessage.Text, "【定时唤醒：回看一】") {
		t.Fatalf("first message on reopened #1 session: %+v", open.FirstMessage)
	}
	if open.Anchor == nil || !strings.Contains(*open.Anchor, "[任务锚点]") || !strings.Contains(*open.Anchor, "task of one") {
		t.Fatalf("reopened #1 session anchor = %v", open.Anchor)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND content LIKE '%定时唤醒：回看一%'`, one.ID); n != 1 {
		t.Fatalf("wake-up messages in #1 = %d, want 1", n)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND content LIKE '%定时唤醒：回看一%'`, two.ID); n != 0 {
		t.Fatalf("wake-up leaked into #2 conversation: %d", n)
	}
	t1, err := core.TaskByID(tm.w.ctx, tm.w.e.Core.Pool, one.ID, "t1")
	if err != nil || t1.Status != "running" || t1.Nudges != 0 {
		t.Fatalf("#1 t1 after wake-up: %+v err=%v", t1, err)
	}
}
