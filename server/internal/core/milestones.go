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

// Milestone is a row of at_milestones with the progress of its threads. One archived after it was done
// still counts; one archived before that does not.
type Milestone struct {
	ID         string     `json:"id"`
	ProjectID  string     `json:"-"`
	Pos        int        `json:"pos"`
	Title      string     `json:"title"`
	DoneWhen   string     `json:"done_when" doc:"What makes it done, in a sentence"`
	Status     string     `json:"status" enum:"todo,doing,done" doc:"Set by the coordinator or the user; never by itself when its threads end"`
	DoneAt     *time.Time `json:"done_at"`
	TasksTotal int        `json:"tasks_total" gorm:"->" doc:"Threads in it; of the archived ones those that were done"`
	TasksDone  int        `json:"tasks_done" gorm:"->" doc:"The done ones, archived since or not"`
	// TasksArchived is the part of both counts that the thread lists leave out.
	TasksArchived int       `json:"tasks_archived" gorm:"->" doc:"The ones archived after they were done, counted in tasks_total and tasks_done"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// TableName maps Milestone to at_milestones.
func (Milestone) TableName() string { return "at_milestones" }

// MilestoneList is a project's milestones in order.
type MilestoneList struct {
	State string      `json:"state" enum:"none,draft,ready" doc:"none = no milestones; draft = the coordinator's first split waits for the user's confirmation; ready = confirmed"`
	Rev   string      `json:"rev" doc:"Names this state of the list: PUT with an older one is refused (409)"`
	Items []Milestone `json:"items"`

	Archived int `json:"archived" doc:"The project's archived threads, in a milestone or not"`
	Done     int `json:"done" doc:"The project's threads in phase group done, in a milestone or not"`
}

// ProjectMilestones loads a project's milestones with their progress.
func ProjectMilestones(ctx context.Context, q DB, projectID string) (MilestoneList, error) {
	l := MilestoneList{State: store.MilestonesNone}
	var err error
	l.Items, err = find[Milestone](q.Gorm(ctx).Table("at_milestones m").Select("m.*, n.*").
		Joins(`CROSS JOIN LATERAL (SELECT count(*) FILTER (WHERE t.status <> 'archived' OR t.archived_from = 'done') AS tasks_total,
			count(*) FILTER (WHERE 'done' IN (t.status, t.archived_from)) AS tasks_done,
			count(*) FILTER (WHERE t.archived_from = 'done') AS tasks_archived
			FROM at_threads t WHERE t.milestone_id = m.id) n`).
		Where("m.project_id = ?", projectID).Order("m.pos, m.id"))
	if err != nil {
		return l, err
	}
	var confirmed bool
	if err := store.QueryRow(ctx, q, `SELECT p.milestones_confirmed_at IS NOT NULL, n.archived, n.done FROM at_projects p
		CROSS JOIN LATERAL (SELECT count(*) FILTER (WHERE t.status = 'archived') AS archived,
			count(*) FILTER (WHERE `+store.ThreadPhaseDone+`) AS done FROM at_threads t WHERE t.project_id = p.id) n
		WHERE p.id = $1`, projectID).Scan(&confirmed, &l.Archived, &l.Done); err != nil {
		return l, MapErr(err)
	}
	l.State, l.Rev = store.MilestonesState(len(l.Items), confirmed), milestonesRev(l.Items)
	return l, nil
}

// Lines writes the list for the coordinator, a milestone per line with its id.
func (l MilestoneList) Lines() string {
	lines := make([]string, len(l.Items))
	for i, m := range l.Items {
		lines[i] = fmt.Sprintf("%d. %s [%s] %s", i+1, m.ID, m.Status, m.Title)
		if m.DoneWhen != "" {
			lines[i] += " — " + m.DoneWhen
		}
	}
	return strings.Join(lines, "\n")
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
// threads belong to none. An emptied list starts over: the next split is a draft again. The caller
// holds LockMilestones.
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
	if err := tx.Gorm(ctx).Where("project_id = ? AND NOT (id = ANY(?))", projectID, store.TextArray(keep)).Delete(&Milestone{}).Error; err != nil {
		return err
	}
	tx.NotifyProjectWaiting(projectID) // a draft may have appeared or gone
	if len(drafts) > 0 {
		return nil
	}
	return tx.Gorm(ctx).Table("at_projects").Where("id = ?", projectID).Update("milestones_confirmed_at", nil).Error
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
	return cur[i].ID, changeMilestone(ctx, tx, cur[i], MilestoneChange{Pos: &pos, Title: &d.Title, DoneWhen: d.DoneWhen, Status: nilIfEmpty(d.Status), PushDone: true})
}

// MilestoneChange is what UpdateMilestone writes (nil: unchanged).
type MilestoneChange struct {
	Pos                     *int
	Title, DoneWhen, Status *string
	// PushDone makes its completion a system notification: someone else than the user marked it.
	PushDone bool
}

// UpdateMilestone changes one milestone; another one's title is refused. The caller holds
// LockMilestones.
func UpdateMilestone(ctx context.Context, tx *Tx, projectID, id string, ch MilestoneChange) error {
	cur, err := find[Milestone](tx.Gorm(ctx).Model(&Milestone{}).Select("*").Where("project_id = ?", projectID))
	if err != nil {
		return err
	}
	i := slices.IndexFunc(cur, func(m Milestone) bool { return m.ID == id })
	if i < 0 {
		return ErrNotFound
	}
	if ch.Title != nil {
		title := strings.TrimSpace(*ch.Title)
		if title == "" || slices.ContainsFunc(cur, func(m Milestone) bool { return m.ID != id && m.Title == title }) {
			return ErrMilestoneTitle
		}
		ch.Title = &title
	}
	return changeMilestone(ctx, tx, cur[i], ch)
}

// changeMilestone writes what differs from m (nothing: the list's rev stays); done_at follows the
// status, and reaching done is recorded as a change of the project.
func changeMilestone(ctx context.Context, tx *Tx, m Milestone, ch MilestoneChange) error {
	set := map[string]any{}
	if ch.Pos != nil && *ch.Pos != m.Pos {
		set["pos"] = *ch.Pos
	}
	if ch.Title != nil && *ch.Title != m.Title {
		set["title"], m.Title = *ch.Title, *ch.Title
	}
	if ch.DoneWhen != nil && strings.TrimSpace(*ch.DoneWhen) != m.DoneWhen {
		m.DoneWhen = strings.TrimSpace(*ch.DoneWhen)
		set["done_when"] = m.DoneWhen
	}
	done := false
	if ch.Status != nil && *ch.Status != m.Status {
		set["status"], set["done_at"] = *ch.Status, nil
		if done = *ch.Status == MilestoneDone; done {
			set["done_at"] = gorm.Expr("now()")
		}
	}
	if len(set) == 0 {
		return nil
	}
	if err := Changed(tx.Gorm(ctx).Model(&Milestone{}).Where("id = ?", m.ID).Updates(stamped(set))); err != nil || !done {
		return err
	}
	return feedMilestoneDone(ctx, tx, m, ch.PushDone)
}

func feedMilestoneDone(ctx context.Context, tx *Tx, m Milestone, push bool) error {
	n := NewFeed{ProjectID: &m.ProjectID, Kind: FeedMilestoneDone, Title: m.Title, Detail: m.DoneWhen, URL: ProjectPath(m.ProjectID, false, nil)}
	if err := store.QueryRow(ctx, tx, `SELECT user_id FROM at_projects WHERE id = $1`, m.ProjectID).Scan(&n.UserID); err != nil {
		return MapErr(err)
	}
	if push {
		now := time.Now()
		n.PushAt = &now
	}
	return AddFeed(ctx, tx, n)
}

// ConfirmMilestones makes the project's milestones the agreed ones; false: they were already, or
// there are none.
func ConfirmMilestones(ctx context.Context, tx *Tx, projectID string) (bool, error) {
	res := tx.Gorm(ctx).Table("at_projects").Where(`id = ? AND milestones_confirmed_at IS NULL
		AND EXISTS (SELECT 1 FROM at_milestones m WHERE m.project_id = at_projects.id)`, projectID).
		Update("milestones_confirmed_at", gorm.Expr("now()"))
	if res.Error != nil || res.RowsAffected == 0 {
		return false, res.Error
	}
	tx.NotifyProjectWaiting(projectID)
	return true, nil
}

// MilestonesUnseenMeta marks the message in the coordinator's chat that says the user changed the
// milestones, until the coordinator has seen them: the msg_id of the delivery that carries the
// list ("" = none yet). A carrier that has not arrived does not count.
const MilestonesUnseenMeta = "milestones_unseen"

const unseenMilestones = ` conversation_id = ? AND kind = '` + EventKind + `' AND meta->>'` + MilestonesUnseenMeta + `' IS NOT NULL
	AND NOT EXISTS (SELECT 1 FROM at_messages c WHERE c.meta->>'msg_id' = at_messages.meta->>'` + MilestonesUnseenMeta + `' AND c.delivered_at IS NOT NULL)`

// MilestonesNoteWaits: such a message is already there and nothing carries the list yet.
func MilestonesNoteWaits(ctx context.Context, q DB, conversationID string) (bool, error) {
	n, err := count(q.Gorm(ctx).Table("at_messages").Where("conversation_id = ? AND kind = ? AND meta->>'"+MilestonesUnseenMeta+"' = ''", conversationID, EventKind))
	return n > 0, err
}

// CarryMilestones makes the delivery msgID the one that shows the coordinator the user's changes
// of the milestones; false: it has seen them all.
func CarryMilestones(ctx context.Context, tx *Tx, conversationID, msgID string) (bool, error) {
	res := tx.Gorm(ctx).Exec(`UPDATE at_messages SET meta = meta || jsonb_build_object('`+MilestonesUnseenMeta+`', ?::text) WHERE`+unseenMilestones,
		msgID, conversationID)
	return res.RowsAffected > 0, res.Error
}

// SeeMilestones notes that the coordinator is shown the list now; false: it had seen every change.
func SeeMilestones(ctx context.Context, tx *Tx, conversationID string) (bool, error) {
	res := tx.Gorm(ctx).Exec(`UPDATE at_messages SET meta = meta - '`+MilestonesUnseenMeta+`' WHERE`+unseenMilestones, conversationID)
	return res.RowsAffected > 0, res.Error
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

// LockMilestones locks the project for a change of its milestones, after the threads the change may
// move (those of a milestone, and those numbered nos), by id.
func LockMilestones(ctx context.Context, tx *Tx, projectID string, nos []int) error {
	if err := LockThreads(ctx, tx, "project_id = ? AND (milestone_id IS NOT NULL OR no IN ?)", projectID, append([]int{0}, nos...)); err != nil {
		return err
	}
	return LockProject(ctx, tx, projectID)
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
