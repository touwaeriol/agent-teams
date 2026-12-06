package core

import (
	"context"
	"time"
)

// RunUsage aggregates token and cost rows of a run across its sessions.
type RunUsage struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	CostUSD          float64
	Turns            int
}

// AgentRunFacts is what a run's card shows besides its row: its thread, its node's name,
// whether merge_branch merged its branch into the thread branch, and its real-time usage.
type AgentRunFacts struct {
	ID          string
	ThreadNo    int
	ThreadTitle string
	NodeName    string
	Merged      bool
	Usage       RunUsage
}

// AgentRunFactsOf returns the facts of a thread's runs by run id.
func AgentRunFactsOf(ctx context.Context, q DB, threadID string) (map[string]AgentRunFacts, error) {
	return agentRunFactsWhere(ctx, q, "r.thread_id = $1", threadID)
}

func agentRunFactsWhere(ctx context.Context, q DB, where string, args ...any) (map[string]AgentRunFacts, error) {
	type row struct {
		ID               string
		ThreadNo         int
		ThreadTitle      string
		NodeName         string
		Merged           bool
		InputTokens      int64
		OutputTokens     int64
		CacheReadTokens  int64
		CacheWriteTokens int64
		CostUSD          float64
		Turns            int
	}
	rows, err := rawAll[row](ctx, q, `SELECT r.id, COALESCE(t.no, 0) AS thread_no, COALESCE(t.title, '') AS thread_title,
		COALESCE(n.name, '') AS node_name,
		r.branch <> '' AND EXISTS (SELECT 1 FROM at_merge_queue m WHERE m.thread_id = r.thread_id
			AND m.head_branch = r.branch AND m.status = 'merged') AS merged,
		COALESCE(u.input_tokens, 0) AS input_tokens, COALESCE(u.output_tokens, 0) AS output_tokens,
		COALESCE(u.cache_read_tokens, 0) AS cache_read_tokens, COALESCE(u.cache_write_tokens, 0) AS cache_write_tokens,
		COALESCE(u.cost_usd, 0)::float8 AS cost_usd, COALESCE(u.turns, 0)::int AS turns
		FROM at_agent_runs r
		LEFT JOIN at_threads t ON t.id = r.thread_id
		LEFT JOIN at_nodes n ON n.id = r.node_id
		LEFT JOIN (
			SELECT s.run_id,
				SUM(COALESCE(u.input_tokens, 0))::bigint AS input_tokens,
				SUM(COALESCE(u.output_tokens, 0))::bigint AS output_tokens,
				SUM(COALESCE(u.cache_read_tokens, 0))::bigint AS cache_read_tokens,
				SUM(COALESCE(u.cache_write_tokens, 0))::bigint AS cache_write_tokens,
				SUM(COALESCE(u.cost_usd, 0))::float8 AS cost_usd,
				COUNT(u.session_id)::int AS turns
			FROM at_agent_sessions s
			JOIN at_usage u ON u.session_id = s.id
			WHERE s.run_id IS NOT NULL
			GROUP BY s.run_id
		) u ON u.run_id = r.id
		WHERE `+where, args...)
	out := make(map[string]AgentRunFacts, len(rows))
	for _, x := range rows {
		out[x.ID] = AgentRunFacts{
			ID: x.ID, ThreadNo: x.ThreadNo, ThreadTitle: x.ThreadTitle, NodeName: x.NodeName, Merged: x.Merged,
			Usage: RunUsage{
				InputTokens: x.InputTokens, OutputTokens: x.OutputTokens,
				CacheReadTokens: x.CacheReadTokens, CacheWriteTokens: x.CacheWriteTokens,
				CostUSD: x.CostUSD, Turns: x.Turns,
			},
		}
	}
	return out, err
}

// AgentRunFactsByIDs returns the facts of the given run ids in bulk.
func AgentRunFactsByIDs(ctx context.Context, q DB, ids []string) (map[string]AgentRunFacts, error) {
	if len(ids) == 0 {
		return map[string]AgentRunFacts{}, nil
	}
	return agentRunFactsWhere(ctx, q, "r.id = ANY($1)", ids)
}

// OfficeAgentRuns lists the project's open runs and runs finished since finishedSince, newest first.
func OfficeAgentRuns(ctx context.Context, q DB, userID, projectID string, finishedSince time.Time, limit int) ([]AgentRun, error) {
	return find[AgentRun](agentRuns(ctx, q).
		Where("project_id = ? AND user_id = ? AND (status IN ? OR finished_at >= ?)", projectID, userID, RunOpen, finishedSince).
		Order("created_at DESC, id DESC").Limit(limit))
}
