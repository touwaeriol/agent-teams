package orchapi

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

type milestonesOutput struct{ Body core.MilestoneList }

// MilestoneItem is one milestone of PUT /api/projects/{pid}/milestones.
type MilestoneItem struct {
	ID       string  `json:"id,omitempty" maxLength:"64" doc:"An existing milestone; omit for a new one"`
	Title    string  `json:"title" minLength:"1" maxLength:"200"`
	DoneWhen *string `json:"done_when,omitempty" maxLength:"1000" doc:"What makes it done; not given = unchanged"`
}

type putMilestonesInput struct {
	PID  string `path:"pid" maxLength:"64"`
	Body struct {
		Rev   string          `json:"rev" doc:"The rev of the list this was made from; 409 when it changed meanwhile"`
		Items []MilestoneItem `json:"items" maxItems:"30" doc:"The whole list in its new order: milestones left out are deleted, their threads belong to none"`
	}
}

type patchMilestoneInput struct {
	PID  string `path:"pid" maxLength:"64"`
	MID  string `path:"mid" maxLength:"64"`
	Body struct {
		Title    *string `json:"title,omitempty" minLength:"1" maxLength:"200"`
		DoneWhen *string `json:"done_when,omitempty" maxLength:"1000"`
		Status   *string `json:"status,omitempty" enum:"todo,doing,done"`
	}
}

func (a *API) registerMilestones(api huma.API) {
	t := "milestones"
	huma.Register(api, op("list-milestones", "GET", "/api/projects/{pid}/milestones", t), a.milestones)
	huma.Register(api, op("save-milestones", "PUT", "/api/projects/{pid}/milestones", t,
		summary("Save the whole list (add, rename, reorder, delete); saving confirms a draft")), a.putMilestones)
	huma.Register(api, op("update-milestone", "PATCH", "/api/projects/{pid}/milestones/{mid}", t,
		summary("Change one milestone, or mark it done")), a.patchMilestone)
}

func (a *API) milestones(ctx context.Context, in *pidInput) (*milestonesOutput, error) {
	_, p, err := a.project(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	l, err := core.ProjectMilestones(ctx, a.e.Core.Pool, p.ID)
	return &milestonesOutput{Body: l}, err
}

func (a *API) putMilestones(ctx context.Context, in *putMilestonesInput) (*milestonesOutput, error) {
	drafts := make([]core.MilestoneDraft, len(in.Body.Items))
	for i, m := range in.Body.Items {
		drafts[i] = core.MilestoneDraft{ID: m.ID, Title: m.Title, DoneWhen: m.DoneWhen}
	}
	return a.changeMilestones(ctx, in.PID, func(tx *core.Tx, cur core.MilestoneList, projectID string) (bool, error) {
		if cur.Rev != in.Body.Rev {
			return false, core.ErrMilestonesStale
		}
		if err := core.ReplaceMilestones(ctx, tx, projectID, drafts); err != nil {
			return false, err
		}
		confirmed, err := core.ConfirmMilestones(ctx, tx, projectID)
		return confirmed && cur.State == store.MilestonesDraft, err
	})
}

func (a *API) patchMilestone(ctx context.Context, in *patchMilestoneInput) (*milestonesOutput, error) {
	b := in.Body
	return a.changeMilestones(ctx, in.PID, func(tx *core.Tx, _ core.MilestoneList, projectID string) (bool, error) {
		return false, core.UpdateMilestone(ctx, tx, projectID, in.MID, core.MilestoneChange{Title: b.Title, DoneWhen: b.DoneWhen, Status: b.Status})
	})
}

// changeMilestones runs one change of the user's to the list under the project's lock, lets the
// coordinator know of it and returns the new list. change reports whether it confirmed a draft.
func (a *API) changeMilestones(ctx context.Context, pid string, change func(tx *core.Tx, cur core.MilestoneList, projectID string) (bool, error)) (*milestonesOutput, error) {
	_, p, err := a.project(ctx, pid)
	if err != nil {
		return nil, err
	}
	if !p.MilestonesConfirmed && p.MilestonesTotal > 0 {
		a.e.Orch.WarmProject(ctx, p.ID) // confirming may open the coordinator's session
	}
	var l core.MilestoneList
	err = a.e.Core.InTx(ctx, func(tx *core.Tx) error {
		if err := core.LockMilestones(ctx, tx, p.ID, nil); err != nil {
			return err
		}
		cur, err := core.ProjectMilestones(ctx, tx, p.ID)
		if err != nil {
			return err
		}
		confirmed, err := change(tx, cur, p.ID)
		if err != nil {
			return err
		}
		if l, err = core.ProjectMilestones(ctx, tx, p.ID); err != nil {
			return err
		}
		if l.Rev == cur.Rev && !confirmed {
			return nil // saved as it was
		}
		if err := a.e.Orch.UserChangedMilestones(ctx, tx, p, confirmed); err != nil {
			return err
		}
		return tx.EmitMilestones(ctx, p.ID)
	})
	if err != nil {
		return nil, fail(err, "没有这个里程碑")
	}
	return &milestonesOutput{Body: l}, nil
}
