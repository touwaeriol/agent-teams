package core

import (
	"context"
	"database/sql"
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
	all, err := PanelsWith(ctx, q, conversationID, groups)
	if i := slices.IndexFunc(all, keep); err == nil && i >= 0 {
		return all[i], true, nil
	}
	return Panel{}, false, err
}

// PanelsWith lists the panel branches, whatever their state, that absorb one of groups.
func PanelsWith(ctx context.Context, q DB, conversationID string, groups []string) ([]Panel, error) {
	all, err := ThreadPanels(ctx, q, conversationID)
	return slices.DeleteFunc(all, func(p Panel) bool {
		return !slices.ContainsFunc(groups, func(g string) bool { return slices.Contains(p.Groups, g) })
	}), err
}

// InsertPanel adds a panel branch (open, not ready).
func InsertPanel(ctx context.Context, tx *Tx, p Panel) (Panel, error) {
	p.State, p.Ready = PanelOpen, false
	err := tx.Gorm(ctx).Exec(`INSERT INTO at_panels (conversation_id, branch, meeting_id, groups) VALUES (?, ?, ?, ?)`,
		p.ConversationID, p.Branch, p.MeetingID, mustJSON(p.Groups)).Error
	if err != nil {
		return p, err
	}
	if p, err = PanelByBranch(ctx, tx, p.ConversationID, p.Branch); err != nil {
		return p, err
	}
	return p, tx.panelMeetingsChanged(ctx, p)
}

// UpdatePanel changes columns of a panel branch; a new state shows on the meetings it belongs to.
func UpdatePanel(ctx context.Context, tx *Tx, p Panel, set map[string]any) error {
	if err := panels(ctx, tx).Where("conversation_id = ? AND branch = ?", p.ConversationID, p.Branch).Updates(set).Error; err != nil {
		return err
	}
	if _, ok := set["state"]; !ok {
		return nil
	}
	return tx.panelMeetingsChanged(ctx, p)
}

// MeetingPanel is the panel branch of a meeting: the one named after it, else the latest that
// absorbs a group of the candidates it refers to (or left out).
func MeetingPanel(ctx context.Context, q DB, m Meeting) (Panel, bool, error) {
	ids := []string{}
	for _, r := range m.Refs {
		ids = append(ids, r.Task)
	}
	for _, d := range m.Dropped {
		ids = append(ids, d.Task)
	}
	ps, err := find[Panel](panels(ctx, q).Where(`conversation_id = ? AND (meeting_id = ? OR EXISTS (SELECT 1 FROM at_tasks t
		WHERE t.conversation_id = at_panels.conversation_id AND t.id = ANY(?) AND t.task_group <> '' AND jsonb_exists(at_panels.groups, t.task_group)))`,
		m.ConversationID, m.ID, store.TextArray(ids)).Order(gorm.Expr("meeting_id = ? DESC, created_at DESC", m.ID)).Limit(1))
	if err != nil || len(ps) == 0 {
		return Panel{}, false, err
	}
	return ps[0], true, nil
}

// panelMeetingsChanged re-emits the meetings (and their cards) whose panel branch is p.
func (tx *Tx) panelMeetingsChanged(ctx context.Context, p Panel) error {
	th, err := ThreadByID(ctx, tx, p.ConversationID)
	if err != nil {
		return err
	}
	all, err := ThreadMeetings(ctx, tx, p.ConversationID)
	if err != nil {
		return err
	}
	for _, m := range all {
		mp, ok, err := MeetingPanel(ctx, tx, m)
		if err == nil && ok && mp.Branch == p.Branch {
			_, _, err = tx.MeetingChanged(ctx, th, m)
		}
		if err != nil {
			return err
		}
	}
	return nil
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

// GroupPushed reports whether a candidate of the groups delivered code (every push of a candidate
// is recorded in its pushed).
func GroupPushed(ctx context.Context, q DB, conversationID string, groups []string) (bool, error) {
	var ok bool
	err := q.Gorm(ctx).Raw(`SELECT EXISTS (SELECT 1 FROM at_tasks WHERE conversation_id = ? AND task_group = ANY(?)
		AND kind NOT IN ('review','decision','meeting') AND pushed <> '{}'::jsonb)`, conversationID, store.TextArray(groups)).Scan(&ok).Error
	return ok, err
}

// GroupTasks lists the tasks of the groups, in id order.
func GroupTasks(ctx context.Context, q DB, conversationID string, groups []string) ([]Task, error) {
	return find[Task](tasks(ctx, q).Where("conversation_id = ? AND task_group = ANY(?)", conversationID, store.TextArray(groups)).Order("created_at"))
}

// PendingPushes counts the pushes made for the sake of a candidate of the groups (a cancelled
// candidate's, push_branch, autoPush, complete_task's) that have not reported yet.
func PendingPushes(ctx context.Context, q DB, conversationID string, groups []string) (int, error) {
	var n int
	err := q.Gorm(ctx).Raw(`SELECT count(*) FROM at_node_commands WHERE type = 'git.push' AND status IN ('pending','sent','acked')
		AND meta->>'thread_id' = ? AND COALESCE(meta->>'record_task', meta->>'task_id') IN (SELECT id FROM at_tasks WHERE conversation_id = ? AND task_group = ANY(?))`,
		conversationID, conversationID, store.TextArray(groups)).Scan(&n).Error
	return n, err
}

// BranchMerged reports whether the thread's branch merged: every repository it was queued for,
// and every one a live task on it pushed to, has a merge of it that went through (a repository
// left out of the queue keeps it unmerged). absorb counts only the platform's entries (a dropped
// branch: what the landings it gave up queued or pushed does not count).
func BranchMerged(ctx context.Context, q DB, threadID, branch string, absorb bool) (bool, error) {
	var ok bool
	err := q.Gorm(ctx).Raw(`WITH need AS (
			SELECT repo FROM at_merge_queue WHERE thread_id = @t AND head_branch = @b AND (NOT @a OR employee = 'platform')
			UNION SELECT jsonb_object_keys(pushed) FROM at_tasks WHERE conversation_id = @t AND target_branch = @b AND NOT @a
				AND created_by <> 'platform' AND status NOT IN ('cancelled','failed'))
		SELECT count(*) > 0 AND coalesce(bool_and(EXISTS (SELECT 1 FROM at_merge_queue m WHERE m.thread_id = @t AND m.head_branch = @b
			AND m.repo = need.repo AND m.status = 'merged' AND (NOT @a OR m.employee = 'platform'))), false) FROM need`,
		sql.Named("t", threadID), sql.Named("b", branch), sql.Named("a", absorb)).Scan(&ok).Error
	return ok, err
}

// BranchMergedRepos lists the repositories where a merge of the thread's branch went through.
func BranchMergedRepos(ctx context.Context, q DB, threadID, branch string) ([]string, error) {
	var out []string
	err := q.Gorm(ctx).Raw(`SELECT DISTINCT repo FROM at_merge_queue WHERE thread_id = ? AND head_branch = ? AND status = 'merged' ORDER BY repo`,
		threadID, branch).Scan(&out).Error
	return out, err
}

// BranchPartlyMerged reports a merge of the branch by a member (not the platform's absorb) that
// went through: its content is in the thread branch, at least in one repository.
func BranchPartlyMerged(ctx context.Context, q DB, threadID, branch string) (bool, error) {
	var ok bool
	err := q.Gorm(ctx).Raw(`SELECT EXISTS (SELECT 1 FROM at_merge_queue WHERE thread_id = ? AND head_branch = ? AND status = 'merged'
		AND employee <> 'platform')`, threadID, branch).Scan(&ok).Error
	return ok, err
}

// OpenOnBranch counts a thread's unfinished tasks on a panel branch other than except.
func OpenOnBranch(ctx context.Context, q DB, conversationID, branch, except string) (int, error) {
	var n int
	err := q.Gorm(ctx).Raw(`SELECT count(*) FROM at_tasks WHERE conversation_id = ? AND target_branch = ? AND id <> ?
		AND status NOT IN ('done','failed','cancelled')`, conversationID, branch, except).Scan(&n).Error
	return n, err
}

// AbsorbInQueue reports a platform absorb task of the branch still in the merge queue (unfinished
// and not blocked: a blocked one left the queue on a conflict or failed CI).
func AbsorbInQueue(ctx context.Context, q DB, conversationID, branch string) (bool, error) {
	var ok bool
	err := q.Gorm(ctx).Raw(`SELECT EXISTS (SELECT 1 FROM at_tasks WHERE conversation_id = ? AND target_branch = ? AND created_by = 'platform'
		AND status NOT IN ('done','failed','cancelled','blocked'))`, conversationID, branch).Scan(&ok).Error
	return ok, err
}
