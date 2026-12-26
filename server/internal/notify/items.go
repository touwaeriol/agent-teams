package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/riverqueue/river"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// BaselineKey records the one-time upgrade baseline of pre-existing waiting items in at_settings.
const BaselineKey = "notify_waiting_baseline"

type baselineState struct {
	Cutoff time.Time `json:"cutoff"`
	Done   bool      `json:"done"`
}

// item is one thing waiting on the user, as at_notification_items keeps it.
type item struct {
	Kind           string
	SourceID       string
	ConversationID string
	ThreadID       *string
	ThreadNo       *int
	Summary        string
	URL            string
	At             time.Time
}

// stampBaselineCutoff records the first boot timestamp on an existing database (done immediately on
// a fresh database with no unarchived projects). Subsequent boots and replicas keep the first row.
func (e *Engine) stampBaselineCutoff(ctx context.Context) {
	if _, err := store.Exec(ctx, e.st.Pool, `INSERT INTO at_settings (key, value)
		VALUES ($1, jsonb_build_object('cutoff', now(), 'done', NOT EXISTS (SELECT 1 FROM at_projects WHERE NOT archived)))
		ON CONFLICT (key) DO NOTHING`, BaselineKey); err != nil {
		e.log.WarnContext(ctx, "stamp notification baseline cutoff", "err", err)
	}
}

// ensureBaseline seeds pre-upgrade waiting items as suppressed once so upgrading never blasts old
// failed/stalled/offline/reminded threads or re-pushes cards already sent, while preserving any
// item that entered waiting after the upgraded binary booted.
func (e *Engine) ensureBaseline(ctx context.Context) error {
	if e.cutoff.Load() != nil {
		return nil
	}
	var cutoff time.Time
	err := e.cs.InTx(ctx, func(tx *core.Tx) error {
		if _, err := store.Exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtext('notify:baseline'))`); err != nil {
			return err
		}
		if _, err := store.Exec(ctx, tx, `INSERT INTO at_settings (key, value)
			VALUES ($1, jsonb_build_object('cutoff', $2::timestamptz, 'done', false))
			ON CONFLICT (key) DO NOTHING`, BaselineKey, e.Now().UTC()); err != nil {
			return err
		}
		var raw []byte
		if err := store.QueryRow(ctx, tx, `SELECT value FROM at_settings WHERE key = $1`, BaselineKey).Scan(&raw); err != nil {
			return err
		}
		var st baselineState
		if err := json.Unmarshal(raw, &st); err != nil {
			return err
		}
		cutoff = st.Cutoff
		if st.Done {
			return nil
		}
		var projects []struct{ ID, UserID string }
		if err := store.Raw(ctx, tx, `SELECT id, user_id FROM at_projects WHERE NOT archived`).Scan(&projects).Error; err != nil {
			return err
		}
		for _, p := range projects {
			open, err := waitingItems(ctx, tx, p.UserID, p.ID)
			if err != nil {
				return err
			}
			for _, it := range open {
				if waitingSince(it.Kind, it.At).After(st.Cutoff) {
					continue
				}
				if err := baselineItem(ctx, tx, p.UserID, p.ID, it, st.Cutoff); err != nil {
					return err
				}
			}
		}
		doneRaw, err := json.Marshal(baselineState{Cutoff: st.Cutoff, Done: true})
		if err != nil {
			return err
		}
		_, err = store.Exec(ctx, tx, `UPDATE at_settings SET value = $2::jsonb WHERE key = $1`, BaselineKey, string(doneRaw))
		return err
	})
	if err == nil {
		e.cutoff.Store(&cutoff)
	}
	return err
}

func (e *Engine) baselineCutoff(ctx context.Context, q core.DB) (time.Time, error) {
	if p := e.cutoff.Load(); p != nil {
		return *p, nil
	}
	var raw []byte
	err := store.QueryRow(ctx, q, `SELECT value FROM at_settings WHERE key = $1`, BaselineKey).Scan(&raw)
	if store.IsNoRows(err) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	var st baselineState
	if err := json.Unmarshal(raw, &st); err != nil {
		return time.Time{}, err
	}
	if st.Done {
		c := st.Cutoff
		e.cutoff.Store(&c)
	}
	return st.Cutoff, nil
}

func waitingSince(kind string, at time.Time) time.Time {
	if kind == core.WaitFailed || kind == core.WaitLeadDown {
		return at.Add(core.WaitingGrace)
	}
	return at
}

func baselineItem(ctx context.Context, tx *core.Tx, userID, projectID string, it item, cutoff time.Time) error {
	_, err := store.Exec(ctx, tx, `INSERT INTO at_notification_items (id, user_id, project_id, conversation_id, thread_id, thread_no,
			collapse_key, kind, source_id, summary, url, status, notified_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'suppressed', $12)
		ON CONFLICT (user_id, source_id) DO UPDATE SET status = 'suppressed', held_until = NULL,
			summary = EXCLUDED.summary, url = EXCLUDED.url, notified_at = EXCLUDED.notified_at,
			resolved_at = NULL, created_at = now()
		WHERE at_notification_items.status = 'resolved'`,
		core.NewID("ntf"), userID, projectID, it.ConversationID, it.ThreadID, it.ThreadNo,
		collapseKey(it.ConversationID), it.Kind, it.SourceID, it.Summary, it.URL, cutoff)
	return err
}

// Sync brings the project's open items in line with what waits on the user (core.Store.Waiting):
// new cards and acceptances are queued for a notification, handled ones resolved, and a
// conversation left with nothing open has its notification withdrawn. Errors are logged.
func (e *Engine) Sync(ctx context.Context, projectID string) {
	ctx = context.WithoutCancel(ctx)
	if err := e.ensureBaseline(ctx); err != nil {
		e.log.WarnContext(ctx, "baseline notifications", "err", err)
		return
	}
	if _, err := e.syncProject(ctx, projectID, false); err != nil {
		e.log.WarnContext(ctx, "sync notifications", "project_id", projectID, "err", err)
	}
}

func (e *Engine) syncProject(ctx context.Context, projectID string, emitWaiting bool) (bool, error) {
	changed := false
	err := e.cs.InTx(ctx, func(tx *core.Tx) (err error) {
		changed, err = e.sync(ctx, tx, projectID, emitWaiting)
		return err
	})
	return changed, err
}

func (e *Engine) sync(ctx context.Context, tx *core.Tx, projectID string, emitWaiting bool) (bool, error) {
	var p struct {
		UserID   string
		Archived bool
	}
	err := store.Raw(ctx, tx, `SELECT user_id, archived FROM at_projects WHERE id = $1`, projectID).Scan(&p).Error
	if err != nil || p.UserID == "" {
		return false, err // the project is gone: its items went with it
	}
	// One sync per project at a time, so two commits never both withdraw or both queue.
	if _, err := store.Exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtext('notify:' || $1))`, projectID); err != nil {
		return false, err
	}
	var open []item
	if !p.Archived {
		if open, err = waitingItems(ctx, tx, p.UserID, projectID); err != nil {
			return false, err
		}
	}
	changed := false
	for _, it := range open {
		opened, err := e.open(ctx, tx, p.UserID, projectID, it)
		if err != nil {
			return false, err
		}
		changed = changed || opened
	}
	resolved, err := e.resolve(ctx, tx, p.UserID, projectID, open)
	if err != nil {
		return false, err
	}
	changed = changed || resolved
	if emitWaiting && changed {
		if _, err := tx.EmitUser(ctx, p.UserID, "project", map[string]any{"project_id": projectID, "op": core.EvProjectWaiting}); err != nil {
			return false, err
		}
	}
	return changed, nil
}

// sweepWaiting finds projects whose live waiting items differ from their open at_notification_items
// rows (e.g. 10-minute grace elapsed on failed / offline lead, or status changed via EmitStatus),
// syncs each one, and emits a project waiting signal so web badges refresh.
func (e *Engine) sweepWaiting(ctx context.Context) (int, int, error) {
	ids, err := mismatchedWaitingProjects(ctx, e.cs.Pool)
	if err != nil {
		return 0, 0, err
	}
	synced, failed := 0, 0
	for _, id := range ids {
		changed, err := e.syncProject(ctx, id, true)
		if err != nil {
			e.log.WarnContext(ctx, "sweep waiting notifications", "project_id", id, "err", err)
			failed++
			continue
		}
		if changed {
			synced++
		}
	}
	return synced, failed, nil
}

var mismatchedWaitingSQL = `WITH th AS (
	SELECT t.id, t.project_id,
		(` + store.ReminderAwaitsUser + `) AS reminded,
		(` + store.StalledAwaitsUser + `) AS stalled,
		(` + store.FailedAwaitsUser + `) AS failed,
		(` + store.LeadDownAwaitsUser + `) AS lead_down
	FROM at_threads t
	JOIN at_projects p ON p.id = t.project_id AND NOT p.archived
	WHERE t.reminded_at IS NOT NULL OR t.stalled_at IS NOT NULL
		OR t.status IN ('failed', 'running', 'waiting', 'review')
),
expected AS (
	SELECT q.project_id, 'q:' || q.conversation_id || ':' || q.id AS source_id
	FROM at_questions q
	JOIN at_projects p ON p.id = q.project_id AND NOT p.archived
	WHERE ` + store.UserCardOpen + `
	UNION ALL
	SELECT t.project_id, 'review:' || t.id AS source_id
	FROM at_threads t
	JOIN at_projects p ON p.id = t.project_id AND NOT p.archived
	WHERE ` + store.ReviewAwaitsUser + `
	UNION ALL
	SELECT i.project_id, i.source_id
	FROM at_notification_items i
	JOIN at_projects p ON p.id = i.project_id AND NOT p.archived
	WHERE ` + store.AIRequestOpen + `
	UNION ALL
	SELECT p.id AS project_id, 'milestones:' || p.id AS source_id
	FROM at_projects p
	WHERE NOT p.archived AND ` + store.MilestonesDraftOpen + `
	UNION ALL
	SELECT th.project_id, 'reminder:' || th.id FROM th WHERE th.reminded
	UNION ALL
	SELECT th.project_id, 'stalled:' || th.id FROM th WHERE th.stalled
	UNION ALL
	SELECT th.project_id, 'failed:' || th.id FROM th WHERE th.failed
	UNION ALL
	SELECT th.project_id, 'lead_down:' || th.id FROM th WHERE th.lead_down
),
open_items AS (
	SELECT i.project_id, i.source_id
	FROM at_notification_items i
	WHERE i.status <> 'resolved' AND i.kind = ANY($1)
)
SELECT DISTINCT COALESCE(e.project_id, o.project_id)
FROM expected e
FULL OUTER JOIN open_items o ON e.project_id = o.project_id AND e.source_id = o.source_id
WHERE e.source_id IS NULL OR o.source_id IS NULL`

func mismatchedWaitingProjects(ctx context.Context, q core.DB) ([]string, error) {
	return store.Strings(ctx, q, mismatchedWaitingSQL, core.WaitingKinds)
}

// waitingItems is what waits on the user in a project (core.WaitingItems), oldest first.
func waitingItems(ctx context.Context, tx *core.Tx, userID, projectID string) ([]item, error) {
	list, err := core.WaitingItems(ctx, tx, userID, projectID)
	out := make([]item, 0, len(list))
	for _, w := range slices.Backward(list) {
		out = append(out, item{Kind: w.Kind, SourceID: w.ID, ConversationID: w.ConversationID, ThreadID: w.ThreadID,
			ThreadNo: w.ThreadNo, Summary: summaryOf(w), URL: w.URL, At: w.At})
	}
	return out, err
}

// open records an open item; a new one (or one open again, like a second acceptance round after
// rework) is queued for a notification. An item already open is left alone (notified once); a
// stalled item returning with the same stalled_at after yielding to lead_down re-opens suppressed.
func (e *Engine) open(ctx context.Context, tx *core.Tx, userID, projectID string, it item) (bool, error) {
	var rows []struct {
		CollapseKey string
		Status      string
	}
	err := store.Raw(ctx, tx, `INSERT INTO at_notification_items (id, user_id, project_id, conversation_id, thread_id, thread_no,
			collapse_key, kind, source_id, summary, url, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'pending')
		ON CONFLICT (user_id, source_id) DO UPDATE SET
			status = CASE WHEN EXCLUDED.kind = 'stalled' AND at_notification_items.notified_at IS NOT NULL
				AND $12::timestamptz <= at_notification_items.notified_at THEN 'suppressed' ELSE 'pending' END,
			held_until = NULL,
			summary = EXCLUDED.summary, url = EXCLUDED.url,
			notified_at = CASE WHEN EXCLUDED.kind = 'stalled' AND at_notification_items.notified_at IS NOT NULL
				AND $12::timestamptz <= at_notification_items.notified_at THEN at_notification_items.notified_at ELSE NULL END,
			resolved_at = NULL, created_at = now()
		WHERE at_notification_items.status = 'resolved'
			OR (EXCLUDED.kind = 'stalled' AND at_notification_items.status = 'suppressed' AND at_notification_items.held_until IS NULL
				AND at_notification_items.notified_at IS NOT NULL AND $12::timestamptz > at_notification_items.notified_at)
		RETURNING collapse_key, status`, core.NewID("ntf"), userID, projectID, it.ConversationID, it.ThreadID, it.ThreadNo,
		collapseKey(it.ConversationID), it.Kind, it.SourceID, it.Summary, it.URL, it.At).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return false, err
	}
	if rows[0].Status != "pending" {
		return true, nil
	}
	return true, e.queueCoalesce(ctx, tx, userID, rows[0].CollapseKey)
}

// resolve closes the project's waiting items that no longer wait on the user (core.WaitingItems).
func (e *Engine) resolve(ctx context.Context, tx *core.Tx, userID, projectID string, open []item) (bool, error) {
	sources := make([]string, len(open))
	for i, it := range open {
		sources[i] = it.SourceID
	}
	var gone []struct {
		CollapseKey string
		Old         string
	}
	err := store.Raw(ctx, tx, `UPDATE at_notification_items i SET status = 'resolved', resolved_at = now()
		FROM at_notification_items old
		WHERE old.id = i.id AND i.project_id = $1 AND i.status <> 'resolved' AND i.kind = ANY($3)
		AND NOT (i.source_id = ANY($2))
		RETURNING i.collapse_key, old.status AS old`, projectID, sources, core.WaitingKinds).Scan(&gone).Error
	if err != nil {
		return false, err
	}
	shown := map[string]bool{}
	for _, g := range gone {
		shown[g.CollapseKey] = shown[g.CollapseKey] || g.Old == "sent"
	}
	for key, wasShown := range shown {
		if err := e.settle(ctx, tx, userID, projectID, key, wasShown); err != nil {
			return false, err
		}
	}
	return len(gone) > 0, nil
}

// settle tells the user's devices that items of a conversation were handled: with nothing open
// left there its notification is withdrawn (when one was shown), otherwise only the count moves.
func (e *Engine) settle(ctx context.Context, tx *core.Tx, userID, projectID, key string, wasShown bool) error {
	var left int
	if err := store.QueryRow(ctx, tx, `SELECT count(*) FROM at_notification_items WHERE user_id = $1 AND collapse_key = $2
		AND status <> 'resolved'`, userID, key).Scan(&left); err != nil {
		return err
	}
	total, err := unreadTotal(ctx, tx, userID)
	if err != nil {
		return err
	}
	n := Notification{Op: OpBadge, Tag: key, ProjectID: projectID, UnreadTotal: total}
	if left > 0 || !wasShown {
		return emit(ctx, tx, userID, n)
	}
	n.Op = OpDismiss
	if err := emit(ctx, tx, userID, n); err != nil {
		return err
	}
	return e.queueDevices(ctx, tx, userID, deliverArgs{Action: OpDismiss, Note: n})
}

// unreadTotal is the app badge: what the inbox lists (store.UserWaiting).
func unreadTotal(ctx context.Context, q core.DB, userID string) (int, error) {
	var n int
	err := store.QueryRow(ctx, q, store.UserWaiting, userID).Scan(&n)
	return n, err
}

// UnreadTotal is unreadTotal on the pool (GET /api/me/notifications).
func (e *Engine) UnreadTotal(ctx context.Context, userID string) (int, error) {
	return unreadTotal(ctx, e.cs.Pool, userID)
}

// Badge is the user stream's greeting (events.Source.Greet): the app badge as an unstored
// "badge" notification, so a client that missed the dismissals while away still settles.
func (e *Engine) Badge(userID string) func(ctx context.Context) (string, json.RawMessage, error) {
	return func(ctx context.Context) (string, json.RawMessage, error) {
		total, err := e.UnreadTotal(ctx, userID)
		if err != nil {
			return "", nil, err
		}
		data, err := json.Marshal(Notification{Op: OpBadge, Tag: "badge", UnreadTotal: total})
		return EventType, data, err
	}
}

// Request records a notify_user call: emp's message m (already posted) asks the user to reply.
// summary is the notification body ("" = an excerpt of the message).
func (e *Engine) Request(ctx context.Context, tx *core.Tx, emp core.Employee, m core.Message, summary string) error {
	var p struct {
		UserID string
		Kind   string
	}
	if err := store.Raw(ctx, tx, `SELECT user_id, kind FROM at_projects WHERE id = $1`, emp.ProjectID).Scan(&p).Error; err != nil {
		return err
	}
	no, err := core.ThreadNoOf(ctx, tx, emp.WorkThreadID())
	if err != nil {
		return err
	}
	if strings.TrimSpace(summary) == "" {
		summary = m.Content
	}
	it := item{Kind: KindAIRequest, SourceID: fmt.Sprintf("msg:%d", m.ID), ConversationID: m.ConversationID, ThreadID: emp.WorkThreadID(),
		ThreadNo: no, Summary: clip(summary, bodyRunes), URL: fmt.Sprintf("%s?msg=%d", core.ProjectPath(emp.ProjectID, p.Kind == "session", no), m.ID), At: m.CreatedAt}
	if _, err := e.open(ctx, tx, p.UserID, emp.ProjectID, it); err != nil {
		return err
	}
	tx.NotifyProjectWaiting(emp.ProjectID)
	return nil
}

func collapseKey(conversationID string) string { return "conv:" + conversationID }

// coalesceArgs is a notification_coalesce job: notify the user's new items of one conversation.
// Slot is the window the job closes; the items of one window share one job (unique by args).
type coalesceArgs struct {
	UserID      string `json:"user_id"`
	CollapseKey string `json:"collapse_key"`
	Slot        int64  `json:"slot"`
}

// Kind implements river.JobArgs.
func (coalesceArgs) Kind() string { return "notification_coalesce" }

type coalesceWorker struct {
	river.WorkerDefaults[coalesceArgs]
	e *Engine
}

func (w *coalesceWorker) Work(ctx context.Context, job *river.Job[coalesceArgs]) error {
	return w.e.cs.InTx(ctx, func(tx *core.Tx) error { return w.e.coalesce(ctx, tx, job.Args.UserID, job.Args.CollapseKey) })
}

func (e *Engine) queueCoalesce(ctx context.Context, tx *core.Tx, userID, key string) error {
	sqlTx, err := tx.SQLTx()
	if err != nil {
		return err
	}
	window := max(e.CoalesceWindow, time.Millisecond)
	slot := e.Now().UnixNano()/int64(window) + 1
	return e.jobs.InsertTx(ctx, sqlTx, coalesceArgs{UserID: userID, CollapseKey: key, Slot: slot},
		&river.InsertOpts{ScheduledAt: time.Unix(0, slot*int64(window)), MaxAttempts: 5, UniqueOpts: river.UniqueOpts{ByArgs: true}})
}

// Text limits of a notification.
const (
	titleRunes = 80
	bodyRunes  = 140
)

// clip puts s on one line (runs of white space become one space) and cuts it to n runes.
func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}
