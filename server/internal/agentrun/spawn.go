package agentrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// defaultPerThread is the per-thread cap when the project has none.
const defaultPerThread = 8

// Spawn validates the definition (a member role of the project owner allowed in the thread; a
// legacy employee name maps to its role), snapshots its spec, inserts the run (core.InsertAgentRun,
// branch RunBranch) and starts it when the thread has a free slot and a node fits, else leaves it
// queued with the reason. Runs inside the tool's transaction; node work goes through the outbox.
func (e *Engine) Spawn(ctx context.Context, tx *core.Tx, t core.Thread, lead core.Employee, in protocol.SpawnAgentInput) (protocol.SpawnAgentResult, error) {
	if _, err := core.LockThread(ctx, tx, t.ID); err != nil { // the thread does not end meanwhile (Blocker)
		return protocol.SpawnAgentResult{}, err
	}
	if err := core.LockProject(ctx, tx, t.ProjectID); err != nil { // slot counts stay true until commit
		return protocol.SpawnAgentResult{}, err
	}
	roleName, spec, err := e.definition(ctx, tx, t, in)
	if err != nil {
		return protocol.SpawnAgentResult{}, err
	}
	n, err := e.newRun(ctx, tx, t, lead, in)
	if err != nil {
		return protocol.SpawnAgentResult{}, err
	}
	n.DefKind, n.DefName, n.Spec = core.RunDefRole, roleName, spec
	run, err := core.InsertAgentRun(ctx, tx, n)
	if err != nil {
		return protocol.SpawnAgentResult{}, err
	}
	p, err := e.orch.Project(ctx, t.ProjectID)
	if err != nil {
		return protocol.SpawnAgentResult{}, err
	}
	if run, err = e.tryStart(ctx, tx, p, run); err != nil {
		return protocol.SpawnAgentResult{}, err
	}
	if err := tx.EmitThread(ctx, t.ID); err != nil { // counts.runs_open: one more
		return protocol.SpawnAgentResult{}, err
	}
	return e.spawnResult(ctx, tx, run)
}

// definition resolves spawn_agent's agent to a member role template of the project owner (within
// the thread's OnlyRoles) and snapshots its RunSpec; runtime_agent / model narrow the role's
// enabled agents.
func (e *Engine) definition(ctx context.Context, q core.DB, t core.Thread, in protocol.SpawnAgentInput) (string, core.RunSpec, error) {
	role, err := e.defRole(ctx, q, t, in.Agent)
	if err != nil {
		return "", core.RunSpec{}, err
	}
	model := deref(in.Model)
	agents := store.MatchAgents(role.EnabledAgents(), deref(in.RuntimeAgent), model)
	if len(agents) == 0 {
		return "", core.RunSpec{}, ErrNoAgent
	}
	spec := core.RunSpec{Role: role, Runtime: agents[0].Runtime, Model: model}
	if in.RuntimeAgent != nil {
		spec.AgentID = agents[0].ID // pinned; otherwise the node choice weighs every enabled agent
	}
	return role.Role, spec, nil
}

// defRole finds the member role template behind a definition name: the role itself, or the role of
// a legacy employee name (an existing member row, active or not, or <role>-<n>).
func (e *Engine) defRole(ctx context.Context, q core.DB, t core.Thread, name string) (store.Role, error) {
	roles, err := e.orch.MemberRoles(ctx, q, t)
	if err != nil {
		return store.Role{}, err
	}
	byRole := make(map[string]store.Role, len(roles))
	for _, r := range roles {
		byRole[r.Role] = r
	}
	if r, ok := byRole[name]; ok {
		return r, nil
	}
	emp, err := core.EmployeeByName(ctx, q, t.ProjectID, &t.ID, name)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return store.Role{}, err
	}
	if err == nil && emp.Tier == "member" {
		if r, ok := byRole[emp.Role]; ok {
			return r, nil
		}
	}
	prefix, _ := legacyRolePrefix(name)
	if r, ok := byRole[prefix]; ok {
		return r, nil
	}
	if err := e.orch.CheckRoleOn(ctx, q, t.ProjectID, name, emp.Role, prefix); err != nil {
		return store.Role{}, err
	}
	return store.Role{}, ErrUnknownAgent
}

// legacyRolePrefix splits a "<role>-<n>" employee name (n >= 1) into its role prefix.
func legacyRolePrefix(name string) (string, bool) {
	i := strings.LastIndexByte(name, '-')
	if i <= 0 || i+1 >= len(name) || name[i+1] == '0' {
		return "", false
	}
	n, err := strconv.Atoi(name[i+1:])
	return name[:i], err == nil && n > 0
}

// newRun builds the run row of a spawn (the definition is filled in by the caller).
func (e *Engine) newRun(ctx context.Context, tx *core.Tx, t core.Thread, lead core.Employee, in protocol.SpawnAgentInput) (core.NewAgentRun, error) {
	repos, err := e.runRepos(ctx, tx, t, in.Repos)
	if err != nil {
		return core.NewAgentRun{}, err
	}
	atts, err := e.attachments(ctx, tx, t.ProjectID, in.Attachments)
	if err != nil {
		return core.NewAgentRun{}, err
	}
	n := core.NewAgentRun{ThreadID: t.ID, ProjectID: t.ProjectID, UserID: t.UserID, ParentID: lead.ID, DefName: in.Agent,
		Title: deref(in.Title), Instruction: in.Instruction, Attachments: atts, Repos: repos, ReadOnly: in.ReadOnly,
		TimeoutMin: in.TimeoutMin, BranchPrefix: orchestrator.RunBranch(t.No, "")}
	if in.Group != nil {
		n.GroupTag = string(*in.Group)
	}
	if in.OutputSchema != nil {
		n.OutputSchema = *in.OutputSchema
	}
	if in.Inputs != nil {
		n.Inputs = core.RunInputs{Files: in.Inputs.Files, Deliverables: in.Inputs.Deliverables}
		for _, h := range in.Inputs.FromAgents {
			if _, err := core.AgentRunByHandle(ctx, tx, t.UserID, t.ID, string(h)); err != nil {
				return n, fmt.Errorf("%w: from_agents %s", ErrUnknownAgent, h)
			}
			n.Inputs.FromAgents = append(n.Inputs.FromAgents, string(h))
		}
	}
	return n, nil
}

// handleRe matches a run handle; shorter than an abbreviated sha (7 digits), which may look alike.
var handleRe = regexp.MustCompile(`^a[0-9]{1,5}$`)

// runRepos are the repositories a run checks out: the ones asked for (in the project's spelling;
// one the project does not bind is refused), else every repository of the project, based on the
// thread branch unless a base is given; a base naming a run (a17) becomes that run's branch.
func (e *Engine) runRepos(ctx context.Context, q core.DB, t core.Thread, asked []protocol.SpawnAgentInputReposElem) ([]core.RunRepo, error) {
	if len(asked) == 0 {
		p, err := e.orch.Project(ctx, t.ProjectID)
		if err != nil {
			return nil, err
		}
		for _, r := range p.Repos {
			asked = append(asked, protocol.SpawnAgentInputReposElem{Repo: r.Repo})
		}
	}
	out := make([]core.RunRepo, 0, len(asked))
	for _, r := range asked {
		slug, err := e.orch.ProjectRepo(ctx, t.ProjectID, r.Repo)
		if err != nil {
			return nil, err
		}
		base := deref(r.Base)
		switch {
		case base == "":
			base = t.Branch
		case handleRe.MatchString(base):
			src, err := core.AgentRunByHandle(ctx, q, t.UserID, t.ID, base)
			if err != nil {
				return nil, fmt.Errorf("%w: base %s", ErrUnknownAgent, base)
			}
			if src.Branch == "" {
				return nil, fmt.Errorf("base %s is a read-only run without a branch", base)
			}
			base = src.Branch
		}
		out = append(out, core.RunRepo{Repo: slug, Base: base})
	}
	return out, nil
}

func (e *Engine) attachments(ctx context.Context, q core.DB, projectID string, ids protocol.AttachmentIds) ([]core.AttachmentRef, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i] = string(id)
	}
	list, err := core.UseAttachments(ctx, q, projectID, names, e.cs.AttachmentTTL)
	if err != nil {
		return nil, err
	}
	out := make([]core.AttachmentRef, len(list))
	for i, a := range list {
		out[i] = a.Ref()
	}
	return out, nil
}

func (e *Engine) spawnResult(ctx context.Context, q core.DB, run core.AgentRun) (protocol.SpawnAgentResult, error) {
	res := protocol.SpawnAgentResult{Handle: protocol.AgentHandle(run.Handle), Status: protocol.SpawnAgentResultStatus(run.Status),
		Branch: optional(run.Branch), QueueReason: optional(run.QueueReason)}
	if run.NodeID != nil {
		names, err := nodeNames(ctx, q, []string{*run.NodeID})
		if err != nil {
			return res, err
		}
		res.Node = optional(names[*run.NodeID])
	}
	return res, nil
}

// slotReason says why a run of the thread cannot take a slot now ("" when it can): a thread's
// runs are capped at agent_runs_per_thread.
func (e *Engine) slotReason(ctx context.Context, q core.DB, p store.Project, threadID string) (string, error) {
	_, thread, err := core.ActiveRunCounts(ctx, q, p.UserID, p.ID, threadID)
	if err != nil {
		return "", err
	}
	perThread := p.AgentRunsPerThread
	if perThread <= 0 {
		perThread = defaultPerThread
	}
	if thread >= perThread {
		return fmt.Sprintf("本任务的子代理并发已满 %d/%d", thread, perThread), nil
	}
	return "", nil
}

// tryStart starts a queued run when a slot is free, else records why it waits.
func (e *Engine) tryStart(ctx context.Context, tx *core.Tx, p store.Project, run core.AgentRun) (core.AgentRun, error) {
	reason, err := e.slotReason(ctx, tx, p, run.ThreadID)
	if err != nil || reason != "" {
		if err == nil && reason != run.QueueReason {
			run, err = e.set(ctx, tx, run, core.RunQueued, core.RunChange{QueueReason: &reason})
		}
		return run, err
	}
	return e.start(ctx, tx, run, core.RunQueued)
}

// start opens the run's session with its brief; with no node for it the run goes (back) to the
// queue with the reason. from is the status a start leaves (queued, or interrupted for a reopen).
func (e *Engine) start(ctx context.Context, tx *core.Tx, run core.AgentRun, from string) (core.AgentRun, error) {
	none := ""
	run, err := e.restart(ctx, tx, run, core.RunStarting, core.RunChange{QueueReason: &none})
	if err != nil {
		return run, err
	}
	brief, err := e.brief(ctx, tx, run)
	if err != nil {
		return run, err
	}
	var sess core.AgentSession
	err = tx.Savepoint(ctx, func(sub *core.Tx) error {
		sess, err = e.sessions.OpenRunSession(ctx, sub, run, brief)
		return err
	})
	var noNode *orchestrator.NoNodeError
	if errors.As(err, &noNode) {
		return e.set(ctx, tx, run, core.RunQueued, core.RunChange{QueueReason: &noNode.Reason})
	}
	if err != nil {
		return run, err
	}
	return e.set(ctx, tx, run, core.RunStarting, core.RunChange{NodeID: sess.NodeID, SessionID: &sess.ID})
}

// Kick starts queued runs of the project while slots are free (after a commit: a run ended, a
// node came online, the limits changed, control-plane start).
func (e *Engine) Kick(ctx context.Context, projectID string) {
	ctx = context.WithoutCancel(ctx)
	err := e.cs.InTx(ctx, func(tx *core.Tx) error { return e.startQueued(ctx, tx, projectID) })
	if err != nil {
		e.log.Warn("start queued sub-agents", "project_id", projectID, "err", err)
	}
}

func (e *Engine) startQueued(ctx context.Context, tx *core.Tx, projectID string) error {
	if err := core.LockProject(ctx, tx, projectID); err != nil {
		return err
	}
	p, err := e.orch.Project(ctx, projectID)
	if err != nil {
		return ignoreMissing(err)
	}
	queued, err := core.QueuedRuns(ctx, tx, p.UserID, projectID)
	if err != nil {
		return err
	}
	for _, run := range queued {
		if err := e.startOne(ctx, tx, p, run); err != nil {
			return err
		}
	}
	return nil
}

// startOne tries one queued run in a savepoint: a run that can never start (its definition or an
// input is gone) fails (agent_failed, the lead gets why) instead of blocking the queue behind it;
// any other error leaves it queued for the next Kick.
func (e *Engine) startOne(ctx context.Context, tx *core.Tx, p store.Project, run core.AgentRun) error {
	err := tx.Savepoint(ctx, func(sub *core.Tx) error {
		_, err := e.tryStart(ctx, sub, p, run)
		return err
	})
	if err == nil {
		return nil
	}
	e.log.Warn("start queued sub-agent", "run_id", run.ID, "err", err)
	if !unstartable(err) {
		return nil
	}
	_, err = e.fail(ctx, tx, run, protocol.AgentErrorKindAgentFailed, "（平台）启动失败："+err.Error())
	return err
}

// unstartable: errors no retry fixes (a definition, input or record the run needs is gone).
func unstartable(err error) bool {
	return errors.Is(err, ErrUnknownAgent) || errors.Is(err, ErrNoAgent) || errors.Is(err, core.ErrNotFound)
}

// KickUser starts queued runs of the user's projects (a node of theirs came online).
func (e *Engine) KickUser(ctx context.Context, userID string) {
	ids, err := core.QueuedRunProjects(ctx, e.cs.Pool, userID)
	if err != nil {
		e.log.Warn("projects with queued sub-agents", "user_id", userID, "err", err)
	}
	for _, id := range ids {
		e.Kick(ctx, id)
	}
}

// Recover runs once at control-plane start: queued runs get their chance, merge_branch calls the
// restart cut off are failed (the lead is told) and results whose delivery job was lost go out.
func (e *Engine) Recover(ctx context.Context) {
	e.KickUser(ctx, "")
	var merges []core.BranchMerge
	err := e.cs.InTx(ctx, func(tx *core.Tx) (err error) {
		merges, err = e.failInterruptedMerges(ctx, tx)
		return err
	})
	if err != nil {
		e.log.Warn("fail interrupted merges", "err", err)
	} else if e.DropTrials != nil {
		for _, m := range merges {
			e.DropTrials(ctx, m)
		}
	}
	threads, err := core.UndeliveredRunThreads(ctx, e.cs.Pool)
	if err != nil {
		e.log.Warn("undelivered sub-agent results", "err", err)
		return
	}
	for _, t := range threads {
		if err := e.cs.InTx(ctx, func(tx *core.Tx) error { return e.deliver(ctx, tx, t.UserID, t.ThreadID) }); err != nil {
			e.log.Warn("deliver sub-agent results", "thread_id", t.ThreadID, "err", err)
		}
	}
}

const (
	cutMerge = "平台重启打断了这次合并：分支可能没合进去，多仓库时也可能只合了一部分。先看任务分支的现状，再按需重新 merge_branch。"
	noCIWait = "平台不再等 GitHub CI，这次合并还没有完成（多仓库时可能只合了一部分）。请重新调用 merge_branch，没有冲突就会立即合并。"
)

// failInterruptedMerges ends the merges cut off by the restart and tells their leads.
func (e *Engine) failInterruptedMerges(ctx context.Context, tx *core.Tx) ([]core.BranchMerge, error) {
	merges, err := core.FailInterruptedMerges(ctx, tx)
	if err != nil {
		return nil, err
	}
	for _, m := range merges {
		t, err := core.ThreadByID(ctx, tx, m.ThreadID)
		if err != nil || core.ThreadEnded(t.Status) {
			if err = ignoreMissing(err); err != nil {
				return nil, err
			}
			continue
		}
		why := cutMerge
		if m.WaitedForCI {
			why = noCIWait
		}
		if err := e.notifyLead(ctx, tx, t, "", nil, fmt.Sprintf("[Merge %s · failed] %s", m.Handle, why)); err != nil {
			return nil, err
		}
	}
	return merges, nil
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// nodeNames maps node ids to names.
func nodeNames(ctx context.Context, q core.DB, ids []string) (map[string]string, error) {
	var rows []struct{ ID, Name string }
	err := q.Gorm(ctx).Table("at_nodes").Select("id, name").Where("id IN ?", ids).Scan(&rows).Error
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.ID] = r.Name
	}
	return out, err
}

func asJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
