package orchestrator

import (
	"context"
	"errors"
	"path"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// The observer's session (docs/v2/redesign.md §5): a run without a thread. It has no conversation,
// so nothing sent to it is recorded and nothing about it reaches the coordinator's chat; it only
// reads, so a session that was cut is not resumed but starts over with the run's instruction.

// ObserverSpec is what the observer's run is opened with: the coordinator's agents in the project
// (its coordinator_pick, else every enabled one), kept to platform tools, with instructions as the
// whole prompt.
func (o *Orchestrator) ObserverSpec(ctx context.Context, q core.DB, p store.Project, instructions string) (core.RunSpec, error) {
	coord, err := o.coordinatorRole(ctx, q, p.UserID)
	if err != nil {
		return core.RunSpec{}, err
	}
	agents, model := coord.EnabledAgents(), ""
	if a, ok := coord.AgentByRef(p.CoordinatorPick.Agent); ok && p.CoordinatorPick.Agent != "" {
		a.Enabled = true // a disabled one may be picked
		agents, model = []store.RoleAgent{a}, p.CoordinatorPick.Model
	}
	if len(agents) == 0 {
		return core.RunSpec{}, ErrNoNode
	}
	only, no := true, false
	role := store.Role{Tier: "member", Role: core.ObserverHandle, Title: "观察员", Agents: agents, Runtime: agents[0].Runtime,
		NodeIDs: []string{}, Effort: coord.Effort, PermissionMode: store.PermBypass, Instructions: instructions,
		PlatformOnly: &only, ReadOnly: &no}
	return core.RunSpec{Role: role, Runtime: agents[0].Runtime, Model: model}, nil
}

// systemPrompt is the prompt of env's session; the observer's is its instructions alone.
func (o *Orchestrator) systemPrompt(ctx context.Context, tx *core.Tx, env sessionEnv) (string, error) {
	if env.emp.Observer() {
		return env.emp.Spec.Instructions, nil
	}
	return o.systemAppend(ctx, tx, env.emp, env.thread, env.project)
}

// observerStart is the first message of every session of the observer's run.
func observerStart(run core.AgentRun) *protocol.FirstMessage {
	return firstMessage(core.NewID("m"), run.Instruction, Delivery{Kind: "task"})
}

// deliverObserver sends d (a reminder) to the observer's live session; one that was cut or is gone
// starts over instead.
func (o *Orchestrator) deliverObserver(ctx context.Context, tx *core.Tx, e core.Employee, d Delivery) error {
	sess, err := core.LiveSession(ctx, tx, e.ID)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return o.reopenRun(ctx, tx, e, nil)
	case err != nil:
		return err
	case e.Run.Status == core.RunInterrupted || sess.State == "crashed":
		return o.reopen(ctx, tx, e, sess, nil)
	}
	return o.sendTurn(ctx, tx, sess, e.ProjectID, core.NewID("m"), d)
}

// observerLost hands an observer's run whose session was cut (a daemon restart, a refused open) to
// the run engine, which starts it over a limited number of times (SessionLost).
func (o *Orchestrator) observerLost(ctx context.Context, tx *core.Tx, run core.AgentRun) error {
	if o.RunLost == nil {
		return nil
	}
	return o.RunLost(ctx, tx, run, RunLostNoNode)
}

// observerDir is the observer's working directory: the one of a thread 0, which no thread has,
// because daemons only purge a project's or a thread's directory (git.purge).
func observerDir(projectID string) string { return path.Join("projects", projectID, "threads", "0") }

// EndObserver closes the session of an observer's run that ended and removes its directory from
// every node it ran on: unlike a thread's run it is never sent more work.
func (o *Orchestrator) EndObserver(ctx context.Context, tx *core.Tx, run core.AgentRun) error {
	live, err := core.LiveSession(ctx, tx, run.ID)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return err
	}
	if err == nil {
		if err := o.closeSession(ctx, tx, live, "employee_removed"); err != nil {
			return err
		}
	}
	nodes, err := core.RunNodes(ctx, tx, run.ID)
	if err != nil {
		return err
	}
	for _, id := range nodes {
		body := protocol.GitPurge{JobID: protocol.JobID(core.NewID("g")), Path: observerDir(run.ProjectID)}
		if _, err := o.gw.Enqueue(ctx, tx, id, nodegw.Command{Type: protocol.TypeGitPurge, Body: body}); err != nil {
			return err
		}
	}
	return nil
}
