package notify

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// cardSummary is the body line of an open card: who asks and what.
func cardSummary(kind, asker, text string, detail []byte) string {
	if kind == KindApproval {
		return clip(asker+" 请求确认："+text, bodyRunes)
	}
	if text == "" {
		var d struct {
			Questions []struct {
				Question string `json:"question"`
			} `json:"questions"`
		}
		if json.Unmarshal(detail, &d) == nil && len(d.Questions) > 0 {
			text = d.Questions[0].Question
		}
	}
	return clip(asker+" 提问："+text, bodyRunes)
}

// acceptanceSummary is the body line of a thread waiting on the user's acceptance.
func acceptanceSummary(mergeError *string) string {
	if mergeError != nil && *mergeError != "" {
		return clip("合并未完成，等你处理："+*mergeError, bodyRunes)
	}
	return "PR 已就绪，等你验收合并"
}

// openRow is an item of the conversation being notified.
type openRow struct {
	ID, ProjectID, Kind, SourceID, Summary, URL, Status string
	ThreadID                                            *string
	ThreadNo                                            *int
}

// coalesce notifies the user's pending items of one conversation (the notification_coalesce job):
// items handled meanwhile were resolved by Sync and are not sent; the preferences and the project's
// "成员提问时通知我" may suppress the rest. One notification covers everything open there.
func (e *Engine) coalesce(ctx context.Context, tx *core.Tx, userID, key string) error {
	var rows []openRow
	err := store.Raw(ctx, tx, `SELECT id, project_id, kind, source_id, summary, url, status, thread_id, thread_no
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
	var send, quiet []string
	var shown []openRow
	now := e.Now()
	for _, r := range rows {
		switch {
		case r.Status == "pending" && !silent[r.Kind] && prefs.Allows(r.Kind, r.ProjectID, now):
			send = append(send, r.ID)
			shown = append(shown, r)
		case r.Status == "pending":
			quiet = append(quiet, r.ID)
		case r.Status == "sent":
			shown = append(shown, r)
		}
	}
	if err := setStatus(ctx, tx, quiet, "suppressed"); err != nil || len(send) == 0 {
		return err
	}
	if err := setStatus(ctx, tx, send, "sent"); err != nil {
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
	d, err := core.DeliveryOf(ctx, tx, rows[0].ProjectID)
	if err != nil || d.NotifyOnAsk {
		return nil, err
	}
	return askKinds, nil
}

func setStatus(ctx context.Context, tx *core.Tx, ids []string, status string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := store.Exec(ctx, tx, `UPDATE at_notification_items SET status = $2,
		notified_at = CASE WHEN $2 = 'sent' THEN now() ELSE notified_at END WHERE id = ANY($1)`, ids, status)
	return err
}

// compose builds the notification of a conversation's shown items (the latest one leads).
func (e *Engine) compose(ctx context.Context, tx *core.Tx, userID, key string, shown []openRow) (Notification, error) {
	latest := shown[len(shown)-1]
	title, err := titleOf(ctx, tx, latest.ProjectID, latest.ThreadID, latest.ThreadNo)
	if err != nil {
		return Notification{}, err
	}
	total, err := unreadTotal(ctx, tx, userID)
	if err != nil {
		return Notification{}, err
	}
	body := latest.Summary
	if len(shown) > 1 {
		body = clip(fmt.Sprintf("有 %d 项需要你处理：%s", len(shown), latest.Summary), bodyRunes)
	}
	return Notification{Op: OpSend, ID: latest.ID, Tag: key, Kind: latest.Kind, Title: title, Body: body, URL: latest.URL,
		ProjectID: latest.ProjectID, ThreadNo: latest.ThreadNo, UnreadTotal: total}, nil
}

// titleOf names where the items wait: "project · #12 thread", a session's title, or
// "project · 统筹" for the coordinator.
func titleOf(ctx context.Context, tx *core.Tx, projectID string, threadID *string, threadNo *int) (string, error) {
	var p struct{ Name, Kind string }
	if err := store.Raw(ctx, tx, `SELECT name, kind FROM at_projects WHERE id = $1`, projectID).Scan(&p).Error; err != nil {
		return "", err
	}
	if threadID == nil || threadNo == nil {
		return clip(p.Name+" · 统筹", titleRunes), nil
	}
	var title string
	if err := store.QueryRow(ctx, tx, `SELECT COALESCE((SELECT title FROM at_threads WHERE id = $1), '')`, *threadID).Scan(&title); err != nil {
		return "", err
	}
	if p.Kind == "session" {
		if title == "" {
			title = p.Name
		}
		return clip(title, titleRunes), nil
	}
	return clip(fmt.Sprintf("%s · #%d %s", p.Name, *threadNo, title), titleRunes), nil
}
