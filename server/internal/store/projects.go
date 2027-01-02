package store

import (
	"github.com/touwaeriol/agent-teams/server/internal/blobstore"
	"github.com/touwaeriol/agent-teams/server/internal/msg"

	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Project is a row of at_projects plus the sidebar counters.
type Project struct {
	ID          string
	UserID      string
	Name        string
	Description string
	Context     string
	Repos       []ProjectRepo `gorm:"->;serializer:jsonb"`
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Pinned      bool
	Archived    bool
	// SortOrder is the user's manual order (ascending, pinned first): set on create (first) and by
	// ReorderProjects only, never by activity (#88, 00670_project_sort_order.sql).
	SortOrder    int64
	WorkMode     string
	AutoApprove  bool
	Delivery     json.RawMessage
	OfficeLayout string
	Icon         string
	// CoordinatorPick / LeadPick are the project's agent choices (#151, 00940): the coordinator's
	// (kept: switching it in its conversation writes it) and new threads' leads ('' agent = auto).
	CoordinatorPick AgentPick
	LeadPick        AgentPick
	AutoResume      bool
	// WorkflowsEnabled / WorkflowsDisabled adjust which of the user's flows its leads follow:
	// flows off by default turned on here, and flows on by default turned off here.
	WorkflowsEnabled  []string `gorm:"serializer:pgtext"`
	WorkflowsDisabled []string `gorm:"serializer:pgtext"`
	// Kind is project (default) or session (多仓库会话: one thread, its employee talks to the user
	// directly; see migrations/00420_project_kind.sql).
	Kind string
	// TitleSource is where the name came from (TitleManual …); see 00650_project_title.sql.
	TitleSource string
	// AgentRunsPerThread caps a thread's sub-agent runs holding a slot (#119, default 8); more queue.
	AgentRunsPerThread int
	// Goal, Observer, Digest and RolesDisabled: 01010_redesign.sql. SeenAt is when the owner last
	// looked at the project's changes (nil: never).
	Goal          string
	Observer      bool
	Digest        bool
	RolesDisabled []string `gorm:"serializer:pgtext"`
	SeenAt        *time.Time
	// Milestone* sum up its milestones: whether the user confirmed them, how many, how many are
	// done, and the title of the first one under way (else to do).
	MilestonesConfirmed bool   `gorm:"->"`
	MilestonesTotal     int    `gorm:"->"`
	MilestonesDone      int    `gorm:"->"`
	MilestoneCurrent    string `gorm:"->"`
	Waiting             int    `gorm:"->"`
	ThreadsActive       int    `gorm:"->"`
	// SessionStatus is a session's state for the sidebar ('' for a project): see sessionStatusCol.
	SessionStatus string `gorm:"->"`
}

// TableName maps Project to at_projects.
func (Project) TableName() string { return "at_projects" }

// NewProject is what POST /api/projects stores.
type NewProject struct {
	Name, Description, Context string
	Goal                       string
	Repos                      []ProjectRepo
	WorkMode                   string
	AutoApprove                bool
	Delivery                   json.RawMessage
	// CoordinatorPick / LeadPick: the agent choices (Project.CoordinatorPick, LeadPick).
	CoordinatorPick, LeadPick AgentPick
	// Kind: '' = project; session for a 多仓库会话.
	Kind string
	// TitleSource: '' = manual (typed by the user).
	TitleSource string
	// Attachments are ids of the user's attachments uploaded without a project (POST
	// /api/uploads): they join the new project in its transaction (AdoptAttachments).
	Attachments []string
	// AttachmentTTL is their new retention (a use); 0 = 24 hours.
	AttachmentTTL time.Duration
}

// Project kinds (at_projects.kind).
const (
	KindProject = "project"
	KindSession = "session"
)

// Session reports whether the project is a 多仓库会话.
func (p Project) Session() bool { return p.Kind == KindSession }

// States of a project's milestones (core.MilestoneList.State).
const (
	MilestonesNone  = "none"
	MilestonesDraft = "draft"
	MilestonesReady = "ready"
)

// MilestonesState is the state of n milestones the user confirmed or not.
func MilestonesState(n int, confirmed bool) string {
	switch {
	case n == 0:
		return MilestonesNone
	case !confirmed:
		return MilestonesDraft
	}
	return MilestonesReady
}

func projectKind(k string) string {
	if k == "" {
		return KindProject
	}
	return k
}

// ProjectRepo is one repository bound to a project (at_project_repos), in project order.
type ProjectRepo struct {
	Repo            string  `json:"repo"`
	GitConnectionID *string `json:"git_connection_id"`
	// GitRepoID names a standalone repository (at_git_repos, git-repos.md §3.4); then Repo is its
	// slug and GitConnectionID is nil.
	GitRepoID *string `json:"git_repo_id"`
	// BaseBranch is the branch threads start from and open pull requests against (looked up
	// when the repository is added, editable in project settings; '' only for a GitHub
	// repository bound before 00480 until the control plane fills it in).
	BaseBranch string `json:"base_branch"`
}

// Standalone reports whether the repository is a standalone Git repository (no GitHub API).
func (r ProjectRepo) Standalone() bool { return r.GitRepoID != nil && *r.GitRepoID != "" }

// WaitingGrace is how long a failed thread or a down lead waits for the coordinator or node
// recovery before it counts as waiting on the user (等你处理).
const WaitingGrace = 10 * time.Minute

var waitingGraceSQL = fmt.Sprintf("interval '%d seconds'", int(WaitingGrace/time.Second))

// What waits on the user in a project: the sidebar badge (ProjectView.waiting), ThreadCounts,
// core.WaitingItems, GET /api/projects/{pid}/waiting, GET /api/me/waiting and system notifications
// all read these conditions.
const (
	// UserCardOpen is an open card addressed to the user whose bound task (if any) has not ended
	// (alias q = at_questions).
	UserCardOpen = `q.status = 'open' AND q.audience = 'user' AND q.kind IN ('question', 'approval')
		AND NOT EXISTS (SELECT 1 FROM at_tasks x WHERE x.conversation_id = q.conversation_id
		  AND x.id = q.task_id AND x.status IN ('done', 'failed', 'cancelled'))`
	// ReviewAwaitsUser is a thread in review that waits on the user (alias t = at_threads): an acceptance under manual delivery (ThreadDelivery), or a merge that
	// failed (core.AwaitsUser).
	ReviewAwaitsUser = `t.status = 'review' AND ((` + ThreadDelivery + `) = 'manual' OR t.merge_error IS NOT NULL)`
	// AIRequestOpen is an unanswered notify_user request in a live conversation whose thread (if any)
	// has not stopped asking (alias i = at_notification_items).
	AIRequestOpen = `i.kind = 'ai_request' AND i.status <> 'resolved'
		AND EXISTS (SELECT 1 FROM at_conversations c WHERE c.id = i.conversation_id)
		AND (i.thread_id IS NULL OR EXISTS (SELECT 1 FROM at_threads th WHERE th.id = i.thread_id
		  AND th.status NOT IN ('done', 'failed', 'archived', 'paused')))
		AND NOT EXISTS (SELECT 1 FROM at_messages m WHERE m.conversation_id = i.conversation_id AND m.role = 'user'
		  AND NOT jsonb_exists(m.meta, 'system_post') AND NOT jsonb_exists(m.meta, 'schedule_id')
		  AND m.id > CASE WHEN i.source_id ~ '^msg:[0-9]+$' THEN substr(i.source_id, 5)::bigint ELSE 0 END)`
	// MilestonesDraftOpen is a project whose coordinator split milestones that wait for confirmation
	// (alias p = at_projects).
	MilestonesDraftOpen = `p.milestones_confirmed_at IS NULL
		AND EXISTS (SELECT 1 FROM at_milestones m WHERE m.project_id = p.id)`
	// ReminderAwaitsUser is an unarchived thread whose user reminder has fired (alias t = at_threads).
	ReminderAwaitsUser = `t.status <> 'archived' AND t.reminded_at IS NOT NULL`
	// LeadDownStateSQL holds for an employee status row (alias st) whose lead cannot run until the user looks.
	LeadDownStateSQL = `(st.state IN ('offline', 'broken') OR (st.state = 'queued' AND st.substate = 'no_runtime'))`
	// threadBusySQL holds for a running thread (alias t) making progress or waiting on work / a schedule.
	threadBusySQL = `(t.pr_state = 'merged'
		OR EXISTS (SELECT 1 FROM at_employees e JOIN at_employee_status st ON st.employee_id = e.id
		  WHERE e.thread_id = t.id AND e.active
		  AND st.state IN ('typing', 'reading', 'running', 'thinking', 'claiming', 'walking_to_board', 'returning'))
		OR EXISTS (SELECT 1 FROM at_tasks k WHERE k.thread_id = t.id AND k.status NOT IN ('done', 'failed', 'cancelled'))
		OR EXISTS (SELECT 1 FROM at_agent_runs r WHERE r.project_id = t.project_id AND r.thread_id = t.id
		  AND r.status IN ('queued', 'starting', 'running', 'interrupted'))
		OR EXISTS (SELECT 1 FROM at_merge_queue mq WHERE mq.thread_id = t.id AND mq.status IN ('queued', 'merging'))
		OR EXISTS (SELECT 1 FROM at_schedules sc WHERE sc.thread_id = t.id AND sc.target = 'lead' AND sc.status = 'active' AND sc.enabled))`
)

var (
	// FailedAwaitsUser is a failed thread the coordinator has not reopened or archived within
	// WaitingGrace (alias t = at_threads).
	FailedAwaitsUser = `t.status = 'failed'
		AND COALESCE(t.status_since, t.finished_at, t.updated_at) <= now() - ` + waitingGraceSQL
	// ThreadPhaseDone is a project's thread in the page's done group (core.PhaseOf): done, or failed and
	// still the coordinator's to handle, with no reminder that fired (alias t = at_threads). A session's
	// thread is also done between its turns (sessionStatusCol), which this leaves out.
	ThreadPhaseDone = `t.reminded_at IS NULL AND (t.status = 'done' OR t.status = 'failed' AND NOT (` + FailedAwaitsUser + `))`
	// LeadDownAwaitsUser is a thread whose lead has been offline, broken or without a capable node
	// for at least WaitingGrace while the thread needs it to move (alias t = at_threads, p = at_projects).
	LeadDownAwaitsUser = `EXISTS (SELECT 1 FROM at_employees e JOIN at_employee_status st ON st.employee_id = e.id
		  WHERE e.thread_id = t.id AND e.tier = 'lead' AND e.active AND ` + LeadDownStateSQL + `
		  AND st.since <= now() - ` + waitingGraceSQL + `)
		AND ((p.kind <> 'session' AND t.finish_nudged_at IS NOT NULL AND t.status IN ('running', 'waiting', 'review')
		  AND NOT (` + ReviewAwaitsUser + `)
		  AND NOT EXISTS (SELECT 1 FROM at_questions q WHERE q.thread_id = t.id AND ` + UserCardOpen + `)
		  AND NOT EXISTS (SELECT 1 FROM at_notification_items i WHERE i.thread_id = t.id AND ` + AIRequestOpen + `))
		OR (t.status = 'running' AND NOT ` + threadBusySQL + `))`
	// StalledAwaitsUser is a thread whose lead stayed stopped with the plan open after the platform
	// reminded both the lead and the coordinator (alias t = at_threads, p = at_projects).
	StalledAwaitsUser = `p.kind <> 'session' AND t.status = 'running' AND t.stalled_at IS NOT NULL AND t.finish_nudged_at IS NULL
		AND NOT ` + threadBusySQL + `
		AND EXISTS (SELECT 1 FROM at_main_tasks m WHERE m.thread_id = t.id AND m.status <> 'done')
		AND NOT EXISTS (SELECT 1 FROM at_agent_sessions s JOIN at_employees e ON e.id = s.employee_id
		  WHERE e.thread_id = t.id AND e.tier = 'lead' AND s.state IN ('active', 'turn_running') AND s.background_tasks > 0)
		AND EXISTS (SELECT 1 FROM at_messages m WHERE m.conversation_id = t.id AND m.role = 'leader')
		AND NOT EXISTS (SELECT 1 FROM at_employees e JOIN at_employee_status st ON st.employee_id = e.id
		  WHERE e.thread_id = t.id AND e.tier = 'lead' AND e.active
		  AND ((st.state = 'queued' AND st.substate <> 'no_runtime') OR st.state IN ('waiting', 'raising_hand')
		    OR (` + LeadDownStateSQL + ` AND st.since <= now() - ` + waitingGraceSQL + `)))`
	// ThreadWaitingCount counts the thread-state items (excluding cards and ai_requests) waiting on
	// the user in thread t of project p.
	ThreadWaitingCount = `((` + ReviewAwaitsUser + `)::int + (` + ReminderAwaitsUser + `)::int
		+ (` + FailedAwaitsUser + `)::int + (` + LeadDownAwaitsUser + `)::int + (` + StalledAwaitsUser + `)::int)`
	// projectWaitingExpr counts everything waiting on the user in project p.
	projectWaitingExpr = `((SELECT count(*) FROM at_questions q WHERE q.project_id = p.id AND ` + UserCardOpen + `)
		+ (SELECT count(*) FROM at_notification_items i WHERE i.project_id = p.id AND ` + AIRequestOpen + `)
		+ (` + MilestonesDraftOpen + `)::int
		+ COALESCE((SELECT sum(` + ThreadWaitingCount + `) FROM at_threads t WHERE t.project_id = p.id), 0))`
	// UserWaiting counts what waits on user $1 across their unarchived projects, muted ones
	// included: the inbox count (the sum of ProjectView.waiting) and the app badge.
	UserWaiting = `SELECT COALESCE(sum(` + projectWaitingExpr + `), 0)::int FROM at_projects p WHERE p.user_id = $1 AND NOT p.archived`
)

var projectCols = `p.id, p.user_id, p.name, p.description, p.context,
	COALESCE((SELECT json_agg(json_build_object('repo', r.repo, 'git_connection_id', r.git_connection_id, 'git_repo_id', r.git_repo_id, 'base_branch', r.base_branch)
	  ORDER BY r.position, r.created_at) FROM at_project_repos r WHERE r.project_id = p.id), '[]'::json) AS repos,
	p.created_at, p.updated_at, p.pinned, p.archived, p.sort_order, p.work_mode, p.auto_approve,
	p.delivery, p.office_layout, p.icon, p.coordinator_pick, p.lead_pick, p.auto_resume, p.workflows_enabled, p.workflows_disabled, p.kind,
	p.title_source, p.agent_runs_per_thread, p.goal, p.observer, p.digest, p.roles_disabled, p.seen_at,
	p.milestones_confirmed_at IS NOT NULL AS milestones_confirmed,
	(SELECT count(*) FROM at_milestones m WHERE m.project_id = p.id) AS milestones_total,
	(SELECT count(*) FROM at_milestones m WHERE m.project_id = p.id AND m.status = 'done') AS milestones_done,
	COALESCE((SELECT m.title FROM at_milestones m WHERE m.project_id = p.id AND m.status <> 'done'
	  ORDER BY m.status = 'doing' DESC, m.pos LIMIT 1), '') AS milestone_current,
	` + projectWaitingExpr + ` AS waiting,
	(SELECT count(*) FROM at_threads t WHERE t.project_id = p.id
	  AND t.status IN ('queued','running','waiting','review')) AS threads_active,
	` + sessionStatusCol

// sessionStatusCol is a session's (kind session) state for the sidebar, from its thread and its
// employee's (the lead's) state in at_employee_status: the same rule as the page (web phase.ts
// threadPhase with solo, core.PhaseOf). Open cards are counted in waiting (the sidebar shows the
// count). A running session is
//   - attention (等你处理) when the employee's node is offline, its session crashed, or no node can
//     run it (queued, no_runtime): nothing moves until the user looks;
//   - working (进行中) while the employee works (a turn runs, it is waking for a message, it uses a
//     tool…) or waits on others;
//   - queued (排队中) while its session waits for a free slot on a node;
//   - finished (已完成) otherwise: not in a turn and nothing for the user to answer, whether it
//     replied, the user stopped it or the round ended without a reply.
//
// A done thread is resolved (已解决, the user confirmed); other statuses are the thread's
// (queued, waiting, review, paused, failed). Empty for a project.
const sessionStatusCol = `CASE WHEN p.kind <> 'session' THEN '' ELSE COALESCE((SELECT CASE
	  WHEN t.status = 'done' THEN 'resolved'
	  WHEN t.status <> 'running' THEN t.status
	  WHEN st.state IN ('offline', 'broken') OR (st.state = 'queued' AND st.substate = 'no_runtime') THEN 'attention'
	  WHEN st.state IN ('typing', 'reading', 'running', 'thinking', 'claiming', 'walking_to_board', 'returning',
	    'waiting', 'raising_hand') THEN 'working'
	  WHEN EXISTS (SELECT 1 FROM at_agent_sessions s WHERE s.employee_id = e.id AND s.state <> 'closed' AND s.in_turn) THEN 'working'
	  WHEN st.state = 'queued' THEN 'queued'
	  ELSE 'finished' END
	FROM at_threads t
	LEFT JOIN at_employees e ON e.thread_id = t.id AND e.tier = 'lead'
	LEFT JOIN at_employee_status st ON st.employee_id = e.id
	WHERE t.project_id = p.id ORDER BY t.no LIMIT 1), '') END AS session_status`

func (s *Store) projects(ctx context.Context, userID string) *gorm.DB {
	return s.g(ctx).Table("at_projects p").Select(projectCols).Where("p.user_id = ?", userID)
}

// HasRepos reports whether the project works in at least one repository.
func (p Project) HasRepos() bool { return len(p.Repos) > 0 }

// projectOrder is the sidebar order: pinned first, then the user's manual order (#88); activity
// (updated_at) never moves a project.
const projectOrder = "p.pinned DESC, p.sort_order, p.created_at DESC, p.id"

// ListProjects returns the user's projects in projectOrder; q filters name/description.
func (s *Store) ListProjects(ctx context.Context, userID, q string) ([]Project, error) {
	out := []Project{}
	g := s.projects(ctx, userID)
	if q != "" {
		g = g.Where("p.name ILIKE '%' || ? || '%' OR p.description ILIKE '%' || ? || '%'", q, q)
	}
	err := g.Order(projectOrder).Find(&out).Error
	return out, err
}

// ErrProjectArchived is an archived project given to ReorderProjects (archived ones keep no order).
var ErrProjectArchived = msg.Err("已归档的项目不能调整顺序")

// ReorderProjects puts the user's projects ids in this order (a drag in one group of the
// sidebar): the sort_order values they hold now are handed out again in the new order, so
// projects outside the group keep their places. ErrNotFound when an id is not one of the
// user's projects; ErrProjectArchived when one is archived.
func (s *Store) ReorderProjects(ctx context.Context, userID string, ids []string) error {
	ids = dedupe(ids)
	return s.Tx(ctx, func(tx *Store) error {
		var rows []struct {
			ID        string
			SortOrder int64
			Archived  bool
		}
		err := tx.g(ctx).Table("at_projects").Select("id, sort_order, archived").
			Where("user_id = ? AND id = ANY(?)", userID, TextArray(ids)).
			Clauses(clause.Locking{Strength: "UPDATE"}).Find(&rows).Error
		if err != nil {
			return mapErr(err)
		}
		if len(rows) != len(ids) {
			return ErrNotFound
		}
		slots := make([]int64, len(rows))
		for i, r := range rows {
			if r.Archived {
				return ErrProjectArchived
			}
			slots[i] = r.SortOrder
		}
		slots = orderSlots(slots)
		for i, id := range ids {
			if err := tx.g(ctx).Table("at_projects").Where("id = ?", id).Update("sort_order", slots[i]).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// orderSlots sorts the slots and makes them distinct (projects created at the same moment may
// share one), so the new order is total.
func orderSlots(slots []int64) []int64 {
	slices.Sort(slots)
	for i := 1; i < len(slots); i++ {
		slots[i] = max(slots[i], slots[i-1]+1)
	}
	return slots
}

// ProjectOf loads one of the user's projects.
func (s *Store) ProjectOf(ctx context.Context, userID, id string) (Project, error) {
	var p Project
	err := s.projects(ctx, userID).Where("p.id = ?", id).Take(&p).Error
	return p, mapErr(err)
}

// CreateProject inserts a project with the servers its role templates tick (ApplyRoleServers);
// ErrConflict when the name is taken.
func (s *Store) CreateProject(ctx context.Context, userID string, n NewProject) (Project, error) {
	delivery := n.Delivery
	if len(delivery) == 0 {
		delivery = json.RawMessage(`{}`)
	}
	id := NewHexID()
	err := s.Tx(ctx, func(tx *Store) error {
		err := tx.g(ctx).Table("at_projects").Create(map[string]any{"id": id, "user_id": userID, "name": n.Name,
			"description": n.Description, "context": n.Context, "work_mode": n.WorkMode, "auto_approve": n.AutoApprove,
			"delivery": delivery, "coordinator_pick": n.CoordinatorPick, "lead_pick": n.LeadPick,
			"goal": n.Goal, "observer": projectKind(n.Kind) == KindProject, // on for new projects; existing ones kept it off (01010)
			"kind": projectKind(n.Kind), "title_source": titleSource(n.TitleSource),
			"sort_order": gorm.Expr("(SELECT COALESCE(MIN(sort_order), 1) - 1 FROM at_projects WHERE user_id = ?)", userID)}).Error
		if err != nil {
			return err
		}
		if err := tx.writeRepos(ctx, id, n.Repos); err != nil {
			return err
		}
		if err := tx.adoptAttachments(ctx, userID, id, n.Attachments, n.AttachmentTTL); err != nil {
			return err
		}
		_, err = tx.ApplyRoleServers(ctx, userID, id)
		return err
	})
	if err != nil {
		if errors.Is(err, ErrAttachmentExpired) || errors.Is(err, ErrAttachmentUnknown) {
			return Project{}, err
		}
		return Project{}, mapErr(err)
	}
	return s.ProjectOf(ctx, userID, id)
}

var (
	// ErrAttachmentExpired is an attachment given to a new project whose retention ran out.
	ErrAttachmentExpired = msg.Err("附件已过期（超过保留期没有使用，文件已删除），请重新上传")
	// ErrAttachmentUnknown is an id given to a new project that is not one of the user's
	// attachments uploaded without a project, finished (ready) and not yet in a project.
	ErrAttachmentUnknown = msg.Err("附件不存在、还没传完或已经用过了")
)

// adoptAttachments moves the user's attachments uploaded without a project into project id
// (their keys stay under users/<uid>/) and restarts their retention (a use). Every id must be
// ready, unexpired and still without a project.
func (s *Store) adoptAttachments(ctx context.Context, userID, id string, ids []string, ttl time.Duration) error {
	if len(ids) == 0 {
		return nil
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	var moved []string
	if err := s.g(ctx).Raw(`UPDATE at_attachments SET project_id = ?,
		expires_at = GREATEST(expires_at, now() + make_interval(secs => ?))
		WHERE id IN ? AND user_id = ? AND project_id IS NULL AND state = 'ready' AND expires_at > now()
		RETURNING id`, id, ttl.Seconds(), ids, userID).Scan(&moved).Error; err != nil {
		return err
	}
	if len(moved) == len(dedupe(ids)) {
		return nil
	}
	var expired int64
	if err := s.g(ctx).Table("at_attachments").Where("id IN ? AND user_id = ? AND project_id IS NULL", ids, userID).
		Where("state = 'expired' OR (state = 'ready' AND expires_at <= now())").Count(&expired).Error; err != nil {
		return err
	}
	if expired > 0 {
		return ErrAttachmentExpired
	}
	return ErrAttachmentUnknown
}

func dedupe(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := ids[:0:0]
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// SetProjectRepos replaces a project's repositories (order = position).
func (s *Store) SetProjectRepos(ctx context.Context, userID, id string, repos []ProjectRepo) (Project, error) {
	err := s.Tx(ctx, func(tx *Store) error {
		if err := tx.moveThreadBases(ctx, id, repos); err != nil { // thread rows lock before the project's
			return err
		}
		res := tx.g(ctx).Table("at_projects").Where("id = ? AND user_id = ?", id, userID).Update("updated_at", gorm.Expr("now()"))
		if err := Changed(res); err != nil {
			return err
		}
		if err := tx.g(ctx).Where("project_id = ?", id).Delete(&projectRepoRow{}).Error; err != nil {
			return err
		}
		return tx.writeRepos(ctx, id, repos)
	})
	if err != nil {
		return Project{}, mapErr(err)
	}
	return s.ProjectOf(ctx, userID, id)
}

// moveThreadBases gives the project's threads that follow a repository's old base branch and have
// no branch of their own there yet the new one in repos.
func (s *Store) moveThreadBases(ctx context.Context, projectID string, repos []ProjectRepo) error {
	names, bases := make([]string, len(repos)), make([]string, len(repos))
	for i, r := range repos {
		names[i], bases[i] = r.Repo, r.BaseBranch
	}
	_, err := Exec(ctx, s.db, `WITH stale AS (
			SELECT tr.thread_id, tr.repo, n.base FROM at_thread_repos tr
			JOIN at_threads t ON t.id = tr.thread_id AND t.project_id = $1
			JOIN at_project_repos p ON p.project_id = $1 AND lower(p.repo) = lower(tr.repo) AND p.base_branch = tr.base_branch
			JOIN unnest($2::text[], $3::text[]) AS n(repo, base) ON lower(n.repo) = lower(tr.repo)
			WHERE NOT tr.branch_created AND tr.base_branch <> '' AND n.base NOT IN ('', tr.base_branch)
			ORDER BY tr.thread_id, tr.repo FOR NO KEY UPDATE OF tr)
		UPDATE at_thread_repos tr SET base_branch = stale.base, updated_at = now() FROM stale
		WHERE tr.thread_id = stale.thread_id AND tr.repo = stale.repo`, projectID, names, bases)
	return err
}

// projectRepoRow is a row of at_project_repos.
type projectRepoRow struct {
	ProjectID       string
	Repo            string
	GitConnectionID *string
	GitRepoID       *string
	BaseBranch      string
	Position        int
}

func (projectRepoRow) TableName() string { return "at_project_repos" }

func (s *Store) writeRepos(ctx context.Context, projectID string, repos []ProjectRepo) error {
	if len(repos) == 0 {
		return nil
	}
	rows := make([]projectRepoRow, len(repos))
	for i, r := range repos {
		rows[i] = projectRepoRow{ProjectID: projectID, Repo: r.Repo, GitConnectionID: r.GitConnectionID, GitRepoID: r.GitRepoID, BaseBranch: r.BaseBranch, Position: i}
	}
	return s.g(ctx).Create(&rows).Error
}

// SetProjectRepoBase records a repository's base branch when it has none yet (the control plane
// filling in repositories bound before base branches were stored); it reports whether it wrote.
func SetProjectRepoBase(ctx context.Context, db *gorm.DB, projectID, repo, base string) (bool, error) {
	res := db.WithContext(ctx).Table("at_project_repos").
		Where("project_id = ? AND repo = ? AND base_branch = ''", projectID, repo).Update("base_branch", base)
	return res.RowsAffected > 0, res.Error
}

// observerSince restarts observer_since when the observer is switched on or the project gets the goal it
// had none of (1: observer, 2: goal, as they will be; the columns are still the old ones).
const observerSince = `CASE WHEN (NOT observer AND ?) OR (btrim(goal) = '' AND btrim(?) <> '') THEN now() ELSE observer_since END`

// UpdateProject applies changes and bumps updated_at.
func (s *Store) UpdateProject(ctx context.Context, userID, id string, changes []Change) (Project, error) {
	set := changeMap(changes)
	set["updated_at"] = gorm.Expr("now()")
	on, _ := set["observer"].(bool)
	goal, _ := set["goal"].(string)
	set["observer_since"] = gorm.Expr(observerSince, on, goal)
	if err := Changed(s.g(ctx).Table("at_projects").Where("id = ? AND user_id = ?", id, userID).Updates(set)); err != nil {
		return Project{}, err
	}
	return s.ProjectOf(ctx, userID, id)
}

// DeleteProject removes a project and (by cascade) its conversations, threads and memory; its
// objects in the object store (attachments, shared files) are queued for deletion in the same
// transaction (#58, blobgc).
func (s *Store) DeleteProject(ctx context.Context, userID, id string) error {
	return s.Tx(ctx, func(tx *Store) error {
		// Queued first: the attachments under users/ (uploaded before the project existed) are
		// found through their rows, which the cascade removes.
		if err := dropProjectData(ctx, tx, []string{id}); err != nil {
			return err
		}
		return Changed(tx.g(ctx).Where("id = ? AND user_id = ?", id, userID).Delete(&Project{}))
	})
}

// dropProjectData removes what the cascade from at_projects does not reach: the objects (queued,
// queueProjectObjects), the event logs, partitioned tables without a foreign key, and the browser
// profiles (queued too, for browserhub).
func dropProjectData(ctx context.Context, tx *Store, ids []string) error {
	if err := queueProjectObjects(ctx, tx, ids); err != nil {
		return err
	}
	if _, err := Exec(ctx, tx.db, `INSERT INTO at_browser_left_profiles (project_id)
		SELECT DISTINCT project_id FROM at_browsers WHERE project_id = ANY($1) AND kind = 'project' ON CONFLICT DO NOTHING`, ids); err != nil {
		return err
	}
	for _, table := range []string{"at_events", "at_status_events"} {
		if _, err := Exec(ctx, tx.db, `DELETE FROM `+table+` WHERE project_id = ANY($1)`, ids); err != nil {
			return err
		}
	}
	return nil
}

// queueProjectObjects queues the object-store prefix of each project for deletion (the
// at_blob_deletions row blobgc.EnqueuePrefix writes; store cannot import blobgc), and the
// objects of its attachments kept outside it (users/<uid>/attachments/…, uploaded before the
// project existed). Call it before the rows go.
func queueProjectObjects(ctx context.Context, tx *Store, ids []string) error {
	for _, id := range ids {
		if _, err := Exec(ctx, tx.db, `INSERT INTO at_blob_deletions (key, prefix) VALUES ($1, true)
			ON CONFLICT (key) DO UPDATE SET prefix = true`, blobstore.ProjectPrefix(id)); err != nil {
			return err
		}
		if _, err := Exec(ctx, tx.db, `INSERT INTO at_blob_deletions (key) SELECT storage_key FROM at_attachments
			WHERE project_id = $1 AND storage_key LIKE 'users/%' ON CONFLICT (key) DO NOTHING`, id); err != nil {
			return err
		}
	}
	return nil
}

// ProjectIDsUsingLayout lists projects whose office uses layoutID ("" matches the global default).
func (s *Store) ProjectIDsUsingLayout(ctx context.Context, layoutID string, isDefault bool) ([]string, error) {
	out := []string{}
	err := s.g(ctx).Model(&Project{}).Where("office_layout = ? OR (? AND office_layout = '')", layoutID, isDefault).
		Pluck("id", &out).Error
	return out, err
}
