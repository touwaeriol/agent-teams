package notify

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// waitFallback supplies a readable body when a waiting item carries no detail of its own.
var waitFallback = map[string]string{
	core.WaitQuestion:   "有提问等你回答",
	core.WaitApproval:   "有请求等你确认",
	core.WaitAcceptance: "PR 已就绪，等你验收合并",
	core.WaitAIRequest:  "等你回复",
	core.WaitMilestones: "里程碑草稿待你确认",
	core.WaitReminder:   "定时提醒到点",
	core.WaitStalled:    "任务停住，等你处理",
	core.WaitFailed:     "任务执行失败，等你处理",
	core.WaitLeadDown:   "组长离线或无可用节点，等你处理",
}

// summaryOf is the body line of something waiting: a card says who asks and what, a request its
// summary, and the rest why (preserving a distinct item title when it does not repeat the thread).
func summaryOf(w core.WaitingItem) string {
	if w.QuestionID != nil {
		return joinLine(w.Detail, w.Title, waitFallback[w.Kind])
	}
	if w.Kind == core.WaitAIRequest {
		if w.Title != "" && w.Title != w.ThreadTitle {
			return clip(w.Title, bodyRunes)
		}
		return clip(cmp.Or(w.Detail, w.Title, waitFallback[w.Kind]), bodyRunes)
	}
	if w.Title != "" && w.Title != w.ThreadTitle {
		if w.Detail != "" && !strings.Contains(w.Detail, w.Title) {
			return clip(w.Detail+"："+w.Title, bodyRunes)
		}
		return clip(cmp.Or(w.Detail, w.Title), bodyRunes)
	}
	return clip(cmp.Or(w.Detail, waitFallback[w.Kind]), bodyRunes)
}

func joinLine(head, tail, fallback string) string {
	if head != "" && tail != "" {
		return clip(head+"："+tail, bodyRunes)
	}
	return clip(cmp.Or(head, tail, fallback), bodyRunes)
}

// openRow is an item of the conversation being notified.
type openRow struct {
	ID, ProjectID, CollapseKey, Kind, SourceID, Summary, URL, Status string
	ThreadID                                                         *string
	ThreadNo                                                         *int
}

// coalesce notifies the user's pending items of one conversation (the notification_coalesce job):
// items handled meanwhile were resolved by Sync and are not sent; the preferences and the project's
// "成员提问时通知我" may suppress the rest (items blocked only by quiet hours keep held_until so
// they are bundled once quiet hours end). One notification covers everything open there.
func (e *Engine) coalesce(ctx context.Context, tx *core.Tx, userID, key string) error {
	var rows []openRow
	err := store.Raw(ctx, tx, `SELECT id, project_id, collapse_key, kind, source_id, summary, url, status, thread_id, thread_no
		FROM at_notification_items WHERE user_id = $1 AND collapse_key = $2 AND status <> 'resolved'
		ORDER BY created_at, id FOR UPDATE`, userID, key).Scan(&rows).Error
	if err != nil {
		return err
	}
	prefs, err := e.Prefs(ctx, tx, userID)
	if err != nil {
		return err
	}
	silent, err := silentKinds(ctx, tx, rows)
	if err != nil {
		return err
	}
	now := e.Now()
	until, inQuiet := prefs.DND.until(now)
	var send, held, quiet []string
	var shown []openRow
	for _, r := range rows {
		switch {
		case r.Status == "pending" && !silent[r.Kind] && prefs.Allows(r.Kind, r.ProjectID, now):
			send = append(send, r.ID)
			shown = append(shown, r)
		case r.Status == "pending" && !silent[r.Kind] && prefs.allowsFeed(r.Kind, r.ProjectID) && inQuiet:
			held = append(held, r.ID)
		case r.Status == "pending":
			quiet = append(quiet, r.ID)
		case r.Status == "sent":
			shown = append(shown, r)
		}
	}
	if err := setItemStatus(ctx, tx, quiet, "suppressed", now, nil); err != nil {
		return err
	}
	if err := setItemStatus(ctx, tx, held, "suppressed", now, &until); err != nil || len(send) == 0 {
		return err
	}
	if err := setItemStatus(ctx, tx, send, "sent", now, nil); err != nil {
		return err
	}
	n, err := e.compose(ctx, tx, userID, key, shown)
	if err != nil {
		return err
	}
	if err := emit(ctx, tx, userID, n); err != nil {
		return err
	}
	sources := make([]string, len(shown))
	for i, r := range shown {
		sources[i] = r.SourceID
	}
	return e.queueDevices(ctx, tx, userID, deliverArgs{Action: OpSend, Note: n, Sources: sources})
}

// askKinds are the items the project setting delivery.notify_on_ask switches.
var askKinds = map[string]bool{KindQuestion: true, KindApproval: true}

// silentKinds are the kinds the project of rows (one conversation, so one project) keeps quiet:
// with "成员提问时通知我" off its questions and approvals stay open (counted, listed) but notify nothing.
func silentKinds(ctx context.Context, tx *core.Tx, rows []openRow) (map[string]bool, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	return projectSilentKinds(ctx, tx, rows[0].ProjectID)
}

func projectSilentKinds(ctx context.Context, tx *core.Tx, projectID string) (map[string]bool, error) {
	d, err := core.DeliveryOf(ctx, tx, projectID)
	if err != nil || d.NotifyOnAsk {
		return nil, err
	}
	return askKinds, nil
}

func setItemStatus(ctx context.Context, tx *core.Tx, ids []string, status string, now time.Time, heldUntil *time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := store.Exec(ctx, tx, `UPDATE at_notification_items SET status = $2, held_until = $4,
		notified_at = CASE WHEN $2 = 'sent' THEN $3 ELSE notified_at END,
		resolved_at = CASE WHEN $2 = 'resolved' THEN $3 ELSE resolved_at END
		WHERE id = ANY($1)`, ids, status, now, heldUntil)
	return err
}

// compose builds the notification of a conversation's shown items (the latest one leads).
func (e *Engine) compose(ctx context.Context, tx *core.Tx, userID, key string, shown []openRow) (Notification, error) {
	latest := shown[len(shown)-1]
	title, session, err := titleAndKindOf(ctx, tx, latest.ProjectID, latest.ThreadID, latest.ThreadNo)
	if err != nil {
		return Notification{}, err
	}
	total, err := unreadTotal(ctx, tx, userID)
	if err != nil {
		return Notification{}, err
	}
	summary := cmp.Or(latest.Summary, waitFallback[latest.Kind])
	body := summary
	if len(shown) > 1 {
		body = clip(fmt.Sprintf("有 %d 项需要你处理：%s", len(shown), summary), bodyRunes)
	}
	target := latest.URL
	if target == "" {
		target = defaultItemURL(latest, session)
	}
	return Notification{Op: OpSend, ID: latest.ID, Tag: key, Kind: latest.Kind, Title: title, Body: body, URL: target,
		ProjectID: latest.ProjectID, ThreadNo: latest.ThreadNo, UnreadTotal: total}, nil
}

func defaultItemURL(r openRow, session bool) string {
	switch r.Kind {
	case core.WaitMilestones, KindMilestoneDone, KindObserver:
		return "/projects/" + r.ProjectID + "/overview"
	case KindDigest:
		return "/inbox?tab=activity"
	}
	return core.ProjectPath(r.ProjectID, session, r.ThreadNo)
}

// titleOf names where the items wait: "project · #12 thread", a session's title, or
// "project · 统筹" for the coordinator.
func titleOf(ctx context.Context, tx *core.Tx, projectID string, threadID *string, threadNo *int) (string, error) {
	title, _, err := titleAndKindOf(ctx, tx, projectID, threadID, threadNo)
	return title, err
}

func titleAndKindOf(ctx context.Context, tx *core.Tx, projectID string, threadID *string, threadNo *int) (string, bool, error) {
	var p struct{ Name, Kind string }
	if err := store.Raw(ctx, tx, `SELECT name, kind FROM at_projects WHERE id = $1`, projectID).Scan(&p).Error; err != nil {
		return "", false, err
	}
	session := p.Kind == "session"
	if threadID == nil || threadNo == nil {
		return clip(p.Name+" · 统筹", titleRunes), session, nil
	}
	var title string
	if err := store.QueryRow(ctx, tx, `SELECT COALESCE((SELECT title FROM at_threads WHERE id = $1), '')`, *threadID).Scan(&title); err != nil {
		return "", session, err
	}
	if session {
		return clip(cmp.Or(title, p.Name), titleRunes), true, nil
	}
	return clip(fmt.Sprintf("%s · #%d %s", p.Name, *threadNo, title), titleRunes), false, nil
}
