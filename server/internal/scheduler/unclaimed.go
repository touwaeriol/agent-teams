package scheduler

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/status"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// DefaultUnclaimedAfter is how long a ready pending task may stay unclaimed before the sweep
// tells the thread's lead once why nobody picked it up.
const DefaultUnclaimedAfter = 10 * time.Minute

func (s *Scheduler) unclaimedAfter() time.Duration {
	if s.UnclaimedAfter > 0 {
		return s.UnclaimedAfter
	}
	return DefaultUnclaimedAfter
}

// ClaimForComplete claims a ready, unclaimed pending task when the idle member it was explicitly
// assigned to (or reserved for) calls complete_task directly (for example after the lead messaged
// it before a scheduling pass delivered the brief). Generic pooled tasks are not auto-claimed here
// so a typo in task_id cannot complete someone else's queued work.
func (s *Scheduler) ClaimForComplete(ctx context.Context, tx *core.Tx, t core.Thread, emp core.Employee, taskID string) (core.Task, bool, error) {
	if emp.Tier != "member" || !t.Active() {
		return core.Task{}, false, nil
	}
	if err := core.LockProject(ctx, tx, t.ProjectID); err != nil {
		return core.Task{}, false, err
	}
	m, err := core.TryLockEmployee(ctx, tx, emp.ID)
	if err != nil || !m.Active {
		return core.Task{}, false, ignoreMissing(err)
	}
	if _, err := core.CurrentTaskOf(ctx, tx, m); !errors.Is(err, core.ErrNotFound) {
		return core.Task{}, false, ignoreMissing(err)
	}
	resolved, err := core.EmployeeByName(ctx, tx, t.ProjectID, &t.ID, m.Name)
	if err != nil || resolved.ID != m.ID {
		return core.Task{}, false, ignoreMissing(err)
	}
	task, err := core.LockTask(ctx, tx, t.ID, taskID)
	if err != nil || !claimableOnComplete(t, m, task) {
		return core.Task{}, false, ignoreMissing(err)
	}
	if m, err = s.orch.MoveToThread(ctx, tx, m, t.ID); err != nil {
		return core.Task{}, false, err
	}
	task, err = core.UpdateTask(ctx, tx, task, core.WithAttemptReset(map[string]any{
		"status": "running", "claimed_by": m.Name, "claimed_at": time.Now().UTC(),
		"branch": orchestrator.MemberBranch(t.No, m.Name), "nudges": 0,
		"sync": map[string]core.TaskSync{}, "sync_pending": 0, "sync_round": "", "compact_id": "", "wait_since": nil,
	}))
	if err != nil {
		return task, false, err
	}
	if err := tx.EmitTask(ctx, task); err != nil {
		return task, false, err
	}
	if err := tx.EmitActivity(ctx, t.ProjectID, &t.ID, m.Name, msg.T("领取 {task}：{instruction}", "task", task.ID, "instruction", clip(task.Instruction, 80))); err != nil {
		return task, false, err
	}
	if s.status != nil {
		tx.AfterCommit(func(ctx context.Context) {
			s.status.Observe(ctx, m.ID, status.Observation{Kind: status.Claimed, Cause: "task.claimed:" + task.ID,
				TaskID: task.ID, TaskKind: task.Kind})
		})
	}
	return task, true, nil
}

func claimableOnComplete(t core.Thread, m core.Employee, task core.Task) bool {
	if task.Status != "pending" || task.ClaimedBy != "" || task.ReadyAt == nil || task.Role != m.Role {
		return false
	}
	if !isGateTask(task) && len(t.OnlyRoles) > 0 && !slices.Contains(t.OnlyRoles, m.Role) {
		return false
	}
	if Named(task) {
		return task.Assignee == m.Name
	}
	return task.ReservedFor == m.Name
}

type overdueTask struct {
	ConversationID string
	ID             string
	ProjectID      string
}

// sweepUnclaimed finds pending, ready tasks that stayed unclaimed past UnclaimedAfter even after
// the sweep's Schedule pass, kicks their projects and notifies each thread's lead once.
func (s *Scheduler) sweepUnclaimed(ctx context.Context) {
	wait := s.unclaimedAfter()
	cutoff := time.Now().Add(-wait)
	var rows []overdueTask
	err := store.Raw(ctx, s.core.Pool, `SELECT t.conversation_id, t.id, th.project_id
		FROM at_tasks t JOIN at_threads th ON th.id = t.thread_id
		WHERE t.status = 'pending' AND `+core.TaskReady+` AND t.ready_at <= $1 AND `+core.ClaimingThread+`
		AND NOT EXISTS (SELECT 1 FROM at_messages m WHERE m.conversation_id = t.conversation_id
			AND m.author = 'platform' AND m.meta->>'unclaimed_task' = t.id AND m.created_at >= t.ready_at)
		ORDER BY t.ready_at, t.created_at`, cutoff).Scan(&rows).Error
	if err != nil {
		s.log.Warn("unclaimed sweep", "err", err)
		return
	}
	kicked := map[string]bool{}
	for _, r := range rows {
		if !kicked[r.ProjectID] {
			kicked[r.ProjectID] = true
			s.Kick(ctx, r.ProjectID)
		}
		if err := s.notifyUnclaimed(ctx, r, wait); err != nil {
			s.log.Warn("notify unclaimed task", "thread_id", r.ConversationID, "task_id", r.ID, "err", err)
		}
	}
}

func (s *Scheduler) notifyUnclaimed(ctx context.Context, r overdueTask, wait time.Duration) error {
	return s.core.InTx(ctx, func(tx *core.Tx) error {
		if err := core.LockProject(ctx, tx, r.ProjectID); err != nil {
			return err
		}
		th, err := core.ThreadByID(ctx, tx, r.ConversationID)
		if err != nil || !th.Active() {
			return ignoreMissing(err)
		}
		task, err := core.LockTask(ctx, tx, r.ConversationID, r.ID)
		if err != nil || task.Status != "pending" || task.ReadyAt == nil || time.Since(*task.ReadyAt) < wait {
			return ignoreMissing(err)
		}
		if sent, err := unclaimedNotified(ctx, tx, task); err != nil || sent {
			return err
		}
		lead, err := core.Lead(ctx, tx, th.ID)
		if err != nil {
			return ignoreMissing(err)
		}
		text := s.unclaimedText(ctx, tx, th, task)
		if err := s.orch.RefreshWorktree(ctx, tx, lead); err != nil {
			return err
		}
		rec := &core.NewMessage{ConversationID: th.ID, Role: "system", Author: "platform", Kind: "note",
			Content: text, Meta: map[string]any{"to": lead.Name, "unclaimed_task": task.ID}}
		_, err = s.orch.Deliver(ctx, tx, lead, orchestrator.Delivery{Text: text, Kind: "system", Priority: "later", Record: rec})
		return err
	})
}

func unclaimedNotified(ctx context.Context, q core.DB, task core.Task) (bool, error) {
	var sent bool
	err := store.QueryRow(ctx, q, `SELECT EXISTS (SELECT 1 FROM at_messages m
		WHERE m.conversation_id = $1 AND m.author = 'platform'
		AND m.meta->>'unclaimed_task' = $2 AND m.created_at >= $3)`,
		task.ConversationID, task.ID, *task.ReadyAt).Scan(&sent)
	return sent, err
}

func (s *Scheduler) unclaimedText(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task) string {
	waited := formatWait(time.Since(*task.ReadyAt))
	if Named(task) {
		why := s.namedUnclaimedWhy(ctx, tx, th, task)
		free, _ := s.rolePeerSummary(ctx, tx, th, task.Role, task.Assignee)
		hint := fmt.Sprintf("如需改由岗位队列里空闲的成员接手，可先用 cancel_task 取消 %s，再用 assign_task(assignee=%q) 改派到队列。", task.ID, task.Role)
		if len(free) > 0 {
			hint = fmt.Sprintf("当前 %s 岗位有空闲成员（%s）：如需改由他们接手，可先用 cancel_task 取消 %s，再用 assign_task(assignee=%q) 改派到队列。",
				task.Role, strings.Join(free, "、"), task.ID, task.Role)
		}
		return fmt.Sprintf("[Task %s · 待领取提醒] 任务已就绪 %s 仍未被领取（指派给：%s）。原因：%s。%s",
			task.ID, waited, task.Assignee, why, hint)
	}
	why := s.poolUnclaimedWhy(ctx, tx, th, task)
	return fmt.Sprintf("[Task %s · 待领取提醒] 任务已就绪 %s 仍未被领取（岗位队列：%s）。原因：%s",
		task.ID, waited, task.Role, why)
}

func (s *Scheduler) namedUnclaimedWhy(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task) string {
	m, err := core.EmployeeByName(ctx, tx, th.ProjectID, &th.ID, task.Assignee)
	if err != nil || !m.Active || m.Tier != "member" {
		_, busy := s.rolePeerSummary(ctx, tx, th, task.Role, "")
		if len(busy) > 0 {
			return fmt.Sprintf("指定的成员 %s 当前不可用，已回退到 %s 岗位队列，但该岗位暂无空闲成员（%s）",
				task.Assignee, task.Role, strings.Join(busy, "；"))
		}
		return fmt.Sprintf("指定的成员 %s 当前不可用", task.Assignee)
	}
	if state, busy := s.memberBusyWhere(ctx, tx, th, m); busy {
		return fmt.Sprintf("指定的成员 %s %s", m.Name, state)
	}
	if !isGateTask(task) && len(th.OnlyRoles) > 0 && !slices.Contains(th.OnlyRoles, m.Role) {
		return fmt.Sprintf("指定的成员 %s 所属岗位 %s 不在本讨论串限定的可用岗位（%s）内",
			m.Name, m.Role, strings.Join(th.OnlyRoles, "、"))
	}
	return fmt.Sprintf("指定的成员 %s 当前空闲但尚未领到任务，平台已重新触发调度", m.Name)
}

func (s *Scheduler) poolUnclaimedWhy(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task) string {
	if !isGateTask(task) && len(th.OnlyRoles) > 0 && !slices.Contains(th.OnlyRoles, task.Role) {
		return fmt.Sprintf("岗位 %s 不在本讨论串限定的可用岗位（%s）内。", task.Role, strings.Join(th.OnlyRoles, "、"))
	}
	if task.ReservedFor != "" && task.ReservedUntil != nil && time.Now().Before(*task.ReservedUntil) {
		if m, err := core.EmployeeByName(ctx, tx, th.ProjectID, &th.ID, task.ReservedFor); err == nil && m.Active {
			if state, busy := s.memberBusyWhere(ctx, tx, th, m); busy {
				return fmt.Sprintf("返工预留给 %s，该成员%s；预留到期后其他空闲 %s 成员可接手。", m.Name, state, task.Role)
			}
		}
	}
	free, busy := s.rolePeerSummary(ctx, tx, th, task.Role, "")
	switch {
	case len(free) == 0 && len(busy) == 0:
		return fmt.Sprintf("没有可用的 %s 岗位成员（项目当前未启用该岗位成员）。", task.Role)
	case len(free) == 0:
		return fmt.Sprintf("没有 %s 岗位的空闲成员（%s），待成员空闲后会自动领取。", task.Role, strings.Join(busy, "；"))
	default:
		return fmt.Sprintf("岗位 %s 有空闲成员（%s）但任务尚未被领取，平台已重新触发调度。", task.Role, strings.Join(free, "、"))
	}
}

func (s *Scheduler) rolePeerSummary(ctx context.Context, tx *core.Tx, th core.Thread, role, skipName string) (free, busy []string) {
	every := th
	every.OnlyRoles = nil
	emps, err := core.ThreadTeam(ctx, tx, every)
	if err != nil {
		return nil, nil
	}
	for _, e := range emps {
		if e.Tier != "member" || e.Role != role || e.Name == skipName {
			continue
		}
		if state, isBusy := s.memberBusyWhere(ctx, tx, th, e); isBusy {
			busy = append(busy, e.Name+" "+state)
		} else {
			free = append(free, e.Name)
		}
	}
	return free, busy
}

func (s *Scheduler) memberBusyWhere(ctx context.Context, tx *core.Tx, th core.Thread, m core.Employee) (string, bool) {
	if cur, err := core.CurrentTaskOf(ctx, tx, m); err == nil {
		if cur.ConversationID == th.ID {
			return fmt.Sprintf("正忙于本讨论串的任务 %s（%s）", cur.ID, cur.Status), true
		}
		if other, err := core.ThreadByID(ctx, tx, cur.ConversationID); err == nil {
			return fmt.Sprintf("正忙在讨论串 #%d（任务 %s，%s）", other.No, cur.ID, cur.Status), true
		}
		return fmt.Sprintf("正忙于其他讨论串（任务 %s，%s）", cur.ID, cur.Status), true
	}
	sess, err := core.LiveSession(ctx, tx, m.ID)
	if err != nil || !sess.InTurn || sess.State != "active" || sess.ThreadID == nil || *sess.ThreadID == th.ID {
		return "", false
	}
	if sess.NodeID != nil && s.orch != nil && s.orch.Gateway() != nil && !s.orch.Gateway().Online(*sess.NodeID) {
		return "", false
	}
	if other, err := core.ThreadByID(ctx, tx, *sess.ThreadID); err == nil {
		return fmt.Sprintf("在讨论串 #%d 的上一轮对话尚未结束", other.No), true
	}
	return "在其他讨论串的上一轮对话尚未结束", true
}

func formatWait(d time.Duration) string {
	if mins := int(d / time.Minute); mins >= 1 {
		return fmt.Sprintf("%d 分钟", mins)
	}
	return fmt.Sprintf("%d 秒", max(1, int(d/time.Second)))
}
