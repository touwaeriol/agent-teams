package core

import "context"

// AgentRunFacts is what a run's card shows besides its row: its node's name and whether
// merge_branch merged its branch into the thread branch.
type AgentRunFacts struct {
	ID       string
	NodeName string
	Merged   bool
}

// AgentRunFactsOf returns the facts of a thread's runs by run id.
func AgentRunFactsOf(ctx context.Context, q DB, threadID string) (map[string]AgentRunFacts, error) {
	rows, err := rawAll[AgentRunFacts](ctx, q, `SELECT r.id, COALESCE(n.name, '') AS node_name,
		r.branch <> '' AND EXISTS (SELECT 1 FROM at_merge_queue m WHERE m.thread_id = r.thread_id
			AND m.head_branch = r.branch AND m.status = 'merged') AS merged
		FROM at_agent_runs r LEFT JOIN at_nodes n ON n.id = r.node_id WHERE r.thread_id = $1`, threadID)
	out := make(map[string]AgentRunFacts, len(rows))
	for _, f := range rows {
		out[f.ID] = f
	}
	return out, err
}
