package agentrun

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/riverqueue/river"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// The lifeline (subagents.md §5): a final run's result is stored in at_agent_runs together with a
// River deliver job for its thread (same transaction), so neither can be lost. The job runs after
// the batch window and puts every undelivered result of the thread into one message to the lead
// (orch.Deliver: a new turn when idle, folded into a running turn or queued in it, kept in
// at_messages while the lead is away), stamping delivered_at in that transaction: each result
// reaches the lead once.

// leadEventPriority lets runtimes with mid-turn injection fold sub-agent events into the lead's running turn, while others queue them until turn end.
const leadEventPriority = "next"

// finish moves a run to a final status with its result, queues the result's delivery and, after
// the commit, starts queued runs on the slot it freed.
func (e *Engine) finish(ctx context.Context, tx *core.Tx, run core.AgentRun, status string, res protocol.AgentResult) (core.AgentRun, error) {
	res.Handle, res.Status = resultHandle(run), protocol.AgentFinalStatus(status)
	usage, err := runUsage(ctx, tx, run, e.Now())
	if err != nil {
		return run, err
	}
	res.Usage = usage
	ch := core.RunChange{Result: asJSON(res)}
	if res.ErrorKind != nil {
		kind := string(*res.ErrorKind)
		ch.ErrorKind = &kind
	}
	if run, err = e.set(ctx, tx, run, status, ch); err != nil {
		return run, err
	}
	if err := e.handOver(ctx, tx, run, res); err != nil {
		return run, err
	}
	if err := core.EndRunSchedules(ctx, tx, run.ID); err != nil {
		return run, err
	}
	user := run.UserID
	tx.AfterCommit(func(ctx context.Context) { e.KickUser(ctx, user) })
	return run, nil
}

// handOver passes a final run's result on: to the thread's lead by a deliver job, the observer's to
// its check at once.
func (e *Engine) handOver(ctx context.Context, tx *core.Tx, run core.AgentRun, res protocol.AgentResult) error {
	if !run.Observer() {
		return e.queueDelivery(ctx, tx, run)
	}
	if err := e.orch.EndObserver(ctx, tx, run); err != nil || e.Observed == nil {
		return err
	}
	return e.Observed(ctx, tx, run, res)
}

// runUsage adds up the usage of the run's sessions and its running time.
func runUsage(ctx context.Context, q core.DB, run core.AgentRun, now time.Time) (*protocol.AgentUsage, error) {
	var in, out int
	var cost float64
	err := store.QueryRow(ctx, q, `SELECT COALESCE(sum(u.input_tokens), 0), COALESCE(sum(u.output_tokens), 0), COALESCE(sum(u.cost_usd), 0)
		FROM at_usage u JOIN at_agent_sessions s ON s.id = u.session_id WHERE s.run_id = $1`, run.ID).Scan(&in, &out, &cost)
	if err != nil {
		return nil, err
	}
	u := &protocol.AgentUsage{InputTokens: &in, OutputTokens: &out, CostUSD: &cost}
	if run.StartedAt != nil {
		u.DurationS = ptr(int(now.Sub(*run.StartedAt).Seconds()))
	}
	return u, nil
}

// deliverArgs is an agent_run_deliver job: hand the thread's undelivered results to its lead.
// Slot is the batch window the job closes: results of one window share one job (unique by args).
type deliverArgs struct {
	UserID   string `json:"user_id"`
	ThreadID string `json:"thread_id"`
	Slot     int64  `json:"slot"`
}

// Kind implements river.JobArgs.
func (deliverArgs) Kind() string { return "agent_run_deliver" }

type deliverWorker struct {
	river.WorkerDefaults[deliverArgs]
	e *Engine
}

func (w *deliverWorker) Work(ctx context.Context, job *river.Job[deliverArgs]) error {
	return w.e.cs.InTx(ctx, func(tx *core.Tx) error { return w.e.deliver(ctx, tx, job.Args.UserID, job.Args.ThreadID) })
}

// queueDelivery inserts the deliver job of the batch window the run's result falls in.
func (e *Engine) queueDelivery(ctx context.Context, tx *core.Tx, run core.AgentRun) error {
	sqlTx, err := tx.SQLTx()
	if err != nil {
		return err
	}
	window := max(e.Batch, time.Millisecond)
	slot := e.Now().UnixNano()/int64(window) + 1
	at := time.Unix(0, slot*int64(window))
	return e.jobs.InsertTx(ctx, sqlTx, deliverArgs{UserID: run.UserID, ThreadID: run.ThreadID, Slot: slot},
		&river.InsertOpts{ScheduledAt: at, MaxAttempts: 10, UniqueOpts: river.UniqueOpts{ByArgs: true}})
}

// deliver sends the thread's undelivered results (those of an open wait_agents set stay back
// until the whole set is final) to the lead as one message. A thread that ended takes none.
func (e *Engine) deliver(ctx context.Context, tx *core.Tx, userID, threadID string) error {
	runs, err := core.UndeliveredRuns(ctx, tx, userID, threadID)
	if err != nil || len(runs) == 0 {
		return err
	}
	if runs, err = e.notHeld(ctx, tx, runs); err != nil || len(runs) == 0 {
		return err
	}
	t, err := core.ThreadByID(ctx, tx, threadID)
	if err != nil {
		return ignoreMissing(err)
	}
	if !core.ThreadEnded(t.Status) {
		if err := e.sendResults(ctx, tx, t, runs); err != nil {
			return err
		}
	}
	for _, r := range runs {
		if err := core.MarkAgentRunDelivered(ctx, tx, r); err != nil {
			return err
		}
	}
	return nil
}

// notHeld drops the runs whose wait_agents set still has an active run.
func (e *Engine) notHeld(ctx context.Context, q core.DB, runs []core.AgentRun) ([]core.AgentRun, error) {
	open := map[string]bool{}
	out := runs[:0:0]
	for _, r := range runs {
		if r.WaitID != "" {
			held, ok := open[r.WaitID]
			if !ok {
				var err error
				if held, err = core.WaitOpen(ctx, q, r.ThreadID, r.WaitID); err != nil {
					return nil, err
				}
				open[r.WaitID] = held
			}
			if held {
				continue
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// sendResults delivers one message with the results of runs to the thread's lead.
func (e *Engine) sendResults(ctx context.Context, tx *core.Tx, t core.Thread, runs []core.AgentRun) error {
	lead, err := core.Lead(ctx, tx, t.ID)
	if err != nil {
		return ignoreMissing(err)
	}
	texts, ids := make([]string, len(runs)), make([]string, len(runs))
	for i, r := range runs {
		texts[i], ids[i] = resultText(r), r.ID
	}
	text := strings.Join(texts, "\n\n")
	first := runs[0]
	ev := core.SystemEvent{Type: core.EventAgent, Title: headOf(first, pendingResult(first)), Status: first.Status,
		Ref: &core.SystemEventRef{Agent: first.Handle}}
	if len(runs) > 1 {
		ev.Title = fmt.Sprintf("[Agents %s] %d 个子代理有结果", handles(runs), len(runs))
	}
	meta := map[string]any{"run_id": first.ID, "run_ids": ids, "to": lead.Name}
	_, err = e.orch.Deliver(ctx, tx, lead, orchestrator.Delivery{Text: text, Kind: "system", Priority: leadEventPriority,
		Record: core.EventRecord(t.ID, text, ev, meta)})
	return err
}

// resultText is one run's part of a result message (§5): the head line with its summary, then
// branch, commits and checks.
func resultText(run core.AgentRun) string {
	res := pendingResult(run)
	head := headOf(run, res)
	if s := deref(res.Summary); s != "" && run.Status != core.RunTimedOut {
		head += " " + clip(s, summaryLimit)
	}
	var tail []string
	if run.Branch != "" {
		tail = append(tail, "分支 "+run.Branch)
	}
	repos := make([]string, 0, len(res.Commits))
	for repo := range res.Commits {
		repos = append(repos, repo)
	}
	sort.Strings(repos)
	for _, repo := range repos {
		tail = append(tail, repo+" "+short(res.Commits[repo]))
	}
	if len(res.Checks) > 0 {
		ok := 0
		for _, c := range res.Checks {
			if c.Ok {
				ok++
			}
		}
		tail = append(tail, fmt.Sprintf("检查 %d/%d 通过", ok, len(res.Checks)))
	} else if run.Status == core.RunCompleted && !run.ReadOnly {
		tail = append(tail, "没有报告检查")
	}
	tail = append(tail, fmt.Sprintf("用 get_agent(%q) 看详情", run.Handle))
	return head + "\n" + strings.Join(tail, " · ")
}

// headOf is "[Agent a17 · status]" plus why for the failures.
func headOf(run core.AgentRun, res protocol.AgentResult) string {
	head := fmt.Sprintf("[Agent %s · %s]", run.Handle, run.Status)
	switch run.Status {
	case core.RunTimedOut:
		return head + fmt.Sprintf(" 运行超过 %d 分钟，已取消", run.TimeoutMin+run.TimeoutMin/4)
	case core.RunFailed:
		if res.ErrorKind != nil {
			return head + " " + string(*res.ErrorKind) + "："
		}
	}
	return head
}

func handles(runs []core.AgentRun) string {
	out := make([]string, len(runs))
	for i, r := range runs {
		out[i] = r.Handle
	}
	return strings.Join(slices.Compact(out), ", ")
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
