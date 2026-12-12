package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/riverqueue/river"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// item is one thing waiting on the user, as Sync finds it.
type item struct {
	Kind           string
	SourceID       string
	ConversationID string
	ThreadID       *string
	ThreadNo       *int
	Summary        string
	URL            string
}

// place is where an item lives: its project and, for a thread or session, its thread.
type place struct {
	ProjectID string
	Session   bool // project kind session: the page is /sessions/{project}
	ThreadNo  *int
}

// path is the page of the place.
func (p place) path() string {
	switch {
	case p.Session:
		return "/sessions/" + p.ProjectID
	case p.ThreadNo != nil:
		return fmt.Sprintf("/projects/%s/threads/%d", p.ProjectID, *p.ThreadNo)
	default:
		return "/projects/" + p.ProjectID
	}
}

// Sync brings the project's open items in line with what waits on the user (core.Store.Waiting):
// new cards and acceptances are queued for a notification, handled ones resolved, and a
// conversation left with nothing open has its notification withdrawn. Errors are logged.
func (e *Engine) Sync(ctx context.Context, projectID string) {
	ctx = context.WithoutCancel(ctx)
	if err := e.cs.InTx(ctx, func(tx *core.Tx) error { return e.sync(ctx, tx, projectID) }); err != nil {
		e.log.WarnContext(ctx, "sync notifications", "project_id", projectID, "err", err)
	}
}

func (e *Engine) sync(ctx context.Context, tx *core.Tx, projectID string) error {
	var p struct {
		UserID string
		Kind   string
	}
	err := store.Raw(ctx, tx, `SELECT user_id, kind FROM at_projects WHERE id = $1`, projectID).Scan(&p).Error
	if err != nil || p.UserID == "" {
		return err // the project is gone: its items went with it
	}
	// One sync per project at a time, so two commits never both withdraw or both queue.
	if _, err := store.Exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtext('notify:' || $1))`, projectID); err != nil {
		return err
	}
	open, err := waitingItems(ctx, tx, projectID, p.Kind == "session")
	if err != nil {
		return err
	}
	for _, it := range open {
		if err := e.open(ctx, tx, p.UserID, projectID, it); err != nil {
			return err
		}
	}
	return e.resolve(ctx, tx, p.UserID, projectID, open)
}

// waitingItems lists the cards to the user and the acceptances that wait on the user in a project
// (store.UserCardOpen, store.ReviewAwaitsUser).
func waitingItems(ctx context.Context, tx *core.Tx, projectID string, session bool) ([]item, error) {
	var cards []struct {
		ID, ConversationID, Kind, Asker, Text string
		ThreadID                              *string
		No                                    *int
		Detail                                []byte
	}
	err := store.Raw(ctx, tx, `SELECT q.id, q.conversation_id, q.kind, q.asker, q.text, q.thread_id, t.no, q.detail
		FROM at_questions q LEFT JOIN at_threads t ON t.id = q.thread_id
		WHERE q.project_id = $1 AND `+store.UserCardOpen+` AND q.kind IN ('question', 'approval') ORDER BY q.created_at`, projectID).
		Scan(&cards).Error
	if err != nil {
		return nil, err
	}
	var reviews []struct {
		ID         string
		No         int
		MergeError *string
	}
	err = store.Raw(ctx, tx, `SELECT t.id, t.no, t.merge_error FROM at_threads t JOIN at_projects p ON p.id = t.project_id
		WHERE t.project_id = $1 AND `+store.ReviewAwaitsUser+` ORDER BY t.no`, projectID).Scan(&reviews).Error
	if err != nil {
		return nil, err
	}
	out := make([]item, 0, len(cards)+len(reviews))
	for _, q := range cards {
		at := place{ProjectID: projectID, Session: session, ThreadNo: q.No}
		out = append(out, item{Kind: q.Kind, SourceID: "q:" + q.ConversationID + ":" + q.ID, ConversationID: q.ConversationID,
			ThreadID: q.ThreadID, ThreadNo: q.No, Summary: cardSummary(q.Kind, q.Asker, q.Text, q.Detail), URL: at.path() + "?card=" + q.ID})
	}
	for _, t := range reviews {
		at := place{ProjectID: projectID, ThreadNo: &t.No}
		out = append(out, item{Kind: KindAcceptance, SourceID: "review:" + t.ID, ConversationID: t.ID, ThreadID: &t.ID, ThreadNo: &t.No,
			Summary: acceptanceSummary(t.MergeError), URL: at.path() + "?card=review"})
	}
	return out, nil
}

// open records an open item; a new one (or one open again, like a second acceptance round after
// rework) is queued for a notification. An item already open is left alone (notified once).
func (e *Engine) open(ctx context.Context, tx *core.Tx, userID, projectID string, it item) error {
	var keys []string
	err := store.Raw(ctx, tx, `INSERT INTO at_notification_items (id, user_id, project_id, conversation_id, thread_id, thread_no,
			collapse_key, kind, source_id, summary, url, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'pending')
		ON CONFLICT (user_id, source_id) DO UPDATE SET status = 'pending', summary = EXCLUDED.summary, url = EXCLUDED.url,
			notified_at = NULL, resolved_at = NULL, created_at = now()
		WHERE at_notification_items.status = 'resolved'
		RETURNING collapse_key`, core.NewID("ntf"), userID, projectID, it.ConversationID, it.ThreadID, it.ThreadNo,
		collapseKey(it.ConversationID), it.Kind, it.SourceID, it.Summary, it.URL).Scan(&keys).Error
	if err != nil || len(keys) == 0 {
		return err
	}
	return e.queueCoalesce(ctx, tx, userID, keys[0])
}

// resolve closes the project's items that no longer wait on the user: cards and acceptances not in
// open, notify_user requests the user answered in the chat (or whose conversation went away or thread
// stopped: orchestrator stopsAsking).
func (e *Engine) resolve(ctx context.Context, tx *core.Tx, userID, projectID string, open []item) error {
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
		WHERE old.id = i.id AND i.project_id = $1 AND i.status <> 'resolved' AND CASE WHEN i.kind = 'ai_request' THEN
			NOT EXISTS (SELECT 1 FROM at_conversations c WHERE c.id = i.conversation_id)
			OR EXISTS (SELECT 1 FROM at_messages m WHERE m.conversation_id = i.conversation_id AND m.role = 'user'
				AND m.id > substr(i.source_id, 5)::bigint)
			OR EXISTS (SELECT 1 FROM at_threads t WHERE t.id = i.thread_id AND t.status IN ('done', 'failed', 'archived', 'paused'))
		ELSE NOT (i.source_id = ANY($2)) END
		RETURNING i.collapse_key, old.status AS old`, projectID, sources).Scan(&gone).Error
	if err != nil {
		return err
	}
	shown := map[string]bool{}
	for _, g := range gone {
		shown[g.CollapseKey] = shown[g.CollapseKey] || g.Old == "sent"
	}
	for key, wasShown := range shown {
		if err := e.settle(ctx, tx, userID, projectID, key, wasShown); err != nil {
			return err
		}
	}
	return nil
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
	at := place{ProjectID: emp.ProjectID, Session: p.Kind == "session", ThreadNo: no}
	it := item{Kind: KindAIRequest, SourceID: fmt.Sprintf("msg:%d", m.ID), ConversationID: m.ConversationID, ThreadID: emp.WorkThreadID(),
		ThreadNo: no, Summary: clip(summary, bodyRunes), URL: fmt.Sprintf("%s?msg=%d", at.path(), m.ID)}
	return e.open(ctx, tx, p.UserID, emp.ProjectID, it)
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
