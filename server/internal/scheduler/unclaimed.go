package scheduler

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// DefaultUnclaimedAfter is how long a ready pending task may stay unclaimed before the sweep
// tells the thread's lead once why nobody picked it up.
const DefaultUnclaimedAfter = 10 * time.Minute

// BoundAgentWaitAfter is how long a task bound to an agent may stay unclaimed, or claimed with its
// session not started (held, or its node offline), before the lead is told once (#93): fewer
// members can take it, and the platform never switches the agent itself.
const BoundAgentWaitAfter = 15 * time.Minute

func (s *Scheduler) unclaimedAfter() time.Duration {
	if s.UnclaimedAfter > 0 {
		return s.UnclaimedAfter
	}
	return DefaultUnclaimedAfter
}

func (s *Scheduler) boundWaitAfter() time.Duration {
	if s.BoundWaitAfter > 0 {
		return s.BoundWaitAfter
	}
	return BoundAgentWaitAfter
}

// waitFor is how long the task may wait before its lead hears of it.
func (s *Scheduler) waitFor(task core.Task) time.Duration {
	if task.Binding().Set() {
		return s.boundWaitAfter()
	}
	return s.unclaimedAfter()
}

// errNotClaimable rolls back ClaimForComplete's savepoint (and the project lock it took).
var errNotClaimable = errors.New("not claimable on complete")

// ClaimForComplete claims a ready, unclaimed pending task when the idle member it was explicitly
// assigned to (or reserved for) calls complete_task directly (for example after the lead messaged
// it before a scheduling pass delivered the brief). Generic pooled tasks are not auto-claimed here
// so a typo in task_id cannot complete someone else's queued work. peek is the task read without a
// lock. It follows claimOne's lock order (project, then member and task without waiting) inside a
// savepoint, so a refusal leaves the caller holding no project lock.
func (s *Scheduler) ClaimForComplete(ctx context.Context, tx *core.Tx, t core.Thread, emp core.Employee, peek core.Task) (core.Task, bool, error) {
	if emp.Tier != "member" || !t.Active() || !claimableOnComplete(t, emp, peek) {
		return peek, false, nil
	}
	var claimed core.Task
	err := tx.Savepoint(ctx, func(sub *core.Tx) error {
		if err := core.LockProject(ctx, sub, t.ProjectID); err != nil {
			return err
		}
		m, ok, err := lockMember(ctx, sub, emp)
		if err != nil || !ok {
			return orNotClaimable(err)
		}
		if resolved, err := core.EmployeeByName(ctx, sub, t.ProjectID, &t.ID, m.Name); err != nil || resolved.ID != m.ID {
			return orNotClaimable(ignoreMissing(err))
		}
		task, ok, err := lockTask(ctx, sub, peek)
		if err != nil || !ok || !claimableOnComplete(t, m, task) {
			return orNotClaimable(err)
		}
		if ready, err := panelReady(ctx, sub, task); err != nil || !ready {
			return orNotClaimable(err)
		}
		claimed, _, err = s.markClaimed(ctx, sub, t, task, m, "running")
		return err
	})
	if errors.Is(err, errNotClaimable) {
		return peek, false, nil
	}
	return claimed, err == nil, err
}

func orNotClaimable(err error) error {
	if err != nil {
		return err
	}
	return errNotClaimable
}

func claimableOnComplete(t core.Thread, m core.Employee, task core.Task) bool {
	if task.Status != "pending" || task.ClaimedBy != "" || task.ReadyAt == nil || task.Role != m.Role {
		return false
	}
	if !roleAllowed(t, task, m.Role) {
		return false
	}
	if Named(task) {
		return task.Assignee == m.Name
	}
	return task.ReservedFor == m.Name && task.ReservedUntil != nil && time.Now().Before(*task.ReservedUntil)
}

// roleAllowed: the thread's OnlyRoles bind every task but the platform's own (gates and fixes),
// as in jobsOf.
func roleAllowed(t core.Thread, task core.Task, role string) bool {
	return task.CreatedBy == "platform" || len(t.OnlyRoles) == 0 || slices.Contains(t.OnlyRoles, role)
}

type overdueTask struct {
	ConversationID string
	ID             string
	ProjectID      string
}

// sweepUnclaimed finds pending, ready tasks that stayed unclaimed past UnclaimedAfter even after
// the sweep's Schedule pass, kicks their projects and notifies each thread's lead once. A named
// task it moves to the pool first (poolBusyNamed) waits for the pass that move kicked.
func (s *Scheduler) sweepUnclaimed(ctx context.Context) {
	pooled := s.poolBusyNamed(ctx)
	now := time.Now()
	var rows []overdueTask
	err := store.Raw(ctx, s.core.Pool, `SELECT t.conversation_id, t.id, th.project_id
		FROM at_tasks t JOIN at_threads th ON th.id = t.thread_id
		WHERE t.status = 'pending' AND `+core.TaskReady+` AND t.ready_at <= CASE WHEN `+core.BoundSQL+` THEN $2::timestamptz ELSE $1::timestamptz END
		AND `+core.ClaimingThread+`
		AND EXISTS (SELECT 1 FROM at_employees l WHERE l.thread_id = t.thread_id AND l.tier = 'lead')
		AND NOT EXISTS (SELECT 1 FROM at_messages m WHERE m.conversation_id = t.conversation_id
			AND m.author = 'platform' AND m.meta->>'unclaimed_task' = t.id AND m.created_at >= t.ready_at)
		ORDER BY t.ready_at, t.created_at`, now.Add(-s.unclaimedAfter()), now.Add(-s.boundWaitAfter())).Scan(&rows).Error
	if err != nil {
		s.log.Warn("unclaimed sweep", "err", err)
		return
	}
	kicked := map[string]bool{}
	for _, r := range rows {
		if pooled[r.ConversationID+"/"+r.ID] {
			continue
		}
		if !kicked[r.ProjectID] {
			kicked[r.ProjectID] = true
			s.orch.WarmProject(ctx, r.ProjectID)
			s.Kick(ctx, r.ProjectID)
		}
		if err := s.notifyUnclaimed(ctx, r); err != nil {
			s.log.Warn("notify unclaimed task", "thread_id", r.ConversationID, "task_id", r.ID, "err", err)
		}
	}
	s.sweepBoundHeld(ctx)
}

func (s *Scheduler) notifyUnclaimed(ctx context.Context, r overdueTask) error {
	return s.core.InTx(ctx, func(tx *core.Tx) error {
		if err := core.LockProject(ctx, tx, r.ProjectID); err != nil {
			return err
		}
		th, err := core.ThreadByID(ctx, tx, r.ConversationID)
		if err != nil || !th.Active() {
			return ignoreMissing(err)
		}
		task, err := core.TryLockTask(ctx, tx, r.ConversationID, r.ID)
		if err != nil || task.Status != "pending" || task.ReadyAt == nil || time.Since(*task.ReadyAt) < s.waitFor(task) {
			return ignoreMissing(err)
		}
		if sent, err := unclaimedNotified(ctx, tx, task); err != nil || sent {
			return err
		}
		text := s.unclaimedText(ctx, tx, th, task)
		return s.leadNote(ctx, tx, th, text, map[string]any{"unclaimed_task": task.ID}, core.EventFromText(text))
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
		task.ID, waited, task.Role, why) + boundNote(task)
}

// boundNote is what the lead can do about a task bound to an agent that has not started: the
// platform never switches the agent (#93). "" for a task that binds none.
func boundNote(task core.Task) string {
	if !task.Binding().Set() {
		return ""
	}
	return fmt.Sprintf("\n任务绑定 %s：只有岗位里有匹配方案的成员能做，平台不会自动换方案。你可以等、问用户，或者 cancel_task 后换 agent 重派，也可以放弃多人执行。", task.Binding())
}

// sweepBoundHeld tells the lead once about each task bound to an agent that a member claimed
// BoundAgentWaitAfter ago and whose brief has not reached a session yet: the session is held (the
// agent's nodes lack the runtime or are at the hard quota limit) or waits for an offline node.
func (s *Scheduler) sweepBoundHeld(ctx context.Context) {
	var rows []overdueTask
	err := store.Raw(ctx, s.core.Pool, `SELECT t.conversation_id, t.id, th.project_id
		FROM at_tasks t JOIN at_threads th ON th.id = t.thread_id
		WHERE t.status = 'claimed' AND `+core.BoundSQL+` AND t.claimed_at <= $1 AND `+core.ClaimingThread+`
		AND NOT EXISTS (SELECT 1 FROM at_messages m WHERE m.conversation_id = t.conversation_id
			AND m.author = 'platform' AND m.meta->>'bound_wait_task' = t.id AND m.created_at >= t.claimed_at)
		ORDER BY t.claimed_at`, time.Now().Add(-s.boundWaitAfter())).Scan(&rows).Error
	if err != nil {
		s.log.Warn("bound task sweep", "err", err)
		return
	}
	for _, r := range rows {
		if err := s.notifyBoundHeld(ctx, r); err != nil {
			s.log.Warn("notify held bound task", "thread_id", r.ConversationID, "task_id", r.ID, "err", err)
		}
	}
}

func (s *Scheduler) notifyBoundHeld(ctx context.Context, r overdueTask) error {
	return s.core.InTx(ctx, func(tx *core.Tx) error {
		if err := core.LockProject(ctx, tx, r.ProjectID); err != nil {
			return err
		}
		th, err := core.ThreadByID(ctx, tx, r.ConversationID)
		if err != nil || !th.Active() {
			return ignoreMissing(err)
		}
		task, err := core.TryLockTask(ctx, tx, r.ConversationID, r.ID)
		if err != nil || task.Status != "claimed" || task.ClaimedAt == nil || time.Since(*task.ClaimedAt) < s.boundWaitAfter() {
			return ignoreMissing(err)
		}
		var sent bool
		err = store.QueryRow(ctx, tx, `SELECT EXISTS (SELECT 1 FROM at_messages m WHERE m.conversation_id = $1
			AND m.author = 'platform' AND m.meta->>'bound_wait_task' = $2 AND m.created_at >= $3)`,
			task.ConversationID, task.ID, *task.ClaimedAt).Scan(&sent)
		if err != nil || sent {
			return err
		}
		text := fmt.Sprintf("[Task %s · 需要关注] %s 领取了这个任务，但绑定 %s 的会话 %s 还没有开始：%s。你可以等、问用户，或者 cancel_task 后换 agent 重派，也可以放弃多人执行。",
			task.ID, task.ClaimedBy, task.Binding(), formatWait(time.Since(*task.ClaimedAt)), s.heldWhy(ctx, tx, th, task))
		return s.leadNote(ctx, tx, th, text, map[string]any{"bound_wait_task": task.ID}, core.EventFromText(text))
	})
}

// heldWhy is why the claimer's session has not started: its hold reason, else its node is offline.
func (s *Scheduler) heldWhy(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task) string {
	m, err := core.EmployeeByName(ctx, tx, th.ProjectID, &th.ID, task.ClaimedBy)
	if err != nil {
		return "领取的成员已不可用"
	}
	if h, err := core.HoldOf(ctx, tx, m.ID); err == nil && h.Reason != "" {
		return h.Reason
	}
	return task.Binding().String() + " 方案的节点离线或会话还在等节点"
}

func (s *Scheduler) namedUnclaimedWhy(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task) string {
	if why := s.groupUnclaimedWhy(ctx, tx, th, task); why != "" {
		return why
	}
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
	if !roleAllowed(th, task, m.Role) {
		return fmt.Sprintf("指定的成员 %s 所属岗位 %s 不在本讨论串限定的可用岗位（%s）内",
			m.Name, m.Role, strings.Join(th.OnlyRoles, "、"))
	}
	return fmt.Sprintf("指定的成员 %s 当前空闲但尚未领到任务，平台已重新触发调度", m.Name)
}

func (s *Scheduler) poolUnclaimedWhy(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task) string {
	if why := s.groupUnclaimedWhy(ctx, tx, th, task); why != "" {
		return why + "。"
	}
	if !roleAllowed(th, task, task.Role) {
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
