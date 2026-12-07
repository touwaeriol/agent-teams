package agentrun

import (
	"context"
	"strings"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// eventEntries maps a run's session events to its conversation entries (a zero entry: nothing to show).
var eventEntries = map[protocol.SessionEventKind]func(author string, ev *protocol.SessionEvent) core.RunEntry{
	"thinking": func(author string, ev *protocol.SessionEvent) core.RunEntry {
		return said(core.RunEntryThinking, author, deref(ev.Text))
	},
	"text": func(author string, ev *protocol.SessionEvent) core.RunEntry {
		return said(core.RunEntryMessage, author, deref(ev.Text))
	},
	"tool_started": toolEntry,
	"error":        func(_ string, ev *protocol.SessionEvent) core.RunEntry { return notice(deref(ev.Message)) },
	"rate_limited": func(_ string, ev *protocol.SessionEvent) core.RunEntry {
		return notice("限速中：" + deref(ev.Detail))
	},
}

// RecordEvent writes what a run's session event says into its conversation (at_agent_run_entries;
// tool_ended fills in its call) and tells the pages (agent_run_entry).
func (e *Engine) RecordEvent(ctx context.Context, tx *core.Tx, run core.AgentRun, author string, ev *protocol.SessionEvent) error {
	id, kind, err := recordEvent(ctx, tx, run.ID, author, ev)
	if err != nil || id == 0 {
		return err
	}
	return tx.EmitRunEntry(ctx, run, id, kind)
}

func recordEvent(ctx context.Context, tx *core.Tx, runID, author string, ev *protocol.SessionEvent) (int64, string, error) {
	if ev.Kind == "tool_ended" {
		id, err := core.CompleteRunToolEntry(ctx, tx, runID, deref(ev.ToolUseID), deref(ev.Ok), deref(ev.DurationMS), deref(ev.Output))
		return id, core.RunEntryTool, err
	}
	of, ok := eventEntries[ev.Kind]
	if !ok {
		return 0, "", nil
	}
	entry := of(author, ev)
	if entry.Kind == "" {
		return 0, "", nil
	}
	entry.RunID = runID
	add := core.AppendRunEntry
	if entry.Kind == core.RunEntryMessage {
		add = core.AppendRunReply // the final text repeats the turn's last one
	}
	id, err := add(ctx, tx, entry)
	return id, entry.Kind, err
}

// recordMessage adds a message to the run's conversation (the lead's brief at the run's creation,
// later messages now) and tells the pages.
func recordMessage(ctx context.Context, tx *core.Tx, run core.AgentRun, by Actor, text string, at time.Time) error {
	entry := core.RunEntry{RunID: run.ID, Kind: core.RunEntryMessage, Role: by.Kind, Author: by.Name, Content: text, CreatedAt: at}
	id, err := core.AppendRunEntry(ctx, tx, entry)
	if err != nil {
		return err
	}
	return tx.EmitRunEntry(ctx, run, id, core.RunEntryMessage)
}

// said is the run's own thinking or reply; blank text shows nothing.
func said(kind, author, text string) core.RunEntry {
	text = strings.TrimSpace(text)
	if text == "" {
		return core.RunEntry{}
	}
	return core.RunEntry{Kind: kind, Role: "assistant", Author: author, Content: text}
}

func toolEntry(author string, ev *protocol.SessionEvent) core.RunEntry {
	tool := strings.TrimPrefix(deref(ev.Tool), "mcp__platform__")
	summary := deref(ev.Summary)
	if summary == "" {
		summary = tool
	}
	return core.RunEntry{
		Kind: core.RunEntryTool, Role: "assistant", Author: author, Tool: tool, Category: deref(ev.Category),
		ToolUseID: deref(ev.ToolUseID), Summary: summary, Input: deref(ev.Input),
	}
}

// notice is a platform line in the run's conversation (a session error, a rate limit).
func notice(text string) core.RunEntry {
	if strings.TrimSpace(text) == "" {
		return core.RunEntry{}
	}
	return core.RunEntry{Kind: core.RunEntrySystem, Role: "error", Author: "platform", Content: text}
}
