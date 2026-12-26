package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func threads(ctx context.Context, q DB) *gorm.DB { return q.Gorm(ctx).Model(&Thread{}) }

// ThreadByID loads a thread.
func ThreadByID(ctx context.Context, q DB, id string) (Thread, error) {
	return take[Thread](threads(ctx, q).Where("id = ?", id))
}

// ThreadOfUser loads a thread owned by the user (others' read as not found).
func ThreadOfUser(ctx context.Context, q DB, userID, id string) (Thread, error) {
	return take[Thread](threads(ctx, q).Where("id = ? AND user_id = ?", id, userID))
}

// ThreadByNo loads a project's thread by number.
func ThreadByNo(ctx context.Context, q DB, projectID string, no int) (Thread, error) {
	return take[Thread](threads(ctx, q).Where("project_id = ? AND no = ?", projectID, no))
}

// LockThread loads a thread FOR UPDATE.
func LockThread(ctx context.Context, tx *Tx, id string) (Thread, error) {
	return take[Thread](threads(ctx, tx).Clauses(ForUpdate).Where("id = ?", id))
}

// Threads lists a project's threads, pinned ones first (newest pin first), then newest
// first; statuses filters ("" = all).
func Threads(ctx context.Context, q DB, projectID string, statuses []string) ([]Thread, error) {
	g := threads(ctx, q).Where("project_id = ?", projectID)
	if len(statuses) > 0 {
		g = g.Where("status IN ?", statuses)
	}
	return find[Thread](g.Order("pinned_at DESC NULLS LAST, no DESC"))
}

// HomeThreads lists a project's open threads and its latest ended ones (at most ended, archived
// left out), in Threads order.
func HomeThreads(ctx context.Context, q DB, projectID string, ended int) ([]Thread, error) {
	recent := threads(ctx, q).Select("id").Where("project_id = ? AND status IN ('done','failed')", projectID).
		Order("finished_at DESC NULLS LAST, no DESC").Limit(ended)
	return find[Thread](threads(ctx, q).Where("project_id = ? AND (status IN ? OR id IN (?))", projectID, openStatuses, recent).
		Order("pinned_at DESC NULLS LAST, no DESC"))
}

// QueuedThreads lists a user's queued threads in creation order.
func QueuedThreads(ctx context.Context, q DB, userID string) ([]Thread, error) {
	return find[Thread](threads(ctx, q).Where("user_id = ? AND status = 'queued'", userID).Order("created_at, no"))
}

// QueuedThreadUsers lists the users that have queued threads.
func QueuedThreadUsers(ctx context.Context, q DB) ([]string, error) {
	var out []string
	err := threads(ctx, q).Where("status = 'queued'").Distinct().Pluck("user_id", &out).Error
	return out, err
}

// RunningThreadCount counts the user's threads that hold a running slot.
func RunningThreadCount(ctx context.Context, q DB, userID string) (int, error) {
	return count(threads(ctx, q).Where("user_id = ? AND status IN ('running','waiting')", userID))
}

// openStatuses are the statuses of a thread that has not ended.
var openStatuses = []string{"queued", "running", "waiting", "paused", "review"}

// ThreadEnded reports whether a status is an end (done, failed, archived).
func ThreadEnded(status string) bool {
	return status == "done" || status == "failed" || status == "archived"
}

// Subthreads lists a thread's subthreads in number order; open=true keeps the unfinished ones.
func Subthreads(ctx context.Context, q DB, parentID string, open bool) ([]Thread, error) {
	g := threads(ctx, q).Where("parent_id = ?", parentID)
	if open {
		g = g.Where("status IN ?", openStatuses)
	}
	return find[Thread](g.Order("no"))
}

// NewThread is what CreateThread stores.
type NewThread struct {
	ProjectID   string
	UserID      string
	Title       string
	Brief       string
	BaseBranch  string
	AutoApprove bool
	OpenedBy    string
	Roles       []store.Role
	// OnlyRoles are the member roles the lead may assign to (empty: all, stored as NULL).
	OnlyRoles []string
	// SourceMessageID is the user's message the thread was opened for (nil: none).
	SourceMessageID *int64
	// ForwardedBrief: the brief is the user's forwarded messages (forward into a new thread).
	ForwardedBrief bool
	// ParentID is the opening thread of a subthread (nil: top level).
	ParentID *string
	// Branch overrides the thread branch thread/<no>-<slug> (a session's session/<id>-<slug>).
	Branch string
	// BriefAttachments go with a session's first message (Thread.BriefAttachments).
	BriefAttachments []AttachmentRef
	// Goal is one sentence ('' = none); MilestoneID the milestone it belongs to (nil: none).
	Goal        string
	MilestoneID *string
}

// CreateThread inserts the thread's conversation (kind thread) and the thread row (status queued).
func CreateThread(ctx context.Context, tx *Tx, n NewThread) (Thread, error) {
	var no int
	if err := store.QueryRow(ctx, tx, `UPDATE at_projects SET thread_seq = thread_seq + 1, updated_at = now() WHERE id = $1
		RETURNING thread_seq`, n.ProjectID).Scan(&no); err != nil {
		return Thread{}, MapErr(err)
	}
	id := NewHex(6)
	err := tx.Gorm(ctx).Table("at_conversations").Create(map[string]any{"id": id, "user_id": n.UserID,
		"title": n.Title, "project_id": n.ProjectID, "kind": "thread"}).Error
	if err != nil {
		return Thread{}, err
	}
	roles, _ := json.Marshal(n.Roles)
	branch := n.Branch
	if branch == "" {
		branch = fmt.Sprintf("thread/%d-%s", no, Slug(n.Title))
	}
	err = tx.Gorm(ctx).Table("at_threads").Create(map[string]any{"id": id, "project_id": n.ProjectID,
		"user_id": n.UserID, "no": no, "title": n.Title, "brief": n.Brief,
		"branch": branch, "base_branch": n.BaseBranch,
		"auto_approve": n.AutoApprove, "opened_by": n.OpenedBy, "roles_snapshot": roles,
		"source_message_id": n.SourceMessageID, "forwarded_brief": n.ForwardedBrief, "parent_id": n.ParentID, "only_roles": onlyRolesValue(n.OnlyRoles),
		"brief_attachments": briefAttachmentsValue(n.BriefAttachments), "goal": n.Goal, "milestone_id": n.MilestoneID,
		"status_since": gorm.Expr("now()")}).Error
	if err != nil {
		return Thread{}, err
	}
	return ThreadByID(ctx, tx, id)
}

func briefAttachmentsValue(refs []AttachmentRef) any {
	if len(refs) == 0 {
		return jsonOf([]AttachmentRef{})
	}
	return jsonOf(refs)
}

func onlyRolesValue(roles []string) any {
	if len(roles) == 0 {
		return nil
	}
	return jsonOf(roles)
}

// Slug turns a title into a branch-safe ASCII slug (never empty).
func Slug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if ok {
			b.WriteRune(r)
			dash = false
			continue
		}
		if b.Len() > 0 && !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 32 {
		s = strings.Trim(s[:32], "-")
	}
	if s == "" {
		return "work"
	}
	return s
}

// SetThreadStatus changes the status and stamps started/finished; returns the previous status.
// Entering or leaving review notifies the project's owner (NotifyProjectWaiting).
func SetThreadStatus(ctx context.Context, tx *Tx, id, status, pauseReason string) (string, error) {
	var prev, projectID string
	err := store.QueryRow(ctx, tx, `UPDATE at_threads t SET status = $2, pause_reason = $3, updated_at = now(),
		status_since = CASE WHEN old.status <> $2 THEN now() ELSE t.status_since END,
		started_at = CASE WHEN $2 = 'running' AND t.started_at IS NULL THEN now() ELSE t.started_at END,
		finished_at = CASE WHEN $2 IN ('done','failed','archived') THEN COALESCE(t.finished_at, now()) ELSE t.finished_at END,
		done_pending_at = CASE WHEN $2 IN ('done','failed','archived') THEN NULL ELSE t.done_pending_at END
		FROM at_threads old WHERE t.id = $1 AND old.id = t.id RETURNING old.status, t.project_id`, id, status, pauseReason).
		Scan(&prev, &projectID)
	if err == nil && (prev == "review") != (status == "review") {
		tx.NotifyProjectWaiting(projectID)
	}
	return prev, MapErr(err)
}

// UpdateThread applies column changes. Setting merge_error notifies the project's owner
// (NotifyProjectWaiting): a thread in review with one waits on the user.
func UpdateThread(ctx context.Context, tx *Tx, id string, set map[string]any) error {
	if len(set) == 0 {
		return nil
	}
	if err := Changed(tx.Gorm(ctx).Table("at_threads").Where("id = ?", id).Updates(stamped(set))); err != nil {
		return err
	}
	if _, ok := set["merge_error"]; ok {
		return tx.notifyThreadWaiting(ctx, id)
	}
	return nil
}

// notifyThreadWaiting is NotifyProjectWaiting for the project of a thread.
func (tx *Tx) notifyThreadWaiting(ctx context.Context, threadID string) error {
	var projectID string
	if err := store.QueryRow(ctx, tx, `SELECT project_id FROM at_threads WHERE id = $1`, threadID).Scan(&projectID); err != nil {
		return MapErr(err)
	}
	tx.NotifyProjectWaiting(projectID)
	return nil
}

// ReviewsAwaitingUser lists a project's threads in review that wait on the user
// (store.ReviewAwaitsUser), in Threads order.
func ReviewsAwaitingUser(ctx context.Context, q DB, projectID string) ([]Thread, error) {
	return find[Thread](threads(ctx, q).Where(`project_id = ? AND id IN (SELECT t.id FROM at_threads t
		JOIN at_projects p ON p.id = t.project_id WHERE t.project_id = ? AND `+store.ReviewAwaitsUser+`)`, projectID, projectID).
		Order("pinned_at DESC NULLS LAST, no DESC"))
}

// ThreadCountsOf computes a thread's badges.
func ThreadCountsOf(ctx context.Context, q DB, t Thread) (ThreadCounts, error) {
	m, err := ThreadCountsByID(ctx, q, []Thread{t})
	return m[t.ID], err
}

// ThreadCountsByID computes the badges of threads (one query for all), by thread id.
func ThreadCountsByID(ctx context.Context, q DB, ts []Thread) (map[string]ThreadCounts, error) {
	ids, pids := make([]string, len(ts)), make([]string, len(ts))
	for i, t := range ts {
		ids[i], pids[i] = t.ID, t.ProjectID
	}
	rows, err := store.Query(ctx, q, `SELECT th.id,
		(SELECT count(*) FROM at_questions WHERE thread_id = th.id AND status = 'open' AND audience = 'user' AND kind = 'question'
			AND `+liveTaskCard+`),
		(SELECT count(*) FROM at_questions WHERE thread_id = th.id AND status = 'open' AND audience = 'user' AND kind = 'approval'),
		(SELECT count(*) FROM at_tasks WHERE thread_id = th.id AND status <> 'cancelled'),
		(SELECT count(*) FROM at_tasks WHERE thread_id = th.id AND status = 'done'),
		(SELECT count(*) FROM at_tasks WHERE thread_id = th.id AND status NOT IN ('done', 'failed', 'cancelled')),
		(SELECT count(*) FROM at_agent_runs WHERE project_id = th.project_id AND thread_id = th.id AND status IN `+runOpenSQL+`),
		(SELECT count(*) FROM at_schedules WHERE thread_id = th.id AND target = 'lead' AND status = 'active' AND enabled),
		(SELECT count(*) FROM at_merge_queue WHERE thread_id = th.id AND `+activeMerge+`),
		(SELECT count(*) FROM at_main_tasks WHERE thread_id = th.id),
		(SELECT count(*) FROM at_main_tasks WHERE thread_id = th.id AND status = 'done'),
		(SELECT count(*) FROM at_deliverables d WHERE d.thread_id = th.id AND `+notImageDeliverable+`),
		(SELECT merge_policy FROM at_projects WHERE id = th.project_id)
		FROM unnest($1::text[], $2::text[]) AS th(id, project_id)`, ids, pids)
	type row struct {
		id string
		c  ThreadCounts
	}
	got, err := collect(rows, err, func(r Scanner) (row, error) {
		var x row
		c := &x.c
		return x, r.Scan(&x.id, &c.QuestionsOpen, &c.ApprovalsOpen, &c.TasksTotal, &c.TasksDone, &c.TasksOpen, &c.RunsOpen,
			&c.SchedulesOpen, &c.MergesOpen, &c.MainTotal, &c.MainDone, &c.Deliverables, &c.MergePolicy)
	})
	out := make(map[string]ThreadCounts, len(got))
	for _, x := range got {
		out[x.id] = x.c
	}
	for _, t := range ts {
		c := out[t.ID]
		c.Waiting = c.QuestionsOpen + c.ApprovalsOpen
		if AwaitsUser(t, c.MergePolicy) {
			c.Waiting++
		}
		out[t.ID] = c
	}
	return out, err
}

// AwaitsUser reports whether a thread in review waits on the user: an acceptance under
// merge_policy manual, or a merge that failed. Under pr and auto it waits on its PRs' checks only.
func AwaitsUser(t Thread, policy string) bool {
	return t.Status == "review" && (policy == "manual" || t.MergeError != nil)
}

// MainTaskViews lists the plan with per-step task counts.
func MainTaskViews(ctx context.Context, q DB, threadID string) ([]MainTaskView, error) {
	m, err := mainTaskViews(ctx, q, []string{threadID})
	return orEmpty(m[threadID]), err
}

// mainTaskViews lists the plans of threads (one query for all).
func mainTaskViews(ctx context.Context, q DB, threadIDs []string) (map[string][]MainTaskView, error) {
	var rows []struct {
		ThreadID     string
		MainTaskView `gorm:"embedded"`
	}
	err := q.Gorm(ctx).Table("at_main_tasks m").Select(`m.thread_id, m.id, m.pos, m.title, m.status, m.auto_done,
		(SELECT count(*) FROM at_tasks t WHERE t.thread_id = m.thread_id AND t.main_task_id = m.id
		  AND t.status <> 'cancelled') AS tasks_total,
		(SELECT count(*) FROM at_tasks t WHERE t.thread_id = m.thread_id AND t.main_task_id = m.id
		  AND t.status = 'done') AS tasks_done`).Where("m.thread_id IN ?", threadIDs).Order("m.thread_id, m.pos").Find(&rows).Error
	out := map[string][]MainTaskView{}
	for _, r := range rows {
		out[r.ThreadID] = append(out[r.ThreadID], r.MainTaskView)
	}
	return out, err
}

// SourceMessage loads the user's message the thread was opened for (nil: none or deleted).
func SourceMessage(ctx context.Context, q DB, t Thread) (*Message, error) {
	if t.SourceMessageID == nil {
		return nil, nil
	}
	m, err := take[Message](q.Gorm(ctx).Where("id = ?", *t.SourceMessageID))
	if err == ErrNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// SystemPostMeta marks a message the platform posted on the user's behalf (scheduled tasks). Since
// #105 such posts are system events (role system, kind event); rows from before the 00730
// backfill may still be role=user with it, so the user's-words filter keeps excluding it.
const SystemPostMeta = "system_post"

// userWords filters a conversation's messages to the user's own words (role user, not a
// platform post; schedule_id marks scheduled posts written before system_post existed).
func userWords(g *gorm.DB, conversationID string) *gorm.DB {
	return g.Where(`conversation_id = ? AND role = 'user' AND NOT jsonb_exists(meta, ?)
		AND NOT jsonb_exists(meta, 'schedule_id')`, conversationID, SystemPostMeta)
}

// LatestUserMessageID is the user's message a coordinator turn acts on: the newest of the user's
// own messages delivered to the coordinator after its previous reply, not counting what it said so
// far in this turn (nil: none, e.g. the turn was started by a thread report or a scheduled task).
func LatestUserMessageID(ctx context.Context, q DB, conversationID string) (*int64, error) {
	var after int64
	if err := q.Gorm(ctx).Table("at_messages").Select("COALESCE(max(id), 0)").
		Where("conversation_id = ? AND role = 'leader' AND NOT jsonb_exists(meta, ?)", conversationID, SegmentMeta).Row().Scan(&after); err != nil {
		return nil, err
	}
	m, err := take[Message](userWords(q.Gorm(ctx).Model(&Message{}), conversationID).
		Where("id > ? AND delivered_at IS NOT NULL", after).Order("id DESC"))
	if err == ErrNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m.ID, nil
}

// UserWordByID loads one of the user's own messages of the conversation (ErrNotFound otherwise:
// another conversation, an employee's message or a platform post).
func UserWordByID(ctx context.Context, q DB, conversationID string, id int64) (Message, error) {
	return take[Message](userWords(q.Gorm(ctx).Model(&Message{}), conversationID).Where("id = ?", id))
}

// EmitThread emits the thread's current ThreadView.
func (tx *Tx) EmitThread(ctx context.Context, threadID string) error {
	t, err := ThreadByID(ctx, tx, threadID)
	if err != nil {
		return err
	}
	v, err := tx.store.ThreadViewOf(ctx, tx, t)
	if err != nil {
		return err
	}
	_, err = tx.Emit(ctx, t.ProjectID, &t.ID, EvThread, "", map[string]any{"thread": v})
	return err
}

// EmitMainTasks emits the plan of a thread.
func (tx *Tx) EmitMainTasks(ctx context.Context, t Thread) error {
	views, err := MainTaskViews(ctx, tx, t.ID)
	if err != nil {
		return err
	}
	_, err = tx.Emit(ctx, t.ProjectID, &t.ID, EvMainTask, "", map[string]any{"thread_no": t.No, "main_tasks": views})
	return err
}

// RefreshWaiting recomputes waiting_count and returns the status the thread should move to
// (running ↔ waiting), or "" when it stays.
func RefreshWaiting(ctx context.Context, tx *Tx, threadID string) (string, error) {
	t, err := LockThread(ctx, tx, threadID)
	if err != nil {
		return "", err
	}
	c, err := ThreadCountsOf(ctx, tx, t)
	if err != nil {
		return "", err
	}
	if err := tx.Gorm(ctx).Table("at_threads").Where("id = ?", threadID).Update("waiting_count", c.Waiting).Error; err != nil {
		return "", err
	}
	open := c.QuestionsOpen + c.ApprovalsOpen
	switch {
	case t.Status == "running" && open > 0:
		return "waiting", nil
	case t.Status == "waiting" && open == 0:
		return "running", nil
	}
	return "", nil
}

// SetThreadPinned pins (pinned_at = now) or unpins a thread.
func SetThreadPinned(ctx context.Context, tx *Tx, threadID string, pinned bool) error {
	var at any
	if pinned {
		at = gorm.Expr("now()")
	}
	return tx.Gorm(ctx).Table("at_threads").Where("id = ?", threadID).Update("pinned_at", at).Error
}

// SetThreadReminder sets when the thread's reminder fires (nil cancels it); either way a fired
// reminder is cleared.
func SetThreadReminder(ctx context.Context, tx *Tx, threadID string, at *time.Time) error {
	return tx.Gorm(ctx).Table("at_threads").Where("id = ?", threadID).
		Updates(map[string]any{"remind_at": at, "reminded_at": nil}).Error
}

// FireDueReminders moves every reminder due at now to reminded_at in one statement, so each
// fires exactly once however many runners race, and returns the threads it fired.
func FireDueReminders(ctx context.Context, tx *Tx, now time.Time) ([]string, error) {
	var ids []string
	rows, err := tx.Gorm(ctx).Raw(`UPDATE at_threads SET reminded_at = remind_at, remind_at = NULL
		WHERE remind_at IS NOT NULL AND remind_at <= ? RETURNING id`, now).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// EndLeadSchedules cancels the scheduled wake-ups a thread's lead or its members set for
// themselves (schedule_create) when the thread finishes or is archived; schedules the user or the
// coordinator aimed at the thread stay (they reopen a finished thread when they fire).
func EndLeadSchedules(ctx context.Context, tx *Tx, threadID string) error {
	return endSchedules(ctx, tx, `thread_id = ? AND created_by IN ('lead', 'member')`, threadID)
}

// endSchedules cancels the active schedules matching where and tells the pages about each.
func endSchedules(ctx context.Context, tx *Tx, where string, args ...any) error {
	var list []struct {
		ID, ProjectID string
		ThreadID      *string
	}
	err := tx.Gorm(ctx).Raw(`UPDATE at_schedules SET status = 'cancelled', next_run_at = NULL, ended_at = now(), updated_at = now()
		WHERE status = 'active' AND `+where+` RETURNING id, project_id, thread_id`, args...).Scan(&list).Error
	if err != nil {
		return err
	}
	for _, e := range list {
		if err := EmitSchedule(ctx, tx, e.ProjectID, e.ThreadID, e.ID); err != nil {
			return err
		}
	}
	return nil
}
