package core

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// MaxMilestones caps a project's milestones.
const MaxMilestones = 30

// Milestone statuses, the same words as a plan step's.
const (
	MilestoneTodo  = "todo"
	MilestoneDoing = "doing"
	MilestoneDone  = "done"
)

// Errors of the milestone writes.
var (
	ErrMilestonesStale   = msg.Err("里程碑刚被改过，请刷新后再改")
	ErrMilestonesTooMany = msg.Err("里程碑太多了，合并几个再保存")
	ErrMilestoneTitle    = msg.Err("里程碑要有名称，而且不能重名")
	ErrMilestoneUnknown  = msg.Err("没有这个里程碑")
)

// Milestone is a row of at_milestones with the progress of its threads (archived ones left out).
type Milestone struct {
	ID         string     `json:"id"`
	ProjectID  string     `json:"-"`
	Pos        int        `json:"pos"`
	Title      string     `json:"title"`
	DoneWhen   string     `json:"done_when" doc:"What makes it done, in a sentence"`
	Status     string     `json:"status" enum:"todo,doing,done" doc:"Set by the coordinator or the user; never by itself when its threads end"`
	DoneAt     *time.Time `json:"done_at"`
	TasksTotal int        `json:"tasks_total" gorm:"->" doc:"Threads in it, archived ones left out"`
	TasksDone  int        `json:"tasks_done" gorm:"->"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

// TableName maps Milestone to at_milestones.
func (Milestone) TableName() string { return "at_milestones" }

// MilestoneList is a project's milestones in order.
type MilestoneList struct {
	State string      `json:"state" enum:"none,draft,ready" doc:"none = no milestones; draft = the coordinator's first split waits for the user's confirmation; ready = confirmed"`
	Rev   string      `json:"rev" doc:"Names this state of the list: PUT with an older one is refused (409)"`
	Items []Milestone `json:"items"`
}

// ProjectMilestones loads a project's milestones with their progress.
func ProjectMilestones(ctx context.Context, q DB, projectID string) (MilestoneList, error) {
	l := MilestoneList{State: store.MilestonesNone}
	var err error
	l.Items, err = find[Milestone](q.Gorm(ctx).Table("at_milestones m").Select(`m.*,
		(SELECT count(*) FROM at_threads t WHERE t.milestone_id = m.id AND t.status <> 'archived') AS tasks_total,
		(SELECT count(*) FROM at_threads t WHERE t.milestone_id = m.id AND t.status = 'done') AS tasks_done`).
		Where("m.project_id = ?", projectID).Order("m.pos, m.id"))
	if err != nil {
		return l, err
	}
	var confirmed bool
	if err := store.QueryRow(ctx, q, `SELECT milestones_confirmed_at IS NOT NULL FROM at_projects WHERE id = $1`, projectID).Scan(&confirmed); err != nil {
		return l, MapErr(err)
	}
	l.State, l.Rev = store.MilestonesState(len(l.Items), confirmed), milestonesRev(l.Items)
	return l, nil
}

// milestonesRev changes with every insert, update and delete (at least one of count and latest does).
func milestonesRev(items []Milestone) string {
	var last int64
	for _, m := range items {
		last = max(last, m.UpdatedAt.UnixMicro())
	}
	return fmt.Sprintf("%d-%d", len(items), last)
}

// MilestoneDraft is one milestone of ReplaceMilestones: matched by ID, else by title (its row keeps
// its threads). DoneWhen nil and Status "" keep the row's (none and todo for a new one).
type MilestoneDraft struct {
	ID, Title, Status string
	DoneWhen          *string
}

// ReplaceMilestones stores the whole list in this order; milestones left out are deleted and their
// threads belong to none. The caller holds the project's row (LockProject).
func ReplaceMilestones(ctx context.Context, tx *Tx, projectID string, drafts []MilestoneDraft) error {
	if len(drafts) > MaxMilestones {
		return ErrMilestonesTooMany
	}
	cur, err := find[Milestone](tx.Gorm(ctx).Model(&Milestone{}).Select("*").Where("project_id = ?", projectID))
	if err != nil {
		return err
	}
	keep, titles := []string{}, map[string]bool{}
	named := make([]string, 0, len(drafts)) // rows a draft names by id are not matched by another's title
	for _, d := range drafts {
		named = append(named, d.ID)
	}
	for i, d := range drafts {
		d.Title = strings.TrimSpace(d.Title)
		if d.Title == "" || titles[d.Title] {
			return ErrMilestoneTitle
		}
		titles[d.Title] = true
		id, err := putMilestone(ctx, tx, projectID, i, d, cur, slices.Concat(keep, named))
		if err != nil {
			return err
		}
		keep = append(keep, id)
	}
	return tx.Gorm(ctx).Where("project_id = ? AND NOT (id = ANY(?))", projectID, store.TextArray(keep)).Delete(&Milestone{}).Error
}

// putMilestone writes one draft on its row among cur (by id, else by the title of one not taken) or a new one.
func putMilestone(ctx context.Context, tx *Tx, projectID string, pos int, d MilestoneDraft, cur []Milestone, taken []string) (string, error) {
	i := slices.IndexFunc(cur, func(m Milestone) bool {
		return m.ID == d.ID || d.ID == "" && m.Title == d.Title && !slices.Contains(taken, m.ID)
	})
	if i < 0 && d.ID != "" {
		return "", ErrMilestoneUnknown
	}
	if i < 0 {
		status := orDefault(d.Status, MilestoneTodo)
		m := Milestone{ID: NewID("ms"), ProjectID: projectID, Pos: pos, Title: d.Title, DoneWhen: strings.TrimSpace(deref(d.DoneWhen)), Status: status}
		if status == MilestoneDone {
			now := time.Now()
			m.DoneAt = &now
		}
		return m.ID, tx.Gorm(ctx).Create(&m).Error
	}
	return cur[i].ID, UpdateMilestone(ctx, tx, projectID, cur[i].ID, MilestoneChange{Pos: &pos, Title: &d.Title, DoneWhen: d.DoneWhen, Status: nilIfEmpty(d.Status)})
}

// MilestoneChange is what UpdateMilestone writes (nil: unchanged).
type MilestoneChange struct {
	Pos                     *int
	Title, DoneWhen, Status *string
}

// UpdateMilestone changes one milestone; done_at follows the status.
func UpdateMilestone(ctx context.Context, tx *Tx, projectID, id string, ch MilestoneChange) error {
	set := map[string]any{}
	if ch.Pos != nil {
		set["pos"] = *ch.Pos
	}
	if ch.Title != nil {
		title := strings.TrimSpace(*ch.Title)
		if title == "" {
			return ErrMilestoneTitle
		}
		set["title"] = title
	}
	if ch.DoneWhen != nil {
		set["done_when"] = strings.TrimSpace(*ch.DoneWhen)
	}
	if ch.Status != nil {
		set["status"], set["done_at"] = *ch.Status, nil
		if *ch.Status == MilestoneDone {
			set["done_at"] = gorm.Expr("COALESCE(done_at, now())")
		}
	}
	return Changed(tx.Gorm(ctx).Model(&Milestone{}).Where("project_id = ? AND id = ?", projectID, id).Updates(stamped(set)))
}

// ConfirmMilestones makes the project's milestones the agreed ones (the user saved or accepted them).
func ConfirmMilestones(ctx context.Context, tx *Tx, projectID string) error {
	return Changed(tx.Gorm(ctx).Table("at_projects").Where("id = ?", projectID).
		Update("milestones_confirmed_at", gorm.Expr("COALESCE(milestones_confirmed_at, now())")))
}

// MilestoneByRef finds a milestone of the project by id or exact title (ErrMilestoneUnknown).
func MilestoneByRef(ctx context.Context, q DB, projectID, ref string) (Milestone, error) {
	m, err := take[Milestone](q.Gorm(ctx).Model(&Milestone{}).Select("*").Where("project_id = ? AND (id = ? OR title = ?)", projectID, ref, ref).
		Order(gorm.Expr("id = ? DESC, pos", ref)))
	if err == ErrNotFound {
		return m, ErrMilestoneUnknown
	}
	return m, err
}

// SetMilestoneThreads makes the project's threads with these numbers the milestone's only ones
// and returns the threads that moved.
func SetMilestoneThreads(ctx context.Context, tx *Tx, projectID, id string, nos []int) ([]string, error) {
	var moved []string
	err := tx.Gorm(ctx).Raw(`UPDATE at_threads SET milestone_id = CASE WHEN no IN @nos THEN @id END, updated_at = now()
		WHERE project_id = @project AND (no IN @nos AND milestone_id IS DISTINCT FROM @id OR no NOT IN @nos AND milestone_id = @id)
		RETURNING id`, map[string]any{"nos": append([]int{0}, nos...), "id": id, "project": projectID}).Scan(&moved).Error
	return moved, err
}

// EmitMilestones tells the project's pages to refetch the milestones.
func (tx *Tx) EmitMilestones(ctx context.Context, projectID string) error {
	_, err := tx.Emit(ctx, projectID, nil, EvMilestones, "", map[string]any{"project_id": projectID})
	return err
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
