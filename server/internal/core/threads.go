package core

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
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

// LockThread locks and loads a thread, before the project (the lock order is at LockProject). New
// rows of the thread do not wait for it: what must not appear while the holder decides whether the
// thread may end (runs, merges, question cards) takes this lock before its insert.
func LockThread(ctx context.Context, tx *Tx, id string) (Thread, error) {
	return take[Thread](threads(ctx, tx).Clauses(ForNoKeyUpdate).Where("id = ?", id))
}

// LockThreads locks the threads where selects, by id, for a change that locks the project next.
func LockThreads(ctx context.Context, tx *Tx, where string, args ...any) error {
	var ids []string
	return tx.Gorm(ctx).Table("at_threads").Clauses(ForNoKeyUpdate).Where(where, args...).Order("id").Pluck("id", &ids).Error
}

// errTreeGrew: a subthread was opened while LockThreadTree waited for its locks.
var errTreeGrew = errors.New("a subthread was opened meanwhile")

// LockThreadTree locks a thread together with its subthreads (one level, open_subthread), by id, then
// their pull request rows (at_thread_repos: before the project, which the first event locks), for a change
// that may reach them; the caller holds no thread or project lock yet. open_subthread locks the parent, so
// none is added once this returns.
func LockThreadTree(ctx context.Context, tx *Tx, id string) (Thread, []Thread, error) {
	return lockThreadTree(ctx, tx, id, ForNoKeyUpdate)
}

// lockThreadTree takes the thread itself with strength own, its subthreads as for an update.
func lockThreadTree(ctx context.Context, tx *Tx, id string, own clause.Locking) (Thread, []Thread, error) {
	const tree = "id = ? OR parent_id = ?"
	for {
		var all []Thread
		err := tx.Savepoint(ctx, func(sub *Tx) error {
			var err error
			if all, err = lockEach(ctx, sub, id, own, threads(ctx, sub).Where(tree, id, id)); err != nil {
				return err
			}
			n, err := count(threads(ctx, sub).Where(tree, id, id))
			if err == nil && n > len(all) {
				return errTreeGrew // the rollback gives the locks back: taking one more now would be out of order
			}
			if err != nil {
				return err
			}
			return lockThreadRepos(ctx, sub, all)
		})
		if errors.Is(err, errTreeGrew) {
			continue
		}
		i := slices.IndexFunc(all, func(t Thread) bool { return t.ID == id })
		if err != nil || i < 0 {
			return Thread{}, nil, cmp.Or(err, ErrNotFound)
		}
		t := all[i]
		return t, slices.Delete(all, i, i+1), nil
	}
}

// lockEach locks and loads the threads which selects one by one in id order: id with own, the others with
// ForNoKeyUpdate. One deleted meanwhile is left out.
func lockEach(ctx context.Context, tx *Tx, id string, own clause.Locking, which *gorm.DB) ([]Thread, error) {
	var ids []string
	if err := which.Order("id").Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	var all []Thread
	for _, next := range ids {
		strength := ForNoKeyUpdate
		if next == id {
			strength = own
		}
		t, err := take[Thread](threads(ctx, tx).Clauses(strength).Where("id = ?", next))
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		all = append(all, t)
	}
	return all, nil
}

// LockThreadForDelete is LockThreadTree (deleting a thread frees its subthreads) that also waits for
// uncommitted new rows of the thread, as the delete itself will: waiting only then, with the project
// locked, would deadlock with their writer. The subthreads only lose their parent_id, which is no key: new
// rows of theirs, whose writer may hold the project, do not wait for the delete.
func LockThreadForDelete(ctx context.Context, tx *Tx, id string) (Thread, error) {
	t, _, err := lockThreadTree(ctx, tx, id, ForUpdate)
	return t, err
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

// HomeThreads lists a project's open threads, ended ones still waiting on the user, and its
// latest ended ones (at most ended, archived left out), in Threads order.
func HomeThreads(ctx context.Context, q DB, projectID string, ended int) ([]Thread, error) {
	recent := threads(ctx, q).Select("id").Where("project_id = ? AND status IN ('done','failed')", projectID).
		Order("finished_at DESC NULLS LAST, no DESC").Limit(ended)
	return find[Thread](q.Gorm(ctx).Table("at_threads t").
		Where("t.project_id = ? AND (t.status IN ? OR "+store.ReminderAwaitsUser+" OR "+store.FailedAwaitsUser+" OR t.id IN (?))",
			projectID, openStatuses, recent).
		Order("t.pinned_at DESC NULLS LAST, t.no DESC"))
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
// Entering or leaving a user-waiting status notifies the project's owner (NotifyProjectWaiting),
// and start / review / done / failed transitions record a project feed entry in the same transaction.
func SetThreadStatus(ctx context.Context, tx *Tx, id, status, pauseReason string) (string, error) {
	var row struct {
		Prev, ProjectID, UserID, Title, Goal, Summary, MergePolicy, ProjectKind string
		Flows                                                                   []byte
		WasStarted                                                              bool
		No                                                                      int
		PRNumber                                                                *int
		MergeError                                                              *string
	}
	err := store.QueryRow(ctx, tx, `UPDATE at_threads t SET status = $2, pause_reason = $3, updated_at = now(),
		status_since = CASE WHEN old.status <> $2 THEN now() ELSE t.status_since END,
		started_at = CASE WHEN $2 = 'running' AND t.started_at IS NULL THEN now() ELSE t.started_at END,
		finished_at = CASE WHEN $2 IN ('done','failed','archived') THEN COALESCE(t.finished_at, now()) ELSE t.finished_at END,
		done_pending_at = CASE WHEN $2 IN ('done','failed','archived') THEN NULL ELSE t.done_pending_at END
		FROM at_threads old JOIN at_projects p ON p.id = old.project_id
		WHERE t.id = $1 AND old.id = t.id
		RETURNING old.status, old.started_at IS NOT NULL, t.project_id, t.user_id, t.no, t.title, t.goal,
			t.summary, t.pr_number, t.merge_error, t.flows, p.merge_policy, p.kind`, id, status, pauseReason).
		Scan(&row.Prev, &row.WasStarted, &row.ProjectID, &row.UserID, &row.No, &row.Title, &row.Goal,
			&row.Summary, &row.PRNumber, &row.MergeError, &row.Flows, &row.MergePolicy, &row.ProjectKind)
	if err != nil {
		return "", MapErr(err)
	}
	if (row.Prev == "review") != (status == "review") || (row.Prev == "failed") != (status == "failed") || (row.Prev == "archived") != (status == "archived") {
		tx.NotifyProjectWaiting(row.ProjectID)
	}
	if row.ProjectKind == store.KindSession {
		return row.Prev, nil
	}
	var flows []ThreadFlow
	_ = json.Unmarshal(row.Flows, &flows)
	cur := Thread{Status: status, Flows: flows, PRNumber: row.PRNumber, MergeError: row.MergeError}
	var feed *NewFeed
	url := ProjectPath(row.ProjectID, false, &row.No)
	switch {
	case status == "running" && !row.WasStarted:
		detail := ""
		if row.Goal != "" && row.Goal != row.Title {
			detail = row.Goal
		}
		feed = &NewFeed{Kind: FeedThreadOpened, Words: titled(msg.T("#{no} {title} 已开始", "no", row.No, "title", row.Title)), Detail: detail, URL: url}
	case status == "done" && row.Prev != "done" && row.Prev != "archived":
		feed = &NewFeed{Kind: FeedThreadDone, Words: titled(msg.T("#{no} {title} 已完成", "no", row.No, "title", row.Title)), Detail: feedExcerpt(row.Summary), URL: url}
	case status == "failed" && row.Prev != "failed" && row.Prev != "archived":
		feed = &NewFeed{Kind: FeedThreadFailed, Words: titled(msg.T("#{no} {title} 失败", "no", row.No, "title", row.Title)), Detail: feedExcerpt(row.Summary), URL: url}
	case status == "review" && row.Prev != "review" && row.Prev != "archived" && AwaitsUser(cur, row.MergePolicy):
		f := reviewFeed(row.ProjectID, row.No, row.Title, row.PRNumber, row.MergeError)
		feed = &f
	}
	if feed == nil {
		return row.Prev, nil
	}
	feed.UserID, feed.ProjectID, feed.ThreadID = row.UserID, &row.ProjectID, &id
	return row.Prev, AddFeed(ctx, tx, *feed)
}

func reviewFeed(projectID string, no int, title string, prNumber *int, mergeError *string) NewFeed {
	url := ProjectPath(projectID, false, &no) + "?card=review"
	if deref(mergeError) != "" {
		return NewFeed{Kind: FeedThreadReview, Words: titled(msg.T("#{no} {title} 合并未完成，等你处理", "no", no, "title", title)), Detail: *mergeError, URL: url}
	}
	detail := ""
	if prNumber != nil {
		detail = fmt.Sprintf("PR #%d", *prNumber)
	}
	return NewFeed{Kind: FeedThreadReview, Words: titled(msg.T("#{no} {title} 等你验收", "no", no, "title", title)), Detail: detail, URL: url}
}

func feedExcerpt(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			if utf8.RuneCountInString(line) <= 140 {
				return line
			}
			r := []rune(line)
			return strings.TrimSpace(string(r[:139])) + "…"
		}
	}
	return ""
}

// UpdateThread applies column changes. Setting merge_error, flows or stalled_at notifies
// the project's owner (NotifyProjectWaiting).
func UpdateThread(ctx context.Context, tx *Tx, id string, set map[string]any) error {
	if len(set) == 0 {
		return nil
	}
	if err := Changed(tx.Gorm(ctx).Table("at_threads").Where("id = ?", id).Updates(stamped(set))); err != nil {
		return err
	}
	_, mergeErr := set["merge_error"]
	_, hasFlows := set["flows"]
	_, stalled := set["stalled_at"]
	if mergeErr || stalled || hasFlows {
		return tx.notifyThreadWaiting(ctx, id)
	}
	return nil
}

// RecordPROpened records a pr_opened feed entry for a newly opened repository pull request in tx
// (deduplicated by repository and PR number; ignored for sessions).
func RecordPROpened(ctx context.Context, tx *Tx, threadID, repo string, number int, prURL string) error {
	var th struct {
		ProjectID, UserID, Title, Kind string
		No                             int
	}
	err := store.Raw(ctx, tx, `SELECT t.project_id, t.user_id, t.no, t.title, p.kind
		FROM at_threads t JOIN at_projects p ON p.id = t.project_id WHERE t.id = $1`, threadID).Scan(&th).Error
	if err != nil || th.ProjectID == "" || th.Kind == store.KindSession {
		return err
	}
	var seen bool
	if err := store.QueryRow(ctx, tx, `SELECT EXISTS (SELECT 1 FROM at_feed WHERE thread_id = $1 AND kind = $2
		AND COALESCE(data->>'repo', '') = $3 AND COALESCE((data->>'pr_number')::int, 0) = $4)`,
		threadID, FeedPROpened, repo, number).Scan(&seen); err != nil || seen {
		return err
	}
	return AddFeed(ctx, tx, NewFeed{UserID: th.UserID, ProjectID: &th.ProjectID, ThreadID: &threadID, Kind: FeedPROpened,
		Words: titled(msg.T("#{no} {title} 开出 PR #{pr}", "no", th.No, "title", th.Title, "pr", number)), Detail: repo,
		URL: ProjectPath(th.ProjectID, false, &th.No), Data: map[string]any{"repo": repo, "pr_number": number, "pr_url": prURL}})
}

// RecordPRMerged records a pr_merged feed entry once a thread's pull requests are all merged
// (deduplicated by PR number; ignored for sessions).
func RecordPRMerged(ctx context.Context, tx *Tx, t Thread) error {
	var kind string
	if err := store.QueryRow(ctx, tx, `SELECT kind FROM at_projects WHERE id = $1`, t.ProjectID).Scan(&kind); err != nil || kind == store.KindSession {
		return MapErr(err)
	}
	prNo := 0
	if t.PRNumber != nil {
		prNo = *t.PRNumber
	}
	var seen bool
	if err := store.QueryRow(ctx, tx, `SELECT EXISTS (SELECT 1 FROM at_feed WHERE thread_id = $1 AND kind = $2
		AND COALESCE((data->>'pr_number')::int, 0) = $3)`, t.ID, FeedPRMerged, prNo).Scan(&seen); err != nil || seen {
		return err
	}
	title := msg.T("#{no} {title} 的 PR 已合并", "no", t.No, "title", t.Title)
	if prNo > 0 {
		title = msg.T("#{no} {title} 的 PR #{pr} 已合并", "no", t.No, "title", t.Title, "pr", prNo)
	}
	return AddFeed(ctx, tx, NewFeed{UserID: t.UserID, ProjectID: &t.ProjectID, ThreadID: &t.ID, Kind: FeedPRMerged,
		Words: titled(title), URL: ProjectPath(t.ProjectID, false, &t.No), Data: map[string]any{"pr_number": prNo}})
}

// RecordThreadMergeError records a thread_review feed entry when a thread stays in review with a
// new merge_error that waits on the user (missing required CI checks or a failed merge).
func RecordThreadMergeError(ctx context.Context, tx *Tx, t Thread, reason string) error {
	if t.Status != "review" || reason == "" || deref(t.MergeError) == reason {
		return nil
	}
	var kind string
	if err := store.QueryRow(ctx, tx, `SELECT kind FROM at_projects WHERE id = $1`, t.ProjectID).Scan(&kind); err != nil || kind == store.KindSession {
		return MapErr(err)
	}
	f := reviewFeed(t.ProjectID, t.No, t.Title, t.PRNumber, &reason)
	f.UserID, f.ProjectID, f.ThreadID = t.UserID, &t.ProjectID, &t.ID
	return AddFeed(ctx, tx, f)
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
		(SELECT count(*) FROM at_questions q WHERE q.thread_id = th.id AND `+store.UserCardOpen+` AND q.kind = 'question'),
		(SELECT count(*) FROM at_questions q WHERE q.thread_id = th.id AND `+store.UserCardOpen+` AND q.kind = 'approval'),
		(SELECT count(*) FROM at_tasks WHERE thread_id = th.id AND status <> 'cancelled'),
		(SELECT count(*) FROM at_tasks WHERE thread_id = th.id AND status = 'done'),
		(SELECT count(*) FROM at_tasks WHERE thread_id = th.id AND status NOT IN ('done', 'failed', 'cancelled')),
		(SELECT count(*) FROM at_agent_runs WHERE project_id = th.project_id AND thread_id = th.id AND status IN `+runOpenSQL+`),
		(SELECT count(*) FROM at_schedules WHERE thread_id = th.id AND target = 'lead' AND status = 'active' AND enabled),
		(SELECT count(*) FROM at_merge_queue WHERE thread_id = th.id AND `+activeMerge+`),
		(SELECT count(*) FROM at_main_tasks WHERE thread_id = th.id),
		(SELECT count(*) FROM at_main_tasks WHERE thread_id = th.id AND status = 'done'),
		(SELECT count(*) FROM at_deliverables d WHERE d.thread_id = th.id AND `+notImageDeliverable+`),
		(SELECT merge_policy FROM at_projects WHERE id = th.project_id),
		(SELECT count(*) FROM at_notification_items i WHERE i.thread_id = th.id AND `+store.AIRequestOpen+`),
		COALESCE((SELECT `+store.ThreadWaitingCount+` FROM at_threads t JOIN at_projects p ON p.id = t.project_id WHERE t.id = th.id), 0)
		FROM unnest($1::text[], $2::text[]) AS th(id, project_id)`, ids, pids)
	type row struct {
		id          string
		c           ThreadCounts
		threadWaits int
	}
	got, err := collect(rows, err, func(r Scanner) (row, error) {
		var x row
		c := &x.c
		return x, r.Scan(&x.id, &c.QuestionsOpen, &c.ApprovalsOpen, &c.TasksTotal, &c.TasksDone, &c.TasksOpen, &c.RunsOpen,
			&c.SchedulesOpen, &c.MergesOpen, &c.MainTotal, &c.MainDone, &c.Deliverables, &c.MergePolicy, &c.AIRequests, &x.threadWaits)
	})
	out := make(map[string]ThreadCounts, len(got))
	for _, x := range got {
		x.c.Waiting = x.c.QuestionsOpen + x.c.ApprovalsOpen + x.c.AIRequests + x.threadWaits
		out[x.id] = x.c
	}
	return out, err
}

// AwaitsUser reports whether a thread in review waits on the user: an acceptance under manual
// delivery (DeliveryOfThread), or a merge that failed. Under pr and auto it waits on its PRs'
// checks only.
func AwaitsUser(t Thread, policy string) bool {
	return t.Status == "review" && (DeliveryOfThread(t, policy).Value == DeliverManual || t.MergeError != nil)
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
// reminder is cleared and the project's waiting state updated.
func SetThreadReminder(ctx context.Context, tx *Tx, threadID string, at *time.Time) error {
	var row struct {
		ProjectID   string
		WasReminded bool
	}
	err := tx.Gorm(ctx).Raw(`UPDATE at_threads t SET remind_at = ?, reminded_at = NULL
		FROM at_threads old WHERE t.id = ? AND old.id = t.id
		RETURNING t.project_id, old.reminded_at IS NOT NULL AS was_reminded`, at, threadID).Scan(&row).Error
	if err == nil && row.WasReminded {
		tx.NotifyProjectWaiting(row.ProjectID)
	}
	return err
}

// FireDueReminders moves every reminder due at now to reminded_at in one statement, so each
// fires exactly once however many runners race, signals NotifyProjectWaiting, and returns the
// threads it fired.
func FireDueReminders(ctx context.Context, tx *Tx, now time.Time) ([]string, error) {
	var ids []string
	rows, err := tx.Gorm(ctx).Raw(`UPDATE at_threads SET reminded_at = remind_at, remind_at = NULL
		WHERE remind_at IS NOT NULL AND remind_at <= ? RETURNING id, project_id, status`, now).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, pid, st string
		if err := rows.Scan(&id, &pid, &st); err != nil {
			return nil, err
		}
		ids = append(ids, id)
		if st != "archived" {
			tx.NotifyProjectWaiting(pid)
		}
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
