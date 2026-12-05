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

// OfficeRun is a run on the office's desks: which definition runs it, in which thread.
type OfficeRun struct {
	Handle   string `json:"handle"`
	DefKind  string `json:"def_kind" enum:"employee,role"`
	DefName  string `json:"def_name"`
	ThreadNo int    `json:"thread_no"`
	Status   string `json:"status"`
}

// OfficeRuns lists the project's runs not in a final state, oldest first.
func OfficeRuns(ctx context.Context, q DB, projectID string) ([]OfficeRun, error) {
	return find[OfficeRun](q.Gorm(ctx).Table("at_agent_runs r").Joins("JOIN at_threads t ON t.id = r.thread_id").
		Select("r.handle, r.def_kind, r.def_name, t.no AS thread_no, r.status").
		Where("r.project_id = ? AND r.status IN ?", projectID, RunOpen).Order("r.created_at, r.id"))
}
