package toolsvc

import (
	"context"
	"fmt"
	"sort"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/scheduler"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// workable states a member may complete a task from.
var workable = map[string]bool{"claimed": true, "running": true, "blocked": true}

// pushBranch pushes the member's worktree HEAD to its member branch (a run: its run branch;
// never a read-only run's).
func (s *Service) pushBranch(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	if !s.orch.HasRepo(ctx, t.ProjectID) {
		return Result{}, refuse("the project has no GitHub repository; nothing to push")
	}
	if e := c.emp(); e.IsRun() && e.Run.ReadOnly {
		return Result{}, refuse("you are a read-only agent: your local branch is never pushed; report what you found with report_result")
	}
	meta := map[string]any{"then": "push_branch", "session_id": c.sc.Session.ID, "call_id": c.callID, "thread_id": t.ID}
	if _, err := s.deliv.Push(ctx, tx, c.emp(), t, meta); err != nil {
		return Result{}, err
	}
	return Result{Wait: true}, nil
}

// pushDone continues complete_task / push_branch once every repository's push job of the call
// reported back (jobs of one call share a push group; the tool call row serializes them).
func (s *Service) pushDone(ctx context.Context, tx *core.Tx, meta map[string]any, r *protocol.GitResult) error {
	sessionID, callID := str(meta["session_id"]), str(meta["call_id"])
	if sessionID == "" || callID == "" {
		return nil
	}
	waiting, err := s.lockWaitingCall(ctx, tx, sessionID, callID)
	if err != nil || !waiting {
		return err
	}
	outcomes, done, err := s.pushOutcomes(ctx, tx, meta, r)
	if err != nil || !done {
		return err
	}
	if f, ok := firstFailure(outcomes); ok {
		return s.Complete(ctx, tx, sessionID, callID, failText("%s", pushFailText(f, len(outcomes))))
	}
	if str(meta["then"]) == "complete" {
		return s.completeAfterPush(ctx, tx, meta, outcomes)
	}
	return s.pushBranchDone(ctx, tx, meta, outcomes)
}

// lockWaitingCall locks the tool call row and reports whether it is still waiting for its result.
func (s *Service) lockWaitingCall(ctx context.Context, tx *core.Tx, sessionID, callID string) (bool, error) {
	var rows []struct{ Status string }
	if err := toolCall(ctx, tx, sessionID, callID).Select("status").Clauses(core.ForUpdate).Find(&rows).Error; err != nil {
		return false, err
	}
	return len(rows) == 1 && (rows[0].Status == "running" || rows[0].Status == "waiting"), nil
}

// pushOutcomes returns the call's push results once all are in (done=false while some are missing).
func (s *Service) pushOutcomes(ctx context.Context, tx *core.Tx, meta map[string]any, r *protocol.GitResult) ([]delivery.PushOutcome, bool, error) {
	group := str(meta["push_group"])
	if group == "" { // a push queued before multi-repository support: one job, no repository name
		return []delivery.PushOutcome{single(r)}, true, nil
	}
	outcomes, err := delivery.PushGroup(ctx, tx, str(meta["node_id"]), group)
	if err != nil {
		return nil, false, err
	}
	for _, o := range outcomes {
		if !o.Done {
			return outcomes, false, nil
		}
	}
	return outcomes, true, nil
}

func single(r *protocol.GitResult) delivery.PushOutcome {
	o := delivery.PushOutcome{Done: true, OK: r.Ok, Result: *r}
	if r.HeadSHA != nil {
		o.SHA = *r.HeadSHA
	}
	return o
}

func firstFailure(outcomes []delivery.PushOutcome) (delivery.PushOutcome, bool) {
	for _, o := range outcomes {
		if !o.OK {
			return o, true
		}
	}
	return delivery.PushOutcome{}, false
}

func pushFailText(o delivery.PushOutcome, n int) string {
	text := delivery.PushError(&o.Result)
	if n > 1 && o.Repo != "" {
		text = "repository " + o.Repo + ": " + text
	}
	return text
}

// pushedRepos are the repositories that had commits to deliver (repo → sha) and the first sha.
// A legacy single push without a repository name gives a nil map.
func pushedRepos(outcomes []delivery.PushOutcome) (map[string]string, string) {
	first := ""
	var out map[string]string
	for _, o := range outcomes {
		if o.Unchanged || o.SHA == "" {
			continue
		}
		if first == "" {
			first = o.SHA
		}
		if o.Repo != "" {
			if out == nil {
				out = map[string]string{}
			}
			out[o.Repo] = o.SHA
		}
	}
	if out == nil && len(outcomes) > 0 && outcomes[0].Repo != "" {
		out = map[string]string{}
	}
	return out, first
}

func pushedList(pushed map[string]string) []protocol.PushedRepo {
	out := make([]protocol.PushedRepo, 0, len(pushed))
	for repo, sha := range pushed {
		out = append(out, protocol.PushedRepo{Repo: repo, HeadSHA: sha})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Repo < out[j].Repo })
	return out
}

func (s *Service) pushBranchDone(ctx context.Context, tx *core.Tx, meta map[string]any, outcomes []delivery.PushOutcome) error {
	sessionID, callID := str(meta["session_id"]), str(meta["call_id"])
	sc, err := core.SessionContextOf(ctx, tx, sessionID)
	if err != nil {
		return ignoreMissing(err)
	}
	t, err := core.ThreadByID(ctx, tx, str(meta["thread_id"]))
	if err != nil {
		return ignoreMissing(err)
	}
	branch := workBranch(sc.Employee, t)
	pushed, sha := pushedRepos(outcomes)
	res := protocol.PushBranchResult{Branch: branch, HeadSHA: sha, Pushed: pushedList(pushed)}
	if sha == "" {
		return s.Complete(ctx, tx, sessionID, callID, okJSON("no new commits to push", res))
	}
	return s.Complete(ctx, tx, sessionID, callID, okJSON("pushed to "+branch+pushedText(pushed), res))
}

func pushedText(pushed map[string]string) string {
	if len(pushed) == 0 {
		return ""
	}
	repos := make([]string, 0, len(pushed))
	for r := range pushed {
		repos = append(repos, r)
	}
	sort.Strings(repos)
	return " (" + strings.Join(repos, ", ") + ")"
}

// okOutcomes keeps the repositories whose push went through.
func okOutcomes(outcomes []delivery.PushOutcome) []delivery.PushOutcome {
	var out []delivery.PushOutcome
	for _, o := range outcomes {
		if o.OK {
			out = append(out, o)
		}
	}
	return out
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

// listTeam lists the thread's team (lead, project members it can work with) and their current task.
func (s *Service) listTeam(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	emps, err := core.ThreadTeam(ctx, tx, t)
	if err != nil {
		return Result{}, err
	}
	out := protocol.ListTeamResult{Members: []protocol.TeamMember{}}
	var lines []string
	for _, e := range emps {
		m := s.member(ctx, tx, t, e)
		out.Members = append(out.Members, m)
		lines = append(lines, fmt.Sprintf("%s (%s) %s%s", e.Name, deref(m.Title), deref(m.Status), memberCommands(ctx, tx, e)))
	}
	return okJSON(strings.Join(lines, "\n"), out), nil
}

// memberCommands names a member's custom commands for list_team: a send_message that starts
// with one is expanded for that member.
func memberCommands(ctx context.Context, tx *core.Tx, e core.Employee) string {
	if e.Tier != "member" {
		return ""
	}
	cmds, err := composer.EmployeeCommands(ctx, tx, e, composer.RoleOf(ctx, tx, e))
	if err != nil || len(cmds) == 0 {
		return ""
	}
	return "; commands (start a send_message with one): " + composer.Names(cmds)
}

func (s *Service) member(ctx context.Context, tx *core.Tx, t core.Thread, e core.Employee) protocol.TeamMember {
	title := e.Spec.Title
	typ := protocol.TeamMemberType(runtimes.Of(e.Runtime).TeamType)
	m := protocol.TeamMember{Name: e.Name, Role: e.Role, Title: &title, Type: &typ}
	if a, ok := e.Agent(); ok {
		m.Agent = &a.ID
	}
	if task, err := core.CurrentTaskOf(ctx, tx, e); err == nil && task.ConversationID != t.ID {
		busy := "busy in another thread"
		m.Status = &busy
	} else if err == nil {
		st := "working on " + task.ID
		m.TaskID, m.Status = &task.ID, &st
	} else {
		idle := "idle"
		m.Status = &idle
	}
	if e.NodeID != nil {
		var n store.Node
		if tx.Gorm(ctx).Select("name").Where("id = ?", *e.NodeID).Take(&n).Error == nil {
			m.Node = &n.Name
		}
	}
	return m
}
