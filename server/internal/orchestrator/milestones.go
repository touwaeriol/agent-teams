package orchestrator

import (
	"context"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// milestoneNotes are the platform messages about the user's changes of the milestones, by whether
// they confirmed the draft.
var milestoneNotes = map[bool]struct{ title, text string }{
	true:  {"用户确认了里程碑", "（平台）用户在项目页确认了里程碑，可以按它们开任务了。"},
	false: {"用户改了里程碑", "（平台）用户改了里程碑。"},
}

// UserChangedMilestones tells the coordinator that the user changed the milestones, as a platform
// message in its chat. Confirming the draft starts the work, so it wakes the coordinator; any other
// change goes along with the next message it gets (withMilestones).
func (o *Orchestrator) UserChangedMilestones(ctx context.Context, tx *core.Tx, p store.Project, confirmed bool) error {
	e, conv, err := o.ensureCoordinatorTx(ctx, tx, p.UserID, p.ID)
	if err != nil {
		return err
	}
	note := milestoneNotes[confirmed]
	rec := core.EventRecord(conv, note.text, core.SystemEvent{Type: core.EventNotice, Title: note.title},
		map[string]any{"to": e.Name, core.MilestonesUnseenMeta: ""})
	if confirmed {
		_, err = o.Deliver(ctx, tx, e, Delivery{Text: note.text, Kind: "system", Priority: "later", Record: rec})
		return err
	}
	if waits, err := core.MilestonesNoteWaits(ctx, tx, conv); err != nil || waits {
		return err
	}
	_, err = o.insertEmit(ctx, tx, e, rec)
	return err
}

// withMilestones appends the current milestones to a delivery to the coordinator when the user
// changed them since it last saw them.
func (o *Orchestrator) withMilestones(ctx context.Context, tx *core.Tx, e core.Employee, conv, msgID, text string) (string, error) {
	if e.Tier != "coordinator" {
		return text, nil
	}
	if unseen, err := core.CarryMilestones(ctx, tx, conv, msgID); err != nil || !unseen {
		return text, err
	}
	list, err := core.ProjectMilestones(ctx, tx, e.ProjectID)
	if err != nil {
		return text, err
	}
	if len(list.Items) == 0 {
		return text + "\n\n（平台）用户清空了里程碑。", nil
	}
	return text + "\n\n（平台）用户改过后的里程碑：\n" + list.Lines(), nil
}

// goalSection is the coordinator's view of what the project is for and its milestones when the
// session opens ("" when there is neither).
func goalSection(goal string, list core.MilestoneList) string {
	var out string
	if goal != "" {
		out = "## Project goal (written by the user)\n" + goal
	}
	if len(list.Items) == 0 {
		return out
	}
	if out != "" {
		out += "\n\n"
	}
	return out + milestonesHead(list) + "\n" + list.Lines()
}

func milestonesHead(list core.MilestoneList) string {
	if list.State == store.MilestonesDraft {
		return "## Milestones (as of now; a draft the user has not confirmed)"
	}
	return "## Milestones (as of now)"
}
