package toolsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// openThread opens a thread for the brief (coordinator).
func (s *Service) openThread(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.OpenThreadInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if m := deref(in.LeadModel); m != "" && !composer.ValidModel(m) {
		return Result{}, refuse("lead_model %q is not a model id", m)
	}
	if c.ahead.err != nil {
		return Result{}, c.ahead.err
	}
	owner := c.sc.OwnerID
	source, err := s.sourceMessage(ctx, tx, c, in.MessageID)
	if err != nil {
		return Result{}, err
	}
	milestone, err := milestoneFor(ctx, tx, c.emp().ProjectID, in.Milestone)
	if err != nil {
		return Result{}, err
	}
	t, err := s.orch.OpenThreadTx(ctx, tx, orchestrator.ThreadRequest{UserID: owner, ProjectID: c.emp().ProjectID,
		Title: strings.TrimSpace(in.Title), Brief: in.Brief, OnlyRoles: in.Roles, Repos: focusOf(in.Repos), OpenedBy: "coordinator",
		SourceMessageID: source, Goal: strings.TrimSpace(deref(in.Goal)), MilestoneID: milestone, Lead: orchestrator.AgentChoice{Agent: deref(in.LeadAgent), Model: deref(in.LeadModel)}})
	if errors.Is(err, orchestrator.ErrUnknownRepo) || errors.Is(err, orchestrator.ErrAgentNotInRole) || errors.Is(err, orchestrator.ErrModelRuntime) {
		return Result{}, refuse("%s", err.Error())
	}
	if err != nil {
		return Result{}, err
	}
	if err := s.noteOpened(ctx, tx, c, t); err != nil {
		return Result{}, err
	}
	tx.AfterCommit(func(ctx context.Context) { go s.orch.StartQueued(context.WithoutCancel(ctx), owner) })
	out := protocol.OpenThreadResult{No: protocol.ThreadNo(t.No), ThreadID: t.ID, Branch: t.Branch}
	return okJSON(fmt.Sprintf("opened thread #%d (%s), branch %s", t.No, t.Title, t.Branch), out), nil
}

// sourceMessage is the user's project-chat message open_thread is for: the one named by
// message_id (it must be the user's own, in this conversation), else the user's newest message
// delivered after the coordinator's previous reply (nil when there is none).
func (s *Service) sourceMessage(ctx context.Context, tx *core.Tx, c *call, id *int) (*int64, error) {
	conv, err := s.orch.ConversationOf(ctx, tx, c.emp())
	if err != nil {
		return nil, err
	}
	if id == nil {
		return core.LatestUserMessageID(ctx, tx, conv)
	}
	m, err := core.UserWordByID(ctx, tx, conv, int64(*id))
	if errors.Is(err, core.ErrNotFound) {
		return nil, refuse("message_id %d is not a message the user wrote in the project chat (use the [message_id: N] at the end of a user message, or leave it out)", *id)
	}
	if err != nil {
		return nil, err
	}
	return &m.ID, nil
}

func focusOf(in []protocol.RepoFocus) []orchestrator.RepoFocus {
	out := make([]orchestrator.RepoFocus, len(in))
	for i, r := range in {
		out[i] = orchestrator.RepoFocus{Repo: r.Repo, Base: deref(r.Base)}
	}
	return out
}

// baseCheckTimeout bounds asking the upstreams for the branches a new thread names.
const baseCheckTimeout = 15 * time.Second

// checkBases refuses an open_thread / open_subthread whose explicit base does not exist upstream:
// the thread could never prepare its checkout. What it cannot look up is left to the call.
func (s *Service) checkBases(ctx context.Context, m *protocol.ToolCall) error {
	var in struct {
		Repos []protocol.RepoFocus `json:"repos"`
	}
	if json.Unmarshal(m.Args, &in) != nil || len(in.Repos) == 0 {
		return nil
	}
	sc, err := core.SessionContextOf(ctx, s.core.Pool, string(m.SessionID))
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, baseCheckTimeout)
	defer cancel()
	f, err := s.orch.CheckBases(ctx, sc.Employee.ProjectID, focusOf(in.Repos))
	switch {
	case errors.Is(err, ghops.ErrEmptyRepo):
		return refuse("repository %s is empty: it has no branch yet, so base %q does not exist. Push a first branch to it before opening a thread there", f.Repo, f.Base)
	case errors.Is(err, ghops.ErrNoBranch):
		return refuse("branch %q does not exist in repository %s: name a branch that exists, or leave base out to start from the project's starting branch", f.Base, f.Repo)
	}
	return nil
}

// noteOpened puts a clickable "opened #n" line in the coordinator conversation (meta.opens_thread).
func (s *Service) noteOpened(ctx context.Context, tx *core.Tx, c *call, t core.Thread) error {
	return s.noteInChat(ctx, tx, c, fmt.Sprintf("开了任务 #%d · %s", t.No, t.Title), map[string]any{"opens_thread": t.No})
}

// noteInChat records what the coordinator did as a line in its conversation.
func (s *Service) noteInChat(ctx context.Context, tx *core.Tx, c *call, text string, meta map[string]any) error {
	conv, err := s.orch.ConversationOf(ctx, tx, c.emp())
	if err != nil {
		return err
	}
	m, err := core.InsertMessage(ctx, tx, core.NewMessage{ConversationID: conv, Role: "system", Author: c.emp().Name, Kind: "note", Content: text, Meta: meta})
	if err != nil {
		return err
	}
	return tx.EmitMessage(ctx, c.emp().ProjectID, nil, m)
}

// listThreads summarises the project's threads.
func (s *Service) listThreads(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.ListThreadsInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	var statuses []string
	if in.Status != nil {
		statuses = []string{string(*in.Status)}
	}
	threads, err := core.Threads(ctx, tx, c.emp().ProjectID, statuses)
	if err != nil {
		return Result{}, err
	}
	badges, err := core.ThreadCountsByID(ctx, tx, threads)
	if err != nil {
		return Result{}, err
	}
	parentOf, err := core.ThreadNosOf(ctx, tx, threads, func(t core.Thread) *string { return t.ParentID })
	if err != nil {
		return Result{}, err
	}
	milestones, err := core.ProjectMilestones(ctx, tx, c.emp().ProjectID)
	if err != nil {
		return Result{}, err
	}
	titleOf := map[string]*string{}
	for i, m := range milestones.Items {
		titleOf[m.ID] = &milestones.Items[i].Title
	}
	out := protocol.ListThreadsResult{Threads: []protocol.ThreadSummary{}}
	var lines []string
	if len(milestones.Items) > 0 {
		lines = append(lines, milestonesText("milestones", milestones), "threads:")
	}
	for _, t := range threads {
		counts, parent := badges[t.ID], (*protocol.ThreadNo)(parentOf(t))
		out.Threads = append(out.Threads, protocol.ThreadSummary{No: protocol.ThreadNo(t.No), Title: t.Title,
			Status: protocol.ThreadStatus(t.Status), PlanDone: counts.MainDone, PlanTotal: counts.MainTotal, Waiting: counts.Waiting,
			ParentNo: parent, Milestone: titleOf[deref(t.MilestoneID)]})
		if t.Goal != "" {
			out.Threads[len(out.Threads)-1].Goal = &t.Goal
		}
		line := fmt.Sprintf("#%d %s [%s] plan %d/%d, waiting for you %d", t.No, t.Title, t.Status, counts.MainDone,
			counts.MainTotal, counts.Waiting)
		if m := titleOf[deref(t.MilestoneID)]; m != nil {
			line += ", milestone: " + *m
		}
		if parent != nil {
			line += fmt.Sprintf(" (subthread of #%d)", *parent)
		}
		if c.thread != nil && t.ID == c.thread.ID {
			line += " (your thread)"
		}
		lines = append(lines, line)
	}
	if len(threads) == 0 {
		lines = append(lines, "no threads yet")
	}
	return okJSON(strings.Join(lines, "\n"), out), nil
}

// threadStatus reports one thread: plan, recent activity, the lead's latest reply, PR.
func (s *Service) threadStatus(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.ThreadStatusInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	t, err := core.ThreadByNo(ctx, tx, c.emp().ProjectID, int(in.No))
	if err != nil {
		return Result{}, refuse("no thread #%d", in.No)
	}
	out, phase, err := s.statusOf(ctx, tx, t)
	if err != nil {
		return Result{}, err
	}
	return okJSON(statusText(out, phase, t.PRState), out), nil
}

// closeThread marks a thread of the project done for the coordinator (close_thread).
func (s *Service) closeThread(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.CloseThreadInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	t, err := core.ThreadByNo(ctx, tx, c.emp().ProjectID, int(in.No))
	if err != nil {
		return Result{}, refuse("no thread #%d", in.No)
	}
	if core.ThreadEnded(t.Status) {
		return okText(fmt.Sprintf("thread #%d has already ended (%s)", t.No, t.Status)), nil
	}
	if t, err = core.LockThread(ctx, tx, t.ID); err != nil {
		return Result{}, err
	}
	err = s.orch.CloseByCoordinator(ctx, tx, t, deref(in.Reason))
	switch {
	case errors.Is(err, orchestrator.ErrPRAwaiting):
		return Result{}, refuse("the PR of thread #%d is waiting for the user's review, so it cannot be closed: the user accepts or rejects it", t.No)
	case errors.Is(err, orchestrator.ErrMerging):
		return Result{}, refuse("thread #%d is merging and cannot be closed: wait for the merge to end", t.No)
	case err != nil:
		return Result{}, err
	}
	return okText(fmt.Sprintf("thread #%d closed (done)", t.No)), nil
}

// statusOf is the thread's status for the coordinator; the phase is the state as the page shows
// it (core.PhaseOf), told next to the raw status.
func (s *Service) statusOf(ctx context.Context, tx *core.Tx, t core.Thread) (protocol.ThreadStatusResult, core.ThreadPhase, error) {
	out := protocol.ThreadStatusResult{No: protocol.ThreadNo(t.No), Title: t.Title, Status: protocol.ThreadStatus(t.Status),
		Plan: []protocol.PlanStep{}, PRURL: t.PRURL, ParentNo: parentNo(ctx, tx, t)}
	subs, err := core.Subthreads(ctx, tx, t.ID, false)
	if err != nil {
		return out, core.ThreadPhase{}, err
	}
	for _, sub := range subs {
		out.Subthreads = append(out.Subthreads, protocol.ThreadSummary{No: protocol.ThreadNo(sub.No), Title: sub.Title,
			Status: protocol.ThreadStatus(sub.Status)})
	}
	plan, err := core.MainTasks(ctx, tx, t.ID)
	if err != nil {
		return out, core.ThreadPhase{}, err
	}
	for _, m := range plan {
		out.Plan = append(out.Plan, protocol.PlanStep{Title: m.Title, Status: protocol.PlanStepStatus(m.Status)})
	}
	v, err := s.core.ThreadViewOf(ctx, tx, t)
	if err != nil {
		return out, core.ThreadPhase{}, err
	}
	if v.LeadLast != nil {
		out.LeadLastReply = &v.LeadLast.Text
	}
	acts, err := core.ThreadActivity(ctx, tx, t.ID, 0, 10)
	if err != nil {
		return out, core.ThreadPhase{}, err
	}
	for _, a := range acts {
		out.Recent = append(out.Recent, a.Employee+": "+a.Text)
	}
	return out, core.PhaseOf(v), nil
}

func statusText(r protocol.ThreadStatusResult, phase core.ThreadPhase, prState string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "#%d %s [%s]\n", r.No, r.Title, r.Status)
	fmt.Fprintf(&b, "Status note (as on the page): %s\n", phase.Text())
	if r.ParentNo != nil {
		fmt.Fprintf(&b, "Parent thread: #%d\n", *r.ParentNo)
	}
	for _, sub := range r.Subthreads {
		fmt.Fprintf(&b, "Subthread #%d %s [%s]\n", sub.No, sub.Title, sub.Status)
	}
	for _, p := range r.Plan {
		fmt.Fprintf(&b, "- [%s] %s\n", p.Status, p.Title)
	}
	if r.LeadLastReply != nil {
		fmt.Fprintf(&b, "The lead last said: %s\n", *r.LeadLastReply)
	}
	if r.PRURL != nil {
		fmt.Fprintf(&b, "PR: %s [%s]\n", *r.PRURL, prState)
	}
	for _, line := range r.Recent {
		fmt.Fprintf(&b, "· %s\n", line)
	}
	return b.String()
}

// messageThread is the coordinator talking to a thread's lead.
func (s *Service) messageThread(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.MessageThreadInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if c.emp().Tier == "lead" {
		return s.leadMessageThread(ctx, tx, c, in)
	}
	t, err := core.ThreadByNo(ctx, tx, c.emp().ProjectID, int(in.No))
	if err != nil {
		return Result{}, refuse("no thread #%d", in.No)
	}
	reopened := ""
	switch t.Status {
	case "archived":
		return Result{}, refuse("thread #%d is archived and cannot be messaged: ask the user to unarchive it on its page first if needed", t.No)
	case "done", "failed":
		// As a user's message on the page does: the finished thread is reopened, then the lead gets it.
		if t, err = core.LockThread(ctx, tx, t.ID); err != nil {
			return Result{}, err
		}
		if err := s.orch.Reopen(ctx, tx, t, orchestrator.ReopenByCoordinator); err != nil {
			return Result{}, err
		}
		if t, err = core.ThreadByID(ctx, tx, t.ID); err != nil {
			return Result{}, err
		}
		reopened = fmt.Sprintf("thread #%d had ended and is reopened (now %s); ", t.No, t.Status)
	}
	lead, err := core.Lead(ctx, tx, t.ID)
	if err != nil {
		return Result{}, err
	}
	files, err := s.useAttachments(ctx, tx, c, in.Attachments)
	if err != nil {
		return Result{}, err
	}
	text, err := s.orch.DeliveryText(ctx, tx, t.ProjectID, "[Message from coordinator]\n"+in.Text, files)
	if err != nil {
		return Result{}, err
	}
	rec := &core.NewMessage{ConversationID: t.ID, Role: "system", Author: c.emp().Name, Kind: "relay", Content: in.Text,
		Meta: withFiles(relayMeta("in", "message", coordinatorPeer, nil), files)}
	if _, err := s.orch.Deliver(ctx, tx, lead, orchestrator.Delivery{Text: text, Kind: "mail", Priority: "next", Record: rec, Attachments: files}); err != nil {
		return Result{}, err
	}
	conv, err := s.orch.ConversationOf(ctx, tx, c.emp())
	if err != nil {
		return Result{}, err
	}
	if err := s.recordRelay(ctx, tx, t.ProjectID, conv, nil, c.emp().Name, in.Text,
		withFiles(relayMeta("out", "message", threadPeer(t), nil), files)); err != nil {
		return Result{}, err
	}
	return okText(fmt.Sprintf("%ssent to the lead of #%d%s", reopened, t.No, carried(files))), nil
}

// forwardToThread passes the user's own project-chat messages, word for word, to a thread's
// lead (or into a new thread) as the user's words (coordinator).
func (s *Service) forwardToThread(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.ForwardToThreadInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if (in.ThreadNo != nil) == (in.NewThread != nil) {
		return Result{}, refuse("give either thread_no or new_thread")
	}
	req := orchestrator.ForwardRequest{UserID: c.sc.OwnerID, ProjectID: c.emp().ProjectID, Note: deref(in.Note), By: "coordinator", Latest: 1}
	for _, id := range in.MessageIds {
		req.MessageIDs = append(req.MessageIDs, int64(id))
	}
	if in.Latest != nil {
		req.Latest = *in.Latest
	}
	if in.ThreadNo != nil {
		req.ThreadNo = int(*in.ThreadNo)
	} else {
		req.NewTitle = deref(in.NewThread.Title)
	}
	res, err := s.orch.Forward(ctx, tx, req)
	if err != nil {
		return Result{}, refuseForward(err, req.ThreadNo)
	}
	out := protocol.ForwardToThreadResult{No: protocol.ThreadNo(res.Thread.No), ThreadID: res.Thread.ID, Count: len(res.Sources), Created: res.Created}
	switch {
	case res.Duplicate:
		return okJSON(fmt.Sprintf("these messages were just forwarded to #%d; not sent again", res.Thread.No), out), nil
	case res.Created:
		return okJSON(fmt.Sprintf("opened thread #%d (%s); the user's %d messages went to its lead as the brief", res.Thread.No, res.Thread.Title, len(res.Sources)), out), nil
	}
	return okJSON(fmt.Sprintf("forwarded the user's %d messages unchanged to the lead of #%d", len(res.Sources), res.Thread.No), out), nil
}

// refuseForward explains a refused forward to the coordinator.
func refuseForward(err error, no int) error {
	switch {
	case errors.Is(err, orchestrator.ErrArchived):
		return refuse("thread #%d is archived and cannot be forwarded to: ask the user to unarchive it on its page first, or open a new thread with new_thread", no)
	case errors.Is(err, core.ErrNotFound):
		return refuse("no thread #%d", no)
	case errors.Is(err, orchestrator.ErrForwardEmpty), errors.Is(err, orchestrator.ErrForwardNotUser),
		errors.Is(err, orchestrator.ErrForwardTooMany), errors.Is(err, orchestrator.ErrForwardFiles):
		return refuse("%s (message_ids are the [message_id: N] at the end of user messages)", err.Error())
	}
	return err
}
