package core

import (
	"context"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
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

// AgentRunFactsByIDs returns the facts of the given run ids in bulk.
func AgentRunFactsByIDs(ctx context.Context, q DB, ids []string) (map[string]AgentRunFacts, error) {
	if len(ids) == 0 {
		return map[string]AgentRunFacts{}, nil
	}
	return agentRunFactsWhere(ctx, q, "r.id = ANY($1)", ids)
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
	rows, err := rawAll[row](ctx, q, `WITH target AS (
		SELECT r.id, r.thread_id, r.node_id, r.branch
		FROM at_agent_runs r
		WHERE `+where+`
	), run_usage AS (
		SELECT s.run_id,
			SUM(COALESCE(u.input_tokens, 0))::bigint AS input_tokens,
			SUM(COALESCE(u.output_tokens, 0))::bigint AS output_tokens,
			SUM(COALESCE(u.cache_read_tokens, 0))::bigint AS cache_read_tokens,
			SUM(COALESCE(u.cache_write_tokens, 0))::bigint AS cache_write_tokens,
			SUM(COALESCE(u.cost_usd, 0))::float8 AS cost_usd,
			COUNT(u.session_id)::int AS turns
		FROM at_agent_sessions s
		JOIN at_usage u ON u.session_id = s.id
		WHERE s.run_id IN (SELECT id FROM target)
		GROUP BY s.run_id
	)
	SELECT r.id, COALESCE(t.no, 0) AS thread_no, COALESCE(t.title, '') AS thread_title,
		COALESCE(n.name, '') AS node_name,
		r.branch <> '' AND EXISTS (SELECT 1 FROM at_merge_queue m WHERE m.thread_id = r.thread_id
			AND m.head_branch = r.branch AND m.status = 'merged') AS merged,
		COALESCE(u.input_tokens, 0) AS input_tokens, COALESCE(u.output_tokens, 0) AS output_tokens,
		COALESCE(u.cache_read_tokens, 0) AS cache_read_tokens, COALESCE(u.cache_write_tokens, 0) AS cache_write_tokens,
		COALESCE(u.cost_usd, 0)::float8 AS cost_usd, COALESCE(u.turns, 0)::int AS turns
	FROM target r
	LEFT JOIN at_threads t ON t.id = r.thread_id
	LEFT JOIN at_nodes n ON n.id = r.node_id
	LEFT JOIN run_usage u ON u.run_id = r.id`, args...)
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

// OfficeAgentRuns lists the project's open runs and runs finished since finishedSince, newest first.
func OfficeAgentRuns(ctx context.Context, q DB, userID, projectID string, finishedSince time.Time, limit int) ([]AgentRun, error) {
	return find[AgentRun](agentRuns(ctx, q).
		Where("project_id = ? AND user_id = ? AND thread_id IS NOT NULL AND (status IN ? OR finished_at >= ?)", projectID, userID, RunOpen, finishedSince).
		Order("created_at DESC, id DESC").Limit(limit))
}

// ProjectRunFilter narrows ListProjectAgentRuns.
type ProjectRunFilter struct {
	DefName  string
	ThreadNo int
	Status   []string
	Before   time.Time
	Limit    int
}

// ListProjectAgentRuns lists a project's runs matching f, newest first, returning nextBefore when more remain.
func ListProjectAgentRuns(ctx context.Context, q DB, userID, projectID string, f ProjectRunFilter) ([]AgentRun, *time.Time, error) {
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	g := agentRuns(ctx, q).Where("project_id = ? AND user_id = ? AND thread_id IS NOT NULL", projectID, userID)
	if f.DefName != "" {
		g = g.Where("def_name = ?", f.DefName)
	}
	if f.ThreadNo > 0 {
		g = g.Where("thread_id IN (?)", threads(ctx, q).Select("id").Where("project_id = ? AND no = ?", projectID, f.ThreadNo))
	}
	if len(f.Status) > 0 {
		g = g.Where("status IN ?", f.Status)
	}
	if !f.Before.IsZero() {
		g = g.Where("created_at < ?", f.Before)
	}
	rows, err := find[AgentRun](g.Order("created_at DESC, id DESC").Limit(limit + 1))
	if err != nil {
		return nil, nil, err
	}
	var next *time.Time
	if len(rows) > limit {
		rows = rows[:limit]
		ts := rows[limit-1].CreatedAt
		next = &ts
	}
	return rows, next, nil
}

// DefRunStats is per-definition aggregated run statistics.
type DefRunStats struct {
	DefKind      string
	DefName      string
	Total        int
	Completed    int
	Failed       int
	AvgDurationS float64
	CostUSD      float64
	InputTokens  int64
	OutputTokens int64
}

// ThreadRunStats is per-thread aggregated run statistics.
type ThreadRunStats struct {
	ThreadNo    int
	ThreadTitle string
	Total       int
	Active      int
	Completed   int
	Failed      int
}

// ProjectRunStats holds window statistics for a project's sub-agent runs.
type ProjectRunStats struct {
	From            time.Time
	To              time.Time
	Total           int
	ByStatus        map[string]int
	CompletionRate  float64
	PeakConcurrency int
	ByDef           []DefRunStats
	ByThread        []ThreadRunStats
}

const windowRunsCTE = `WITH win_runs AS (
	SELECT r.id, r.thread_id, r.def_kind, r.def_name, r.status, r.started_at, r.finished_at
	FROM at_agent_runs r
	WHERE r.user_id = $1 AND r.project_id = $2 AND r.thread_id IS NOT NULL AND r.created_at <= $4
		AND (r.created_at >= $3 OR r.finished_at >= $3 OR r.status IN `

// ProjectAgentRunStats computes status breakdown, completion rate, sweep-line peak concurrency,
// per-definition stats and per-thread stats in [from, to].
func ProjectAgentRunStats(ctx context.Context, q DB, userID, projectID string, from, to time.Time) (ProjectRunStats, error) {
	out := ProjectRunStats{
		From: from, To: to,
		ByStatus: map[string]int{}, ByDef: []DefRunStats{}, ByThread: []ThreadRunStats{},
	}
	cte := windowRunsCTE + runOpenSQL + `))`

	statusRows, err := store.Query(ctx, q, cte+` SELECT status, COUNT(*)::int FROM win_runs GROUP BY status`,
		userID, projectID, from, to)
	if err != nil {
		return out, err
	}
	defer statusRows.Close()
	finished := 0
	for statusRows.Next() {
		var st string
		var n int
		if err := statusRows.Scan(&st, &n); err != nil {
			return out, err
		}
		out.ByStatus[st] = n
		out.Total += n
		if RunFinal(st) {
			finished += n
		}
	}
	if err := statusRows.Err(); err != nil {
		return out, err
	}
	if finished > 0 {
		out.CompletionRate = float64(out.ByStatus[RunCompleted]) / float64(finished)
	}

	// Sweep-line peak concurrency over [started_at, COALESCE(finished_at, to)] clipped to [from, to].
	if err := store.QueryRow(ctx, q, `WITH spans AS (
		SELECT r.id,
			GREATEST(r.started_at, $3) AS s,
			GREATEST(LEAST(COALESCE(r.finished_at, $4), $4), GREATEST(r.started_at, $3) + interval '1 microsecond') AS e
		FROM at_agent_runs r
		WHERE r.user_id = $1 AND r.project_id = $2 AND r.thread_id IS NOT NULL
			AND r.started_at IS NOT NULL AND r.started_at <= $4
			AND COALESCE(r.finished_at, $4) >= $3
	), pts AS (
		SELECT s AS ts, 1 AS delta, id FROM spans
		UNION ALL
		SELECT e AS ts, -1 AS delta, id FROM spans
	), sweep AS (
		SELECT SUM(delta) OVER (ORDER BY ts, delta ASC, id ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW) AS cur
		FROM pts
	)
	SELECT COALESCE(MAX(cur), 0)::int FROM sweep`, userID, projectID, from, to).Scan(&out.PeakConcurrency); err != nil {
		return out, err
	}

	out.ByDef, err = rawAll[DefRunStats](ctx, q, cte+`, run_usage AS (
		SELECT s.run_id,
			SUM(COALESCE(u.cost_usd, 0))::float8 AS cost_usd,
			SUM(COALESCE(u.input_tokens, 0))::bigint AS input_tokens,
			SUM(COALESCE(u.output_tokens, 0))::bigint AS output_tokens
		FROM at_agent_sessions s
		JOIN at_usage u ON u.session_id = s.id
		WHERE s.run_id IN (SELECT id FROM win_runs)
		GROUP BY s.run_id
	)
	SELECT r.def_kind, r.def_name,
		COUNT(*)::int AS total,
		COUNT(*) FILTER (WHERE r.status = 'completed')::int AS completed,
		COUNT(*) FILTER (WHERE r.status = 'failed')::int AS failed,
		COALESCE(AVG(EXTRACT(EPOCH FROM (r.finished_at - r.started_at)))
			FILTER (WHERE r.started_at IS NOT NULL AND r.finished_at IS NOT NULL), 0)::float8 AS avg_duration_s,
		COALESCE(SUM(u.cost_usd), 0)::float8 AS cost_usd,
		COALESCE(SUM(u.input_tokens), 0)::bigint AS input_tokens,
		COALESCE(SUM(u.output_tokens), 0)::bigint AS output_tokens
	FROM win_runs r
	LEFT JOIN run_usage u ON u.run_id = r.id
	GROUP BY r.def_kind, r.def_name
	ORDER BY total DESC, r.def_name ASC`, userID, projectID, from, to)
	if err != nil {
		return out, err
	}
	if out.ByDef == nil {
		out.ByDef = []DefRunStats{}
	}

	out.ByThread, err = rawAll[ThreadRunStats](ctx, q, cte+`
	SELECT COALESCE(t.no, 0) AS thread_no, COALESCE(t.title, '') AS thread_title,
		COUNT(*)::int AS total,
		COUNT(*) FILTER (WHERE r.status IN `+runOpenSQL+`)::int AS active,
		COUNT(*) FILTER (WHERE r.status = 'completed')::int AS completed,
		COUNT(*) FILTER (WHERE r.status = 'failed')::int AS failed
	FROM win_runs r
	LEFT JOIN at_threads t ON t.id = r.thread_id
	GROUP BY t.no, t.title
	ORDER BY active DESC, total DESC, thread_no DESC`, userID, projectID, from, to)
	if out.ByThread == nil {
		out.ByThread = []ThreadRunStats{}
	}
	return out, err
}
