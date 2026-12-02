package scheduler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// The watchdog (#94) catches what leaves a thread stuck for hours with nobody noticing: a running
// thread nobody pushes on, a dispatch that never reached its session (N1: the node drained during
// an upgrade), a task whose review nobody does. Each gets one note to the thread's lead.

// Watchdog defaults (the Scheduler fields override them).
const (
	// WatchEvery is how often the watchdog job runs.
	WatchEvery = time.Minute
	// DefaultIdleAfter: a running thread quiet this long, with nothing left to wait for, wakes its lead.
	DefaultIdleAfter = 15 * time.Minute
	// DefaultIdleWithin: a thread quiet for longer than this is left alone (abandoned, not stuck;
	// the lost-dispatch scan stops at the same day).
	DefaultIdleWithin = 24 * time.Hour
	// DefaultDispatchResendAfter: a delivery undelivered this long is sent again once; its resend
	// undelivered this long again is reported to the lead.
	DefaultDispatchResendAfter = 10 * time.Minute
	// DefaultReviewStuckAfter: a task waiting this long for its review gate is reported to the lead.
	DefaultReviewStuckAfter = 30 * time.Minute
)

func threshold(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// Watch runs one watchdog round and says what it did.
func (s *Scheduler) Watch(ctx context.Context) string {
	idle, err := s.orch.WakeIdleThreads(ctx, threshold(s.IdleAfter, DefaultIdleAfter), threshold(s.IdleWithin, DefaultIdleWithin), s.warm)
	if err != nil {
		s.log.Warn("watchdog idle threads", "err", err)
	}
	after := threshold(s.DispatchResendAfter, DefaultDispatchResendAfter)
	resent := s.eachLost(ctx, after, false, s.resendDispatch)
	lost := s.eachLost(ctx, after, true, s.reportLost)
	reviews := s.sweepStuckReviews(ctx, threshold(s.ReviewStuckAfter, DefaultReviewStuckAfter))
	if idle+resent+lost+reviews == 0 {
		return ""
	}
	return fmt.Sprintf("空转提醒 %d，补发 %d，未送达告警 %d，审查卡住提醒 %d", idle, resent, lost, reviews)
}

// eachLost runs handle on every core.LostDispatches message, one transaction each, and counts
// the ones it acted on.
func (s *Scheduler) eachLost(ctx context.Context, after time.Duration, resends bool,
	handle func(context.Context, *core.Tx, core.Message, time.Duration) (bool, error)) int {
	lost, err := core.LostDispatches(ctx, s.core.Pool, after, resends)
	if err != nil {
		s.log.Warn("watchdog lost dispatches", "err", err)
		return 0
	}
	n := 0
	for _, m := range lost {
		s.warm(ctx, m.ConversationID)
		err := s.core.InTx(ctx, func(tx *core.Tx) error {
			done, err := handle(ctx, tx, m, after)
			if done {
				n++
			}
			return err
		})
		if err != nil {
			s.log.Warn("watchdog lost dispatch", "thread_id", m.ConversationID, "message_id", m.ID, "err", err)
		}
	}
	return n
}

// lostTarget is the live thread of a lost delivery and its recipient, when the delivery cannot be
// on its way any more (ok=false: leave it for now).
func (s *Scheduler) lostTarget(ctx context.Context, tx *core.Tx, m core.Message, after time.Duration) (*core.Thread, core.Employee, bool, error) {
	th, err := liveThread(ctx, tx, m.ConversationID)
	if err != nil || th == nil {
		return nil, core.Employee{}, false, err
	}
	to, err := recipient(ctx, tx, *th, m)
	if err != nil {
		return nil, to, false, ignoreMissing(err)
	}
	if sess, err := core.LiveSession(ctx, tx, to.ID); err == nil && stuckOpening(sess, after) {
		return th, to, true, nil // a session that never finished opening (N1) gets nothing
	}
	waiting, err := s.mayStillArrive(ctx, tx, to)
	return th, to, !waiting, err
}

// recipient is the employee a delivery was for: meta.to, else (a user message) the lead.
func recipient(ctx context.Context, q core.DB, th core.Thread, m core.Message) (core.Employee, error) {
	if name, _ := m.Meta["to"].(string); name != "" {
		return core.EmployeeByName(ctx, q, th.ProjectID, &th.ID, name)
	}
	return core.Lead(ctx, q, th.ID)
}

// stuckOpening: the session has been opening (or queued to open) for longer than after. A session
// that never reported anything has no last_active_at (core.InsertSession leaves it NULL), so its
// opened_at counts: that is the N1 case, a fresh session whose session.open was lost.
func stuckOpening(s core.AgentSession, after time.Duration) bool {
	if s.State != "opening" && s.State != "queued" {
		return false
	}
	since := s.OpenedAt
	if s.LastActiveAt != nil && s.LastActiveAt.After(since) {
		since = *s.LastActiveAt
	}
	return time.Since(since) > after
}

// resendDispatch sends a lost delivery again once, as a new note headed resendPrefix (the old one
// counts as delivered by it). A task brief whose task ended is only marked delivered.
func (s *Scheduler) resendDispatch(ctx context.Context, tx *core.Tx, m core.Message, after time.Duration) (bool, error) {
	_, to, gone, err := s.lostTarget(ctx, tx, m, after)
	if err != nil || !gone {
		return false, err
	}
	msgID, _ := m.Meta["msg_id"].(string)
	if _, fresh, err := core.MarkDelivered(ctx, tx, msgID); err != nil || !fresh {
		return false, err // delivered meanwhile
	}
	meta := map[string]any{"to": to.Name, core.ResendOfMeta: m.ID}
	kind := "system"
	if taskID, _ := m.Meta["task_id"].(string); taskID != "" {
		if ended, err := taskEnded(ctx, tx, m.ConversationID, taskID); err != nil || ended {
			return false, err
		}
		meta["task_id"], kind = taskID, "task"
	}
	text := resendPrefix + strings.TrimPrefix(m.Content, resendPrefix)
	s.log.Info("watchdog resends a lost dispatch", "thread_id", m.ConversationID, "message_id", m.ID, "to", to.Name)
	_, err = s.orch.Deliver(ctx, tx, to, orchestrator.Delivery{Text: text, Kind: kind, Priority: "next",
		Record: &core.NewMessage{ConversationID: m.ConversationID, Role: "system", Author: "platform", Kind: "note", Content: text, Meta: meta}})
	return err == nil, err
}

func taskEnded(ctx context.Context, q core.DB, threadID, taskID string) (bool, error) {
	t, err := core.TaskByID(ctx, q, threadID, taskID)
	if errors.Is(err, core.ErrNotFound) {
		return true, nil
	}
	return err == nil && (t.Status == "done" || t.Status == "failed" || t.Status == "cancelled"), err
}

// reportLost: a resend did not arrive either. It is logged and audited once, and the lead of a
// running thread is told (unless the lead is the one not reached).
func (s *Scheduler) reportLost(ctx context.Context, tx *core.Tx, m core.Message, after time.Duration) (bool, error) {
	th, to, gone, err := s.lostTarget(ctx, tx, m, after)
	if err != nil || !gone {
		return false, err
	}
	if first, err := core.MarkAlerted(ctx, tx, m.ID); err != nil || !first {
		return false, err
	}
	s.log.Warn("watchdog: a dispatch did not arrive after its resend", "thread_id", th.ID, "message_id", m.ID, "to", to.Name)
	if _, err := store.Exec(ctx, tx, `INSERT INTO at_audit_log (user_id, actor, action, target_type, target_id, detail)
		VALUES ($1, 'system', 'dispatch_lost', 'message', $2, jsonb_build_object('thread_id', $3::text, 'to', $4::text))`,
		th.UserID, fmt.Sprint(m.ID), th.ID, to.Name); err != nil {
		return false, err
	}
	if th.Status != "running" || to.Tier == "lead" {
		return true, nil
	}
	return true, s.leadNote(ctx, tx, *th, lostText(m, to), map[string]any{"dispatch_lost": m.ID})
}

func lostText(m core.Message, to core.Employee) string {
	what := "消息"
	if taskID, _ := m.Meta["task_id"].(string); taskID != "" {
		what = "任务 " + taskID + " 的派发"
	}
	return fmt.Sprintf("（平台）发给 %s 的%s没有送达：平台补发过一次，%d 分钟后仍未送达。%s 的会话可能卡住了（节点升级或重启后常见）。"+
		"请给 %s 发一条消息把它叫醒；还不行就 cancel_task 后改派给别人。",
		to.Name, what, max(1, int(time.Since(m.CreatedAt)/time.Minute)), to.Name, to.Name)
}

type stuckReview struct {
	ConversationID string
	ID             string // the gate
	Parent         string // the reviewed task
	ClaimedBy      string
	CreatedAt      time.Time
	ProjectID      string
}

// sweepStuckReviews tells the lead of a running thread once per gate about a task that has waited
// longer than after for its review or decision gate, while nobody runs a turn on it.
func (s *Scheduler) sweepStuckReviews(ctx context.Context, after time.Duration) int {
	var rows []stuckReview
	err := store.Raw(ctx, s.core.Pool, `SELECT g.conversation_id, g.id, g.parent, g.claimed_by, g.created_at, th.project_id
		FROM at_tasks g JOIN at_tasks k ON k.conversation_id = g.conversation_id AND k.id = g.parent
		JOIN at_threads th ON th.id = g.conversation_id JOIN at_projects p ON p.id = th.project_id
		WHERE g.created_by = 'platform' AND g.kind IN ('review','decision') AND g.status IN ('pending','claimed','running')
		AND k.status = 'review' AND g.created_at < $1 AND th.status = 'running' AND NOT p.archived
		AND NOT EXISTS (SELECT 1 FROM at_rate_limit_waits w WHERE w.thread_id = th.id)
		AND NOT EXISTS (SELECT 1 FROM at_agent_sessions a JOIN at_employees e ON e.id = a.employee_id
			WHERE e.project_id = th.project_id AND e.name = g.claimed_by AND a.thread_id = th.id AND a.state <> 'closed'
			AND (a.in_turn OR a.state = 'turn_running'))
		AND NOT EXISTS (SELECT 1 FROM at_messages m WHERE m.conversation_id = g.conversation_id
			AND m.author = 'platform' AND m.meta->>'review_stuck' = g.id)
		ORDER BY g.created_at`, time.Now().Add(-after)).Scan(&rows).Error
	if err != nil {
		s.log.Warn("watchdog stuck reviews", "err", err)
		return 0
	}
	for _, r := range rows {
		s.orch.WarmProject(ctx, r.ProjectID)
		if err := s.core.InTx(ctx, func(tx *core.Tx) error { return s.noteStuckReview(ctx, tx, r) }); err != nil {
			s.log.Warn("watchdog stuck review", "thread_id", r.ConversationID, "task_id", r.ID, "err", err)
		}
	}
	return len(rows)
}

func (s *Scheduler) noteStuckReview(ctx context.Context, tx *core.Tx, r stuckReview) error {
	if err := core.LockProject(ctx, tx, r.ProjectID); err != nil {
		return err
	}
	th, err := core.ThreadByID(ctx, tx, r.ConversationID)
	if err != nil || th.Status != "running" {
		return ignoreMissing(err)
	}
	var sent bool
	if err := store.QueryRow(ctx, tx, `SELECT EXISTS (SELECT 1 FROM at_messages m WHERE m.conversation_id = $1
		AND m.author = 'platform' AND m.meta->>'review_stuck' = $2)`, r.ConversationID, r.ID).Scan(&sent); err != nil || sent {
		return err
	}
	who := "还没有人领取"
	if r.ClaimedBy != "" {
		who = r.ClaimedBy + " 领了但没有在做（它在这个讨论串没有进行中的回合）"
	}
	text := fmt.Sprintf("[Task %s · 审查卡住提醒] 任务 %s 停在 review 已经 %s，它的审查任务 %s %s。"+
		"请确认：给审查员发消息把它叫醒，或者 cancel_task 取消 %s 后重新安排审查。这条提醒同一个审查只发一次。",
		r.Parent, r.Parent, formatWait(time.Since(r.CreatedAt)), r.ID, who, r.ID)
	return s.leadNote(ctx, tx, th, text, map[string]any{"review_stuck": r.ID})
}
