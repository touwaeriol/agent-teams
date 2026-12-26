package observer

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Statuses of a goal item without work under way.
const (
	itemTodo    = "todo"
	itemMissing = "missing"
)

// result is report_result's data (resultSchema).
type result struct {
	Items      []core.GoalItem `json:"items"`
	Issues     []issue         `json:"issues"`
	Conclusion string          `json:"conclusion"`
}

// issue is a way the project is off its goal.
type issue struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Thread   *int   `json:"thread"`
	Item     string `json:"item"`
	SameAs   string `json:"same_as"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
}

// key names the problem whatever its words: its kind with the thread it is about, else the point of
// the goal, else (neither given) the title.
func (i issue) key(threads map[int]thread) string {
	about := "text:" + plain(i.Title)
	switch {
	case i.Thread != nil && threads[*i.Thread].ID != "":
		about = "thread:" + threads[*i.Thread].ID
	case plain(i.Item) != "":
		about = "item:" + plain(i.Item)
	}
	return "goal:" + i.Kind + ":" + about
}

// plain is s without what changes between two ways of writing the same title.
func plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// failures say why a check did not finish.
var failures = map[protocol.AgentErrorKind]string{
	protocol.AgentErrorKindTimeout:         "检查超时",
	protocol.AgentErrorKindQuota:           "额度用完，稍后再试",
	protocol.AgentErrorKindNodeLost:        "节点断开，没有检查完",
	protocol.AgentErrorKindCancelledByUser: "检查已停止",
}

// observed ends the run's check with its result (agentrun.Engine.Observed), in the transaction that
// ends the run. What the model got wrong fails the check, never the transaction: it runs on a
// node's message.
func (e *Engine) observed(ctx context.Context, tx *core.Tx, run core.AgentRun, res protocol.AgentResult) error {
	check, err := core.LockCheck(ctx, tx, run.ParentID)
	if err != nil || check.Status != core.CheckRunning {
		if err == core.ErrNotFound {
			return nil
		}
		return err
	}
	now := e.Now()
	check.FinishedAt = &now
	r, why := resultOf(run, res)
	if why != "" {
		check.Status, check.Error = core.CheckFailed, why
		return core.SaveCheck(ctx, tx, &check)
	}
	threads, err := threadsOf(ctx, tx, run.ProjectID)
	if err != nil {
		return err
	}
	for i := range r.Items {
		settleItem(&r.Items[i], threads)
	}
	check.Status, check.Error, check.Items, check.Summary = core.CheckCompleted, "", r.Items, r.Conclusion
	if err := core.SaveCheck(ctx, tx, &check); err != nil {
		return err
	}
	return e.raiseIssues(ctx, tx, run, r.Issues, threads)
}

// settleItem leaves an item the threads that exist. One with threads is not missing, whatever the model
// says (it calls one missing whose thread fell short): it is as far as they are.
func settleItem(it *core.GoalItem, threads map[int]thread) {
	it.Threads = slices.DeleteFunc(it.Threads, func(no int) bool { return threads[no].ID == "" })
	if it.Threads == nil {
		it.Threads = []int{}
	}
	if it.Status != itemMissing || len(it.Threads) == 0 {
		return
	}
	it.Status = itemTodo
	for _, s := range []struct{ thread, item string }{{"running", "active"}, {"review", "review"}, {"waiting", "waiting"}, {"paused", "waiting"}} {
		if slices.ContainsFunc(it.Threads, func(no int) bool { return threads[no].Status == s.thread }) {
			it.Status = s.item
			return
		}
	}
}

// resultOf reads a run's result, or says why there is none.
func resultOf(run core.AgentRun, res protocol.AgentResult) (result, string) {
	var r result
	if run.Status != core.RunCompleted {
		if res.ErrorKind != nil && failures[*res.ErrorKind] != "" {
			return r, failures[*res.ErrorKind]
		}
		return r, "检查没有完成"
	}
	raw, err := json.Marshal(res.Data)
	if err != nil || res.SchemaError != nil || json.Unmarshal(raw, &r) != nil || r.Conclusion == "" {
		return r, "检查结果的格式不对"
	}
	return r, ""
}

func (e *Engine) raiseIssues(ctx context.Context, tx *core.Tx, run core.AgentRun, issues []issue, threads map[int]thread) error {
	before, err := goalFindings(ctx, tx, run.ProjectID)
	if err != nil {
		return err
	}
	var still []string
	for _, is := range issues {
		key := is.key(threads)
		if i := slices.IndexFunc(before, func(f core.Finding) bool { return f.ID == is.SameAs }); i >= 0 {
			key = before[i].DedupeKey
		}
		still = append(still, key)
		n := core.NewFinding{ProjectID: run.ProjectID, Source: core.FindingFromGoal, Severity: is.Severity, DedupeKey: key, Title: is.Title, Detail: is.Detail}
		if is.Thread != nil && threads[*is.Thread].ID != "" {
			id := threads[*is.Thread].ID
			n.ThreadID = &id
		}
		if _, err := e.raise(ctx, tx, run.UserID, n); err != nil {
			return err
		}
	}
	_, err = core.ResolveFindings(ctx, tx, run.ProjectID, core.FindingFromGoal, still)
	return err
}

// thread is a task of the project as a check's result needs it.
type thread struct {
	No         int
	ID, Status string
}

// threadsOf maps the project's thread numbers to its threads.
func threadsOf(ctx context.Context, q core.DB, projectID string) (map[int]thread, error) {
	var rows []thread
	err := store.Raw(ctx, q, `SELECT no, id, status FROM at_threads WHERE project_id = $1`, projectID).Scan(&rows).Error
	out := make(map[int]thread, len(rows))
	for _, r := range rows {
		out[r.No] = r
	}
	return out, err
}
