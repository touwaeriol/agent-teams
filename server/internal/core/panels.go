package core

import (
	"context"
	"slices"
	"time"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Panel branches (#93 §4.2, §4.3): panel/<thread no>/<meeting or group> gathers the result of a
// group's candidates and absorbs them (at_panels).

// Panel states and absorb progress.
const (
	PanelOpen    = "open"
	PanelMerged  = "merged"
	PanelDropped = "dropped"

	AbsorbPending = "pending"
	AbsorbQueued  = "queued"
)

// Panel is a row of at_panels.
type Panel struct {
	ConversationID string
	Branch         string
	MeetingID      string
	Groups         []string `gorm:"serializer:jsonb"`
	State          string
	Ready          bool
	Absorb         string
	RemoteErr      string
	Attempts       int
	CreatedAt      time.Time
}

// TableName is at_panels.
func (Panel) TableName() string { return "at_panels" }

// Ended reports a panel branch that takes no more tasks (merged, or dropped: an empty absorb).
func (p Panel) Ended() bool { return p.State != PanelOpen }

// Pending reports a panel branch with remote work left: its branch, or its empty absorb.
func (p Panel) Pending() bool { return !p.Ended() && !p.Ready || p.Absorb == AbsorbPending }

func panels(ctx context.Context, q DB) *gorm.DB { return q.Gorm(ctx).Model(&Panel{}) }

// LockPanels serializes every writer of a thread's panel branches (ensurePanel, drop_group,
// end_meeting, the merge hook) for the rest of the transaction: a row lock cannot cover a row
// that does not exist yet.
func LockPanels(ctx context.Context, tx *Tx, conversationID string) error {
	_, err := store.Exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtext($1))`, "at_panels:"+conversationID)
	return err
}

// PanelByBranch reads a panel branch (ErrNotFound when it has no row).
func PanelByBranch(ctx context.Context, q DB, conversationID, branch string) (Panel, error) {
	return take[Panel](panels(ctx, q).Where("conversation_id = ? AND branch = ?", conversationID, branch))
}

// LockPanel reads a panel branch FOR UPDATE.
func LockPanel(ctx context.Context, tx *Tx, conversationID, branch string) (Panel, error) {
	return take[Panel](panels(ctx, tx).Clauses(ForUpdate).Where("conversation_id = ? AND branch = ?", conversationID, branch))
}

// ThreadPanels lists a thread's panel branches, oldest first.
func ThreadPanels(ctx context.Context, q DB, conversationID string) ([]Panel, error) {
	return find[Panel](panels(ctx, q).Where("conversation_id = ?", conversationID).Order("created_at"))
}

// PanelOf is the unfinished panel branch (state <> merged) that absorbs one of groups (ok=false: none).
func PanelOf(ctx context.Context, q DB, conversationID string, groups []string) (Panel, bool, error) {
	return panelWith(ctx, q, conversationID, groups, func(p Panel) bool { return p.State != PanelMerged })
}

// AnyPanelOf is a panel branch, whatever its state, that absorbs one of groups (ok=false: none).
func AnyPanelOf(ctx context.Context, q DB, conversationID string, groups []string) (Panel, bool, error) {
	return panelWith(ctx, q, conversationID, groups, func(Panel) bool { return true })
}

func panelWith(ctx context.Context, q DB, conversationID string, groups []string, keep func(Panel) bool) (Panel, bool, error) {
	all, err := ThreadPanels(ctx, q, conversationID)
	if err != nil {
		return Panel{}, false, err
	}
	for _, p := range all {
		if keep(p) && slices.ContainsFunc(groups, func(g string) bool { return slices.Contains(p.Groups, g) }) {
			return p, true, nil
		}
	}
	return Panel{}, false, nil
}

// InsertPanel adds a panel branch (open, not ready).
func InsertPanel(ctx context.Context, tx *Tx, p Panel) (Panel, error) {
	p.State, p.Ready = PanelOpen, false
	err := tx.Gorm(ctx).Exec(`INSERT INTO at_panels (conversation_id, branch, meeting_id, groups) VALUES (?, ?, ?, ?)`,
		p.ConversationID, p.Branch, p.MeetingID, mustJSON(p.Groups)).Error
	if err != nil {
		return p, err
	}
	return PanelByBranch(ctx, tx, p.ConversationID, p.Branch)
}

// UpdatePanel changes columns of a panel branch.
func UpdatePanel(ctx context.Context, q DB, p Panel, set map[string]any) error {
	return panels(ctx, q).Where("conversation_id = ? AND branch = ?", p.ConversationID, p.Branch).Updates(set).Error
}

// PendingPanels lists the panel branches with remote work left (thread "" = all live threads).
func PendingPanels(ctx context.Context, q DB, threadID string) ([]Panel, error) {
	return find[Panel](panels(ctx, q).Where(`(? = '' OR conversation_id = ?) AND ((state <> 'merged' AND NOT ready) OR absorb = 'pending')
		AND conversation_id IN (SELECT id FROM at_threads WHERE status NOT IN ('done','failed','archived'))`, threadID, threadID).Order("created_at"))
}

// GroupWorkers are the members who took a candidate of the groups (claimed_by of their group work
// tasks, whatever their state), in name order.
func GroupWorkers(ctx context.Context, q DB, conversationID string, groups []string) ([]string, error) {
	var out []string
	err := q.Gorm(ctx).Raw(`SELECT DISTINCT claimed_by FROM at_tasks WHERE conversation_id = ? AND task_group = ANY(?)
		AND kind NOT IN ('review','decision','meeting') AND claimed_by <> '' ORDER BY claimed_by`,
		conversationID, store.TextArray(groups)).Scan(&out).Error
	return out, err
}

// GroupTasks lists the tasks of the groups, in id order.
func GroupTasks(ctx context.Context, q DB, conversationID string, groups []string) ([]Task, error) {
	return find[Task](tasks(ctx, q).Where("conversation_id = ? AND task_group = ANY(?)", conversationID, store.TextArray(groups)).Order("created_at"))
}

// PendingPushes counts the pushes made for the tasks' sake (a cancelled candidate's) that have
// not reported yet.
func PendingPushes(ctx context.Context, q DB, taskIDs []string) (int, error) {
	var n int
	err := q.Gorm(ctx).Raw(`SELECT count(*) FROM at_node_commands WHERE type = 'git.push' AND status IN ('pending','sent','acked')
		AND meta->>'record_task' = ANY(?)`, store.TextArray(taskIDs)).Scan(&n).Error
	return n, err
}

// OpenOnBranch counts a thread's unfinished tasks on a panel branch other than except.
func OpenOnBranch(ctx context.Context, q DB, conversationID, branch, except string) (int, error) {
	var n int
	err := q.Gorm(ctx).Raw(`SELECT count(*) FROM at_tasks WHERE conversation_id = ? AND target_branch = ? AND id <> ?
		AND status NOT IN ('done','failed','cancelled')`, conversationID, branch, except).Scan(&n).Error
	return n, err
}
