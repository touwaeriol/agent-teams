package core

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TimelineLimit caps the items AgentRunTimeline returns.
const TimelineLimit = 500

// RunTimelineItem is one chronological milestone or event in a run's execution.
type RunTimelineItem struct {
	At    time.Time
	Kind  string
	Text  string
	Actor string
}

var timelineKindOrder = map[string]int{
	"spawned":     1,
	"queued":      2,
	"started":     3,
	"tool":        4,
	"progress":    5,
	"message":     6,
	"question":    7,
	"deliverable": 8,
	"warned":      9,
	"interrupted": 10,
	"finished":    11,
	"merged":      12,
}

// AgentRunTimeline merges lifecycle timestamps, activities, messages, questions, deliverables
// and branch merges of r into an ascending timeline (at most TimelineLimit items).
func AgentRunTimeline(ctx context.Context, q DB, r AgentRun) ([]RunTimelineItem, error) {
	items := []RunTimelineItem{{
		At: r.CreatedAt, Kind: "spawned", Actor: "lead",
		Text: firstText(r.Title, clipText(r.Instruction, 200)),
	}}
	if r.Status == RunQueued || r.QueueReason != "" {
		items = append(items, RunTimelineItem{
			At: r.CreatedAt, Kind: "queued", Actor: "platform",
			Text: firstText(r.QueueReason, "排队等待运行槽位"),
		})
	}
	if r.StartedAt != nil {
		items = append(items, RunTimelineItem{
			At: *r.StartedAt, Kind: "started", Actor: r.Handle,
			Text: runStartText(r),
		})
	}
	if r.WarnedAt != nil {
		items = append(items, RunTimelineItem{
			At: *r.WarnedAt, Kind: "warned", Actor: "platform",
			Text: fmt.Sprintf("超时预警（%d 分钟）", r.TimeoutMin),
		})
	}
	if r.FinishedAt != nil {
		items = append(items, RunTimelineItem{
			At: *r.FinishedAt, Kind: "finished", Actor: r.Handle,
			Text: runFinishText(r),
		})
	}

	steps := []func(context.Context, DB, AgentRun, *[]RunTimelineItem) error{
		appendRunActivities,
		appendRunInterruptions,
		appendRunMessages,
		appendRunQuestions,
		appendRunDeliverables,
		appendRunMerges,
	}
	for _, step := range steps {
		if err := step(ctx, q, r, &items); err != nil {
			return nil, err
		}
	}

	slices.SortStableFunc(items, func(a, b RunTimelineItem) int {
		if c := a.At.Compare(b.At); c != 0 {
			return c
		}
		return cmp.Compare(timelineKindOrder[a.Kind], timelineKindOrder[b.Kind])
	})
	if len(items) > TimelineLimit {
		kept := make([]RunTimelineItem, 0, TimelineLimit)
		kept = append(kept, items[0])
		kept = append(kept, items[len(items)-(TimelineLimit-1):]...)
		items = kept
	}
	return items, nil
}

func appendRunActivities(ctx context.Context, q DB, r AgentRun, out *[]RunTimelineItem) error {
	rows, err := store.Query(ctx, q, `SELECT COALESCE(payload->>'kind', ''), COALESCE(payload->>'text', ''), created_at
		FROM at_events WHERE project_id = $1 AND thread_id = $2 AND type = 'activity' AND actor = $3
		ORDER BY seq DESC LIMIT $4`, r.ProjectID, r.ThreadID, r.Handle, TimelineLimit)
	if err != nil {
		return err
	}
	defer rows.Close()
	hasProgress := false
	var batch []RunTimelineItem
	for rows.Next() {
		var rawKind, text string
		var at time.Time
		if err := rows.Scan(&rawKind, &text, &at); err != nil {
			return err
		}
		kind := "tool"
		if rawKind == "progress" {
			kind = "progress"
			hasProgress = true
		}
		batch = append(batch, RunTimelineItem{At: at, Kind: kind, Text: text, Actor: r.Handle})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	slices.Reverse(batch)
	*out = append(*out, batch...)
	if !hasProgress && r.Progress != "" {
		*out = append(*out, RunTimelineItem{At: r.UpdatedAt, Kind: "progress", Text: r.Progress, Actor: r.Handle})
	}
	return nil
}

func appendRunInterruptions(ctx context.Context, q DB, r AgentRun, out *[]RunTimelineItem) error {
	rows, err := store.Query(ctx, q, `SELECT created_at FROM at_events
		WHERE project_id = $1 AND thread_id = $2 AND type = 'agent_run'
			AND payload->>'run_id' = $3 AND payload->>'status' = 'interrupted'
		ORDER BY seq ASC LIMIT 50`, r.ProjectID, r.ThreadID, r.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var at time.Time
		if err := rows.Scan(&at); err != nil {
			return err
		}
		n++
		*out = append(*out, RunTimelineItem{At: at, Kind: "interrupted", Text: firstText(r.ErrorKind, "运行中断"), Actor: "platform"})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if n == 0 && r.Status == RunInterrupted {
		*out = append(*out, RunTimelineItem{At: r.UpdatedAt, Kind: "interrupted", Text: firstText(r.ErrorKind, "运行中断"), Actor: "platform"})
	}
	return nil
}

func appendRunMessages(ctx context.Context, q DB, r AgentRun, out *[]RunTimelineItem) error {
	rows, err := store.Query(ctx, q, `SELECT COALESCE(NULLIF(author, ''), role), content, COALESCE(meta->'event'->>'type', ''), created_at
		FROM at_messages WHERE conversation_id = $1 AND meta->>'to' = $2
		ORDER BY id ASC LIMIT 200`, r.ThreadID, r.Handle)
	if err != nil {
		return err
	}
	defer rows.Close()
	firstSkipped := false
	for rows.Next() {
		var actor, content, evType string
		var at time.Time
		if err := rows.Scan(&actor, &content, &evType, &at); err != nil {
			return err
		}
		if evType == "brief" || (!firstSkipped && content == r.Instruction) {
			firstSkipped = true
			continue
		}
		*out = append(*out, RunTimelineItem{At: at, Kind: "message", Text: clipText(content, 200), Actor: firstText(actor, "user")})
	}
	return rows.Err()
}

func appendRunQuestions(ctx context.Context, q DB, r AgentRun, out *[]RunTimelineItem) error {
	rows, err := store.Query(ctx, q, `SELECT text, created_at FROM at_questions
		WHERE conversation_id = $1 AND asker = $2 ORDER BY created_at ASC LIMIT 100`, r.ThreadID, r.Handle)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var text string
		var at time.Time
		if err := rows.Scan(&text, &at); err != nil {
			return err
		}
		*out = append(*out, RunTimelineItem{At: at, Kind: "question", Text: clipText(text, 200), Actor: r.Handle})
	}
	return rows.Err()
}

func appendRunDeliverables(ctx context.Context, q DB, r AgentRun, out *[]RunTimelineItem) error {
	rows, err := store.Query(ctx, q, `SELECT title, created_at FROM at_deliverables
		WHERE project_id = $1 AND COALESCE(thread_id, '') = $2 AND published_by = $3
		ORDER BY created_at ASC LIMIT 100`, r.ProjectID, r.ThreadID, r.Handle)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var title string
		var at time.Time
		if err := rows.Scan(&title, &at); err != nil {
			return err
		}
		*out = append(*out, RunTimelineItem{At: at, Kind: "deliverable", Text: title, Actor: r.Handle})
	}
	return rows.Err()
}

func appendRunMerges(ctx context.Context, q DB, r AgentRun, out *[]RunTimelineItem) error {
	if r.Branch == "" {
		return nil
	}
	rows, err := store.Query(ctx, q, `SELECT COALESCE(MAX(target_branch), ''), MAX(updated_at)
		FROM at_merge_queue WHERE thread_id = $1 AND head_branch = $2 AND status = 'merged'
		GROUP BY COALESCE(handle, id) ORDER BY 2 ASC LIMIT 50`, r.ThreadID, r.Branch)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var target string
		var at time.Time
		if err := rows.Scan(&target, &at); err != nil {
			return err
		}
		text := "已合并到讨论串分支"
		if target != "" {
			text = "已合并到 " + target
		}
		*out = append(*out, RunTimelineItem{At: at, Kind: "merged", Text: text, Actor: "lead"})
	}
	return rows.Err()
}

func runStartText(r AgentRun) string {
	if r.Spec.Model != "" {
		return r.Spec.Runtime + " · " + r.Spec.Model
	}
	return firstText(r.Spec.Runtime, r.DefName)
}

func runFinishText(r AgentRun) string {
	if s := strings.TrimSpace(resultSummary(r.Result)); s != "" {
		return clipText(s, 200)
	}
	return firstText(r.ErrorKind, r.Status)
}

// resultSummary is the summary of a stored protocol.AgentResult (empty when there is none).
func resultSummary(raw json.RawMessage) string {
	var res struct {
		Summary string `json:"summary"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &res) != nil {
		return ""
	}
	return res.Summary
}

func firstText(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func clipText(s string, maxRunes int) string {
	rs := []rune(s)
	if len(rs) <= maxRunes {
		return s
	}
	return string(rs[:maxRunes]) + "…"
}
