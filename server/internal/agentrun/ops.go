package agentrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/santhosh-tekuri/jsonschema/v6"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// lockHandle locks a run of the thread by its handle.
func lockHandle(ctx context.Context, tx *core.Tx, t core.Thread, handle string) (core.AgentRun, error) {
	run, err := core.AgentRunByHandle(ctx, tx, t.UserID, t.ID, handle)
	if err != nil {
		return run, err
	}
	return core.LockAgentRun(ctx, tx, run.UserID, run.ID)
}

// Message delivers text to a run (orchestrator.DeliverToRun): rework of a completed run moves it
// back to running; a queued run gets it with its brief. A user's message is copied to the lead
// ("[用户 → aN] …").
func (e *Engine) Message(ctx context.Context, tx *core.Tx, t core.Thread, handle string, by Actor, text string, atts []core.AttachmentRef) (core.AgentRun, error) {
	run, err := lockHandle(ctx, tx, t, handle)
	if err != nil {
		return run, err
	}
	if run, err = e.message(ctx, tx, run, by, text, atts); err != nil {
		return run, err
	}
	if by.Kind != "user" {
		return run, nil
	}
	return run, e.notifyLead(ctx, tx, t, run.ID, &core.SystemEventRef{Agent: run.Handle}, fmt.Sprintf("[用户 → %s] %s", run.Handle, text))
}

func (e *Engine) message(ctx context.Context, tx *core.Tx, run core.AgentRun, by Actor, text string, atts []core.AttachmentRef) (core.AgentRun, error) {
	switch {
	case run.Status == core.RunQueued:
		return run, core.AppendRunInstruction(ctx, tx, run, beforeStart+text)
	case core.RunFinal(run.Status) && run.Status != core.RunCompleted:
		return run, ErrFinal
	}
	_, err := e.send(ctx, tx, run, orchestrator.Delivery{Text: text, Kind: messageKind(by), Priority: "next", Attachments: atts})
	// A message reopens the work like a new run: only a new report_result hands it in.
	rework := core.RunChange{}
	if reported(run) {
		rework.Result = json.RawMessage("null")
	}
	e.resetReminders(tx, run.ID)
	switch {
	case noNode(err):
		return e.requeue(ctx, tx, run, rework, beforeStart+text)
	case err != nil:
		return run, err
	case run.Status == core.RunCompleted:
		return e.restart(ctx, tx, run, core.RunRunning, rework)
	case rework.Result != nil:
		return e.set(ctx, tx, run, run.Status, rework)
	}
	return run, nil
}

// messageKind is the session.send kind of a message to a run: the run's conversation shows the
// user's own as theirs, anything else as the lead's.
func messageKind(by Actor) string {
	if by.Kind == "user" {
		return "user"
	}
	return "mail"
}

// Wake delivers a wake-up the run set for itself (timers, schedule_create): a working run takes it
// as its next turn (DeliverToRun reopens a lost session; with no node the run queues with it in its
// instruction), a queued run gets it with its brief. gone: the run has ended.
func (e *Engine) Wake(ctx context.Context, tx *core.Tx, projectID, runID string, d orchestrator.Delivery) (core.Message, bool, error) {
	userID, err := core.ProjectOwner(ctx, tx, projectID)
	if err != nil {
		return core.Message{}, false, err
	}
	run, err := core.LockAgentRun(ctx, tx, userID, runID)
	switch {
	case errors.Is(err, core.ErrNotFound) || (err == nil && core.RunFinal(run.Status)):
		return core.Message{}, true, nil
	case err != nil:
		return core.Message{}, false, err
	case run.Status == core.RunQueued:
		return core.Message{}, false, core.AppendRunInstruction(ctx, tx, run, beforeStart+d.Text)
	}
	m, err := e.send(ctx, tx, run, d)
	if noNode(err) {
		_, err = e.requeue(ctx, tx, run, core.RunChange{}, beforeStart+d.Text)
	}
	return m, false, err
}

// beforeStart heads a message a queued run gets with its brief.
const beforeStart = "\n\n（启动前的补充消息）"

// Cancel interrupts and closes the run's session and marks it cancelled (error_kind
// cancelled_by_lead / cancelled_by_user); the lead gets the result event like any other.
func (e *Engine) Cancel(ctx context.Context, tx *core.Tx, t core.Thread, handle string, by Actor, reason string) (core.AgentRun, error) {
	run, err := lockHandle(ctx, tx, t, handle)
	if err != nil {
		return run, err
	}
	if core.RunFinal(run.Status) {
		return run, ErrFinal
	}
	kind, who := protocol.AgentErrorKindCancelledByLead, "组长取消"
	if by.Kind == "user" {
		kind, who = protocol.AgentErrorKindCancelledByUser, "用户取消"
	}
	if err := e.close(ctx, tx, run, string(kind)); err != nil {
		return run, err
	}
	res := pendingResult(run)
	res.ErrorKind, res.Branch, res.Summary = &kind, optional(run.Branch), optional(who+"："+reason)
	e.salvage(ctx, tx, run, &res)
	return e.finish(ctx, tx, run, core.RunCancelled, res)
}

// close closes the session of a run that has one (a queued run has none).
func (e *Engine) close(ctx context.Context, tx *core.Tx, run core.AgentRun, reason string) error {
	if run.Status == core.RunQueued {
		return nil
	}
	return e.sessions.CloseRunSession(ctx, tx, run, reason)
}

// ThreadEnded cancels the thread's open runs (error_kind thread_ended); their results are not
// delivered (the lead is gone with the thread).
func (e *Engine) ThreadEnded(ctx context.Context, tx *core.Tx, t core.Thread) error {
	runs, err := core.ListAgentRuns(ctx, tx, t.UserID, t.ID, core.RunFilter{Status: core.RunOpen})
	if err != nil {
		return err
	}
	kind := string(protocol.AgentErrorKindThreadEnded)
	for _, r := range runs {
		if r, err = core.LockAgentRun(ctx, tx, r.UserID, r.ID); err != nil {
			return err
		}
		if core.RunFinal(r.Status) { // ended between the list and the lock
			continue
		}
		if err := e.close(ctx, tx, r, kind); err != nil {
			return err
		}
		res := pendingResult(r)
		res.Status, res.ErrorKind = protocol.AgentFinalStatusCancelled, ptr(protocol.AgentErrorKindThreadEnded)
		if r, err = e.set(ctx, tx, r, core.RunCancelled, core.RunChange{Result: asJSON(res), ErrorKind: &kind}); err != nil {
			return err
		}
		if err := core.MarkAgentRunDelivered(ctx, tx, r); err != nil {
			return err
		}
	}
	if len(runs) > 0 {
		user := t.UserID
		tx.AfterCommit(func(ctx context.Context) { e.KickUser(ctx, user) })
	}
	return nil
}

// Wait records a wait set: the lead gets one combined message once all of them are final.
func (e *Engine) Wait(ctx context.Context, tx *core.Tx, t core.Thread, in protocol.WaitAgentsInput) (protocol.WaitAgentsResult, error) {
	f := core.RunFilter{}
	if in.Group != nil {
		f.Group = string(*in.Group)
	}
	runs, err := core.ListAgentRuns(ctx, tx, t.UserID, t.ID, f)
	if err != nil {
		return protocol.WaitAgentsResult{}, err
	}
	picked, err := pick(runs, in.Handles)
	if err != nil {
		return protocol.WaitAgentsResult{}, err
	}
	res := protocol.WaitAgentsResult{Done: []protocol.AgentHandle{}, Waiting: []protocol.AgentHandle{}}
	var names []string
	for _, r := range picked {
		names = append(names, r.Handle)
		if core.RunFinal(r.Status) {
			res.Done = append(res.Done, protocol.AgentHandle(r.Handle))
		} else {
			res.Waiting = append(res.Waiting, protocol.AgentHandle(r.Handle))
		}
	}
	if len(res.Waiting) == 0 {
		return res, nil
	}
	return res, core.SetRunWait(ctx, tx, t.UserID, t.ID, core.NewID("aw"), names)
}

// pick keeps the runs named by handles (all of them when none is named).
func pick(runs []core.AgentRun, handles []protocol.AgentHandle) ([]core.AgentRun, error) {
	if len(handles) == 0 {
		return runs, nil
	}
	byHandle := make(map[string]core.AgentRun, len(runs))
	for _, r := range runs {
		byHandle[r.Handle] = r
	}
	out := make([]core.AgentRun, 0, len(handles))
	for _, h := range handles {
		r, ok := byHandle[string(h)]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrUnknownAgent, h)
		}
		out = append(out, r)
	}
	return out, nil
}

// Report stores report_result as the run's pending result (validated against output_schema);
// the turn's end hands it in.
func (e *Engine) Report(ctx context.Context, tx *core.Tx, run core.AgentRun, in protocol.ReportResultInput) (protocol.ReportResultResult, error) {
	run, err := core.LockAgentRun(ctx, tx, run.UserID, run.ID)
	if err != nil {
		return protocol.ReportResultResult{}, err
	}
	if !working(run.Status) {
		return protocol.ReportResultResult{}, ErrFinal
	}
	res := protocol.AgentResult{Handle: protocol.AgentHandle(run.Handle), Status: protocol.AgentFinalStatusCompleted,
		Summary: optional(clip(in.Summary, summaryLimit)), Data: in.Data, Checks: in.Checks, Deliverables: in.Deliverables}
	if in.Status == protocol.ReportResultInputStatusFailed {
		res.Status = protocol.AgentFinalStatusFailed
	}
	out := protocol.ReportResultResult{Ok: true}
	if msg := schemaError(run.OutputSchema, in.Data); msg != "" {
		res.SchemaError, out.SchemaError = &msg, &msg
	}
	e.resetReminders(tx, run.ID)
	_, err = e.set(ctx, tx, run, run.Status, core.RunChange{Result: asJSON(res)})
	return out, err
}

// schemaError says why data does not match the spawn's output_schema ("" when it does or there is none).
func schemaError(schema json.RawMessage, data any) string {
	if len(schema) == 0 || string(schema) == "null" {
		return ""
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema))
	if err != nil {
		return "output_schema: " + err.Error()
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource("output_schema.json", doc); err != nil {
		return "output_schema: " + err.Error()
	}
	sch, err := c.Compile("output_schema.json")
	if err != nil {
		return "output_schema: " + err.Error()
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(asJSON(data)))
	if err != nil {
		return err.Error()
	}
	if err := sch.Validate(inst); err != nil {
		return err.Error()
	}
	return ""
}

// Progress stores a run's report_progress (shown on its card and in get_agent) and records an activity entry.
func (e *Engine) Progress(ctx context.Context, tx *core.Tx, run core.AgentRun, text string) error {
	run, err := core.LockAgentRun(ctx, tx, run.UserID, run.ID)
	if err != nil || core.RunFinal(run.Status) {
		return err
	}
	text = clip(text, 500)
	if _, err = e.set(ctx, tx, run, run.Status, core.RunChange{Progress: &text}); err != nil {
		return err
	}
	return tx.EmitRunProgress(ctx, run, text)
}

// outputTail is how much of a run's last reply get_agent shows.
const outputTail = 2000

// Get returns one run (handle set: its result, progress and output tail) or the thread's list.
func (e *Engine) Get(ctx context.Context, q core.DB, t core.Thread, in protocol.GetAgentInput) (protocol.GetAgentResult, error) {
	if in.Handle != nil {
		return e.getOne(ctx, q, t, string(*in.Handle))
	}
	f := core.RunFilter{}
	for _, s := range in.Status {
		f.Status = append(f.Status, string(s))
	}
	if in.Group != nil {
		f.Group = string(*in.Group)
	}
	runs, err := core.ListAgentRuns(ctx, q, t.UserID, t.ID, f)
	if err != nil {
		return protocol.GetAgentResult{}, err
	}
	items, err := listItems(ctx, q, runs)
	return protocol.GetAgentResult{Agents: items}, err
}

func (e *Engine) getOne(ctx context.Context, q core.DB, t core.Thread, handle string) (protocol.GetAgentResult, error) {
	run, err := core.AgentRunByHandle(ctx, q, t.UserID, t.ID, handle)
	if err != nil {
		return protocol.GetAgentResult{}, err
	}
	items, err := listItems(ctx, q, []core.AgentRun{run})
	if err != nil {
		return protocol.GetAgentResult{}, err
	}
	out := protocol.GetAgentResult{Agent: &items[0]}
	if reported(run) {
		res := pendingResult(run)
		out.Result = &res
	}
	if tail := tailOf(e.lastReply(ctx, run.ID), outputTail); tail != "" {
		out.OutputTail = &tail
	}
	return out, nil
}

// listItems maps runs to get_agent's list items (node names resolved).
func listItems(ctx context.Context, q core.DB, runs []core.AgentRun) ([]protocol.AgentListItem, error) {
	var ids []string
	for _, r := range runs {
		if r.NodeID != nil {
			ids = append(ids, *r.NodeID)
		}
	}
	names := map[string]string{}
	if len(ids) > 0 {
		var err error
		if names, err = nodeNames(ctx, q, ids); err != nil {
			return nil, err
		}
	}
	out := make([]protocol.AgentListItem, len(runs))
	for i, r := range runs {
		out[i] = protocol.AgentListItem{Handle: protocol.AgentHandle(r.Handle), DefKind: protocol.AgentListItemDefKind(r.DefKind),
			DefName: r.DefName, Status: protocol.AgentRunStatus(r.Status), Title: optional(r.Title), Branch: optional(r.Branch),
			Progress: optional(r.Progress), QueueReason: optional(r.QueueReason), Runtime: optional(r.Spec.Runtime),
			StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, ReadOnly: &r.ReadOnly}
		if r.GroupTag != "" {
			out[i].Group = &r.GroupTag
		}
		if r.NodeID != nil {
			out[i].Node = optional(names[*r.NodeID])
		}
	}
	return out, nil
}

func tailOf(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n:])
}
