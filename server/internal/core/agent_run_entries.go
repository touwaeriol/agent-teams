package core

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// RunEntryLimit caps the entries ListRunEntries returns (the latest ones).
const RunEntryLimit = 500

// Run conversation entry kinds (at_agent_run_entries.kind).
const (
	RunEntryMessage  = "message"
	RunEntryThinking = "thinking"
	RunEntryTool     = "tool"
	RunEntrySystem   = "system"
)

// RunEntry is one line of a sub-agent run's conversation: a message to or from it, its thinking,
// a tool call (output and outcome filled in once it ends) or a platform notice.
type RunEntry struct {
	ID         int64
	RunID      string
	Kind       string
	Role       string // lead | user | assistant | error | progress
	Author     string
	Content    string
	Tool       string
	Category   string
	ToolUseID  string
	Summary    string
	Input      string
	Output     string
	OK         *bool
	DurationMS *int
	CreatedAt  time.Time
}

const runEntryColumns = `id, run_id, kind, role, author, content, tool, category, tool_use_id, summary, input, output, ok, duration_ms, created_at`

// AppendRunEntry records an entry (created now unless e.CreatedAt is set) and returns its id.
func AppendRunEntry(ctx context.Context, q DB, e RunEntry) (int64, error) {
	return insertRunEntry(ctx, q, e, "")
}

// AppendRunReply records an assistant reply unless the run's latest entry is the same reply
// (Claude and Codex send a turn's last text again as the final one) and returns its id, 0 when skipped.
func AppendRunReply(ctx context.Context, q DB, e RunEntry) (int64, error) {
	e.Kind, e.Role = RunEntryMessage, "assistant"
	return insertRunEntry(ctx, q, e, `WHERE NOT EXISTS (SELECT 1 FROM (SELECT kind, role, content FROM at_agent_run_entries
		WHERE run_id = $1 ORDER BY id DESC LIMIT 1) last WHERE last.kind = $2 AND last.role = $3 AND last.content = $5)`)
}

func insertRunEntry(ctx context.Context, q DB, e RunEntry, guard string) (int64, error) {
	var at *time.Time
	if !e.CreatedAt.IsZero() {
		at = &e.CreatedAt
	}
	var id int64
	err := store.QueryRow(ctx, q, `INSERT INTO at_agent_run_entries (run_id, kind, role, author, content, tool, category,
		tool_use_id, summary, input, output, ok, duration_ms, created_at)
		SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::boolean, $13::int, COALESCE($14::timestamptz, now()) `+guard+`
		RETURNING id`, e.RunID, e.Kind, e.Role, e.Author, e.Content, e.Tool, e.Category, e.ToolUseID, e.Summary, e.Input,
		e.Output, e.OK, e.DurationMS, at).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// EmitRunEntry tells the pages that the run's entry id was added or filled in (agent_run_entry).
func (tx *Tx) EmitRunEntry(ctx context.Context, run AgentRun, id int64, kind string) error {
	_, err := tx.Emit(ctx, run.ProjectID, &run.ThreadID, EvAgentRunEntry, "",
		map[string]any{"thread_id": run.ThreadID, "handle": run.Handle, "run_id": run.ID, "entry_id": id, "kind": kind})
	return err
}

// CompleteRunToolEntry fills in the outcome, duration and output of the run's latest call of
// toolUseID and returns its id, 0 when the call was never recorded.
func CompleteRunToolEntry(ctx context.Context, q DB, runID, toolUseID string, ok bool, durationMS int, output string) (int64, error) {
	if toolUseID == "" {
		return 0, nil
	}
	var id int64
	err := store.QueryRow(ctx, q, `UPDATE at_agent_run_entries SET ok = $3, duration_ms = $4, output = $5
		WHERE id = (SELECT id FROM at_agent_run_entries WHERE run_id = $1 AND tool_use_id = $2 ORDER BY id DESC LIMIT 1)
		RETURNING id`, runID, toolUseID, ok, durationMS, output).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// ListRunEntries returns the run's conversation, oldest first (the latest RunEntryLimit). A run
// from before the entries were kept gets one pieced together from its instruction, the messages
// to it, its activity and its result (outputTail, else the result's summary).
func ListRunEntries(ctx context.Context, q DB, r AgentRun, outputTail string) ([]RunEntry, error) {
	rows, err := store.Query(ctx, q, `SELECT `+runEntryColumns+` FROM at_agent_run_entries
		WHERE run_id = $1 ORDER BY id DESC LIMIT $2`, r.ID, RunEntryLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RunEntry{}
	for rows.Next() {
		var e RunEntry
		if err := rows.Scan(&e.ID, &e.RunID, &e.Kind, &e.Role, &e.Author, &e.Content, &e.Tool, &e.Category, &e.ToolUseID,
			&e.Summary, &e.Input, &e.Output, &e.OK, &e.DurationMS, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return legacyRunEntries(ctx, q, r, outputTail)
	}
	slices.Reverse(out)
	return out, nil
}

// legacyRunEntries pieces a conversation together for a run without entries (ids are negative:
// they are not rows).
func legacyRunEntries(ctx context.Context, q DB, r AgentRun, outputTail string) ([]RunEntry, error) {
	out := []RunEntry{{Kind: RunEntryMessage, Role: "lead", Author: "lead", Content: r.Instruction, CreatedAt: r.CreatedAt}}
	msgs, err := legacyRunMessages(ctx, q, r)
	if err != nil {
		return nil, err
	}
	var acts []RunTimelineItem
	if err := appendRunActivities(ctx, q, r, &acts); err != nil {
		return nil, err
	}
	out = append(out, msgs...)
	for _, a := range acts {
		e := RunEntry{Kind: RunEntryTool, Role: "assistant", Author: r.Handle, Summary: a.Text, CreatedAt: a.At}
		if a.Kind == "progress" {
			e = RunEntry{Kind: RunEntrySystem, Role: "progress", Author: r.Handle, Content: a.Text, CreatedAt: a.At}
		}
		out = append(out, e)
	}
	slices.SortStableFunc(out, func(a, b RunEntry) int { return a.CreatedAt.Compare(b.CreatedAt) })
	if reply := firstText(strings.TrimSpace(outputTail), strings.TrimSpace(resultSummary(r.Result))); reply != "" {
		out = append(out, RunEntry{Kind: RunEntryMessage, Role: "assistant", Author: r.Handle, Content: reply, CreatedAt: legacyReplyAt(r)})
	}
	if len(out) > RunEntryLimit {
		out = out[len(out)-RunEntryLimit:]
	}
	for i := range out {
		out[i].ID, out[i].RunID = -int64(i+1), r.ID
	}
	return out, nil
}

// legacyRunMessages: the messages sent to the run after its brief.
func legacyRunMessages(ctx context.Context, q DB, r AgentRun) ([]RunEntry, error) {
	rows, err := store.Query(ctx, q, `SELECT role, COALESCE(NULLIF(author, ''), role), content, COALESCE(meta->'event'->>'type', ''), created_at
		FROM at_messages WHERE conversation_id = $1 AND meta->>'to' = $2 ORDER BY id ASC LIMIT $3`, r.ThreadID, r.Handle, RunEntryLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunEntry
	briefSkipped := false
	for rows.Next() {
		var role, author, content, evType string
		var at time.Time
		if err := rows.Scan(&role, &author, &content, &evType, &at); err != nil {
			return nil, err
		}
		if evType == "brief" || (!briefSkipped && strings.HasPrefix(content, r.Instruction)) { // the brief: the instruction and the platform's note
			briefSkipped = true
			continue
		}
		if role != "user" {
			role = "lead"
		}
		out = append(out, RunEntry{Kind: RunEntryMessage, Role: role, Author: author, Content: content, CreatedAt: at})
	}
	return out, rows.Err()
}

// legacyReplyAt dates the result that closes a pieced-together conversation.
func legacyReplyAt(r AgentRun) time.Time {
	if r.FinishedAt != nil {
		return *r.FinishedAt
	}
	return r.UpdatedAt
}
