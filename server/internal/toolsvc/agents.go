package toolsvc

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/agentrun"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// Sub-agent tools (docs/v2/subagents.md §6): the lead spawns, reads, messages, cancels and waits
// for runs and merges their branches; a run hands in with report_result. The run lifecycle is
// agentrun's; these handlers only decode, resolve the thread and map its errors.

// Runs is the run engine as the tools need it (*agentrun.Engine; a fake in tests).
type Runs interface {
	Spawn(ctx context.Context, tx *core.Tx, t core.Thread, lead core.Employee, in protocol.SpawnAgentInput) (protocol.SpawnAgentResult, error)
	Get(ctx context.Context, q core.DB, t core.Thread, in protocol.GetAgentInput) (protocol.GetAgentResult, error)
	Message(ctx context.Context, tx *core.Tx, t core.Thread, handle string, by agentrun.Actor, text string, atts []core.AttachmentRef) (core.AgentRun, error)
	Cancel(ctx context.Context, tx *core.Tx, t core.Thread, handle string, by agentrun.Actor, reason string) (core.AgentRun, error)
	Wait(ctx context.Context, tx *core.Tx, t core.Thread, in protocol.WaitAgentsInput) (protocol.WaitAgentsResult, error)
	Report(ctx context.Context, tx *core.Tx, run core.AgentRun, in protocol.ReportResultInput) (protocol.ReportResultResult, error)
	Progress(ctx context.Context, tx *core.Tx, run core.AgentRun, text string) error
	Blocker(ctx context.Context, q core.DB, t core.Thread) (string, error)
}

// runsBlocker is why open runs (or a merge_branch in CI) keep the thread from ending; "" when none
// do or no run engine is wired.
func (s *Service) runsBlocker(ctx context.Context, tx *core.Tx, t core.Thread) (string, error) {
	if s.Runs == nil {
		return "", nil
	}
	return s.Runs.Blocker(ctx, tx, t)
}

// runErrors are agentrun's refusals: explanations for the model, not faults.
var runErrors = []error{agentrun.ErrUnknownAgent, agentrun.ErrNoAgent, agentrun.ErrFinal, agentrun.ErrNoHeadcount}

func (s *Service) agentTools() map[string]handler {
	return map[string]handler{
		protocol.ToolSpawnAgent: s.spawnAgent, protocol.ToolGetAgent: s.getAgent, protocol.ToolMessageAgent: s.messageAgent,
		protocol.ToolCancelAgent: s.cancelAgent, protocol.ToolWaitAgents: s.waitAgents, protocol.ToolMergeBranch: s.mergeBranch,
		protocol.ToolReportResult: s.reportResult, protocol.ToolReportProgress: s.progress,
	}
}

// leadCall is the decoded input of a lead's run tool in its thread.
func leadCall[T any](c *call) (core.Thread, T, error) {
	var in T
	t, err := requireThread(c)
	if err != nil {
		return t, in, err
	}
	return t, in, c.decode(&in)
}

func leadActor(c *call) agentrun.Actor { return agentrun.Actor{Kind: "lead", Name: c.emp().Name} }

func (s *Service) spawnAgent(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, in, err := leadCall[protocol.SpawnAgentInput](c)
	if err != nil {
		return Result{}, err
	}
	res, err := s.Runs.Spawn(ctx, tx, t, c.emp(), in)
	if err != nil {
		return Result{}, err
	}
	text := fmt.Sprintf("%s %s", res.Handle, res.Status)
	if res.QueueReason != nil {
		text += "（" + *res.QueueReason + "）"
	}
	return okJSON(text+"; its result arrives as a message [Agent "+string(res.Handle)+" · …], do not poll", res), nil
}

func (s *Service) getAgent(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, in, err := leadCall[protocol.GetAgentInput](c)
	if err != nil {
		return Result{}, err
	}
	res, err := s.Runs.Get(ctx, tx, t, in)
	if err != nil {
		return Result{}, err
	}
	return okJSON(agentsText(res), res), nil
}

// agentsText is get_agent's one-line text: one run's status, or the list's handles by status.
func agentsText(res protocol.GetAgentResult) string {
	if res.Agent != nil {
		return fmt.Sprintf("%s %s", res.Agent.Handle, res.Agent.Status)
	}
	items := make([]string, len(res.Agents))
	for i, a := range res.Agents {
		items[i] = fmt.Sprintf("%s %s", a.Handle, a.Status)
	}
	if len(items) == 0 {
		return "no sub-agents in this thread"
	}
	return strings.Join(items, ", ")
}

func (s *Service) messageAgent(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, in, err := leadCall[protocol.MessageAgentInput](c)
	if err != nil {
		return Result{}, err
	}
	files, err := s.useAttachments(ctx, tx, c, in.Attachments)
	if err != nil {
		return Result{}, err
	}
	run, err := s.Runs.Message(ctx, tx, t, string(in.Handle), leadActor(c), in.Text, files)
	if err != nil {
		return Result{}, err
	}
	return okText(fmt.Sprintf("delivered to %s (%s)", run.Handle, run.Status)), nil
}

func (s *Service) cancelAgent(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, in, err := leadCall[protocol.CancelAgentInput](c)
	if err != nil {
		return Result{}, err
	}
	run, err := s.Runs.Cancel(ctx, tx, t, string(in.Handle), leadActor(c), in.Reason)
	if err != nil {
		return Result{}, err
	}
	return okText(fmt.Sprintf("%s %s", run.Handle, run.Status)), nil
}

// waitAgents returns at once: the lead gets one message when all of them have a result.
func (s *Service) waitAgents(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, in, err := leadCall[protocol.WaitAgentsInput](c)
	if err != nil {
		return Result{}, err
	}
	res, err := s.Runs.Wait(ctx, tx, t, in)
	if err != nil {
		return Result{}, err
	}
	if len(res.Waiting) == 0 {
		return okJSON("all of them already have a result (get_agent)", res), nil
	}
	return okJSON(fmt.Sprintf("waiting for %d; one message arrives when all have a result — end your turn instead of polling",
		len(res.Waiting)), res), nil
}

// reportResult stores a run's result; the turn's end hands it in.
func (s *Service) reportResult(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.ReportResultInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	res, err := s.Runs.Report(ctx, tx, *c.emp().Run, in)
	if err != nil {
		return Result{}, err
	}
	if res.SchemaError != nil {
		return Result{OK: false, Text: "data does not match output_schema: " + *res.SchemaError, Structured: res}, nil
	}
	return okJSON("recorded; it is handed in when this turn ends — end your turn now", res), nil
}

// progress is report_progress: a run's goes on its card.
func (s *Service) progress(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	if !c.emp().IsRun() {
		return Result{}, refuse("only a sub-agent reports progress")
	}
	var in protocol.ReportProgressInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	return okText("ok"), s.Runs.Progress(ctx, tx, *c.emp().Run, in.Text)
}

// workBranch is the branch a writer pushes to: a run's one-off branch, else the member branch.
func workBranch(e core.Employee, t core.Thread) string {
	if e.IsRun() {
		return e.Run.Branch
	}
	return orchestrator.MemberBranch(t.No, e.Name)
}

var runHandle = regexp.MustCompile(`^a[0-9]+$`)

// mergeBranch resolves the source in the call's transaction and merges after it (GitHub calls).
func (s *Service) mergeBranch(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, in, err := leadCall[protocol.MergeBranchInput](c)
	if err != nil {
		return Result{}, err
	}
	src, err := s.mergeSource(ctx, tx, t, in)
	if err != nil {
		return Result{}, err
	}
	return Result{Later: func(ctx context.Context) Result {
		res, err := s.deliv.MergeBranch(ctx, t, src)
		if err != nil {
			return failText("merge_branch: %v", err)
		}
		return Result{OK: res.Status == protocol.MergeBranchResultStatusMerged || res.Status == protocol.MergeBranchResultStatusCiRunning,
			Text: mergeText(res), Structured: res}
	}}, nil
}

// mergeSource: a run handle merges the run's branch in its repositories, anything else is a
// branch of the project's repositories; the target is the thread branch or a collecting
// panel/<no>/… branch.
func (s *Service) mergeSource(ctx context.Context, tx *core.Tx, t core.Thread, in protocol.MergeBranchInput) (delivery.MergeSource, error) {
	src := delivery.MergeSource{Branch: in.Source, Label: in.Source}
	if in.Into != nil && *in.Into != t.Branch {
		if !strings.HasPrefix(*in.Into, fmt.Sprintf("panel/%d/", t.No)) {
			return src, refuse("into must be the thread branch %s or a collecting branch panel/%d/<name>", t.Branch, t.No)
		}
		src.Into = *in.Into
	}
	repos, err := s.sourceRepos(ctx, tx, t, &src)
	if err != nil {
		return src, err
	}
	if in.Repo != nil {
		slug, err := s.orch.ProjectRepo(ctx, t.ProjectID, *in.Repo)
		if err != nil {
			return src, err
		}
		if !slices.Contains(repos, slug) {
			return src, refuse("%s is not a repository of %s", slug, in.Source)
		}
		repos = []string{slug}
	}
	if len(repos) == 0 {
		return src, refuse("the project has no repository; nothing to merge")
	}
	src.Repos = repos
	return src, nil
}

func (s *Service) sourceRepos(ctx context.Context, tx *core.Tx, t core.Thread, src *delivery.MergeSource) ([]string, error) {
	if !runHandle.MatchString(src.Branch) {
		p, err := s.orch.Project(ctx, t.ProjectID)
		if err != nil {
			return nil, err
		}
		repos := make([]string, len(p.Repos))
		for i, r := range p.Repos {
			repos[i] = r.Repo
		}
		return repos, nil
	}
	run, err := core.AgentRunByHandle(ctx, tx, t.UserID, t.ID, src.Branch)
	if errors.Is(err, core.ErrNotFound) {
		return nil, refuse("no sub-agent %s in this thread", src.Branch)
	}
	if err != nil {
		return nil, err
	}
	if run.Branch == "" {
		return nil, refuse("%s is read-only: it has no branch to merge", run.Handle)
	}
	src.Branch = run.Branch
	repos := make([]string, len(run.Repos))
	for i, r := range run.Repos {
		repos[i] = r.Repo
	}
	return repos, nil
}

// mergeText is merge_branch's answer for the model.
func mergeText(res protocol.MergeBranchResult) string {
	switch res.Status {
	case protocol.MergeBranchResultStatusMerged:
		return "merged"
	case protocol.MergeBranchResultStatusCiRunning:
		return fmt.Sprintf("trial merge is waiting for CI; the outcome arrives as [Merge %s · merged|ci_failed]", deref(res.MergeID))
	}
	text := fmt.Sprintf("%s: %s", res.Status, deref(res.Error))
	if len(res.Files) > 0 {
		text += "\nfiles: " + strings.Join(res.Files, ", ")
	}
	if res.Hint != nil {
		text += "\n" + *res.Hint
	}
	return text
}
