package toolsvc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/workflows"
)

// updateMilestones replaces the project's milestones (coordinator).
func (s *Service) updateMilestones(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.UpdateMilestonesInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	pid := c.emp().ProjectID
	if err := core.LockProject(ctx, tx, pid); err != nil {
		return Result{}, err
	}
	drafts := make([]core.MilestoneDraft, len(in.Milestones))
	for i, m := range in.Milestones {
		drafts[i] = core.MilestoneDraft{ID: deref(m.ID), Title: m.Title, DoneWhen: m.DoneWhen}
		if m.Status != nil {
			drafts[i].Status = string(*m.Status)
		}
	}
	if err := core.ReplaceMilestones(ctx, tx, pid, drafts); err != nil {
		return Result{}, refuseMilestone(err)
	}
	list, err := core.ProjectMilestones(ctx, tx, pid)
	if err != nil {
		return Result{}, err
	}
	for i, m := range in.Milestones { // the list is in the order given
		if m.Threads == nil {
			continue
		}
		if err := s.assignThreads(ctx, tx, pid, list.Items[i].ID, m.Threads); err != nil {
			return Result{}, err
		}
	}
	return milestonesResult(list), tx.EmitMilestones(ctx, pid)
}

// assignThreads makes nos the milestone's threads and shows the ones that moved.
func (s *Service) assignThreads(ctx context.Context, tx *core.Tx, projectID, id string, nos []protocol.ThreadNo) error {
	list := make([]int, len(nos))
	for i, no := range nos {
		list[i] = int(no)
	}
	moved, err := core.SetMilestoneThreads(ctx, tx, projectID, id, list)
	if err != nil {
		return err
	}
	for _, t := range moved {
		if err := tx.EmitThread(ctx, t); err != nil {
			return err
		}
	}
	return nil
}

func milestonesResult(list core.MilestoneList) Result {
	out := protocol.UpdateMilestonesResult{Draft: list.State == store.MilestonesDraft, Milestones: []protocol.MilestoneState{}}
	lines := make([]string, len(list.Items))
	for i, m := range list.Items {
		out.Milestones = append(out.Milestones, protocol.MilestoneState{ID: m.ID, Title: m.Title, Status: protocol.PlanStepStatus(m.Status)})
		lines[i] = fmt.Sprintf("%d. %s [%s] %s", i+1, m.ID, m.Status, m.Title)
	}
	head := fmt.Sprintf("milestones updated (%d)", len(list.Items))
	if out.Draft {
		head += "; they are a draft until the user confirms them"
	}
	return okJSON(strings.Join(append([]string{head}, lines...), "\n"), out)
}

// refuseMilestone explains a refused milestone to the coordinator.
func refuseMilestone(err error) error {
	for known, text := range map[error]string{
		core.ErrMilestoneUnknown:  "no such milestone (update_milestones returns the ids and titles)",
		core.ErrMilestoneTitle:    "every milestone needs a title of its own",
		core.ErrMilestonesTooMany: fmt.Sprintf("too many milestones (at most %d)", core.MaxMilestones),
	} {
		if errors.Is(err, known) {
			return refuse("%s", text)
		}
	}
	return err
}

// milestoneFor is the milestone open_thread names (nil: none).
func milestoneFor(ctx context.Context, q core.DB, projectID string, ref *string) (*string, error) {
	if ref == nil {
		return nil, nil
	}
	m, err := core.MilestoneByRef(ctx, q, projectID, *ref)
	if err != nil {
		return nil, refuseMilestone(err)
	}
	return &m.ID, nil
}

// recordFlows stores the workflows update_plan names on the thread; they must be ones the
// project's leads follow.
func (s *Service) recordFlows(ctx context.Context, tx *core.Tx, t core.Thread, names []string) error {
	p, err := s.store.On(tx).ProjectOf(ctx, t.UserID, t.ProjectID)
	if err != nil {
		return err
	}
	followed, err := workflows.ForProject(ctx, tx, t.UserID, p.WorkflowsEnabled, p.WorkflowsDisabled)
	if err != nil {
		return err
	}
	flows := make([]core.ThreadFlow, 0, len(names))
	for _, name := range names {
		i := slices.IndexFunc(followed, func(w workflows.Flow) bool { return w.Name == strings.TrimSpace(name) })
		if i < 0 {
			return refuse("this project has no workflow %q", name)
		}
		flows = append(flows, core.ThreadFlow{ID: followed[i].ID, Name: followed[i].Name, Delivery: followed[i].Delivery})
	}
	return core.SetThreadFlows(ctx, tx, t.ID, flows)
}
