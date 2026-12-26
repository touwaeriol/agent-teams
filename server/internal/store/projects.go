package store

import (
	"github.com/touwaeriol/agent-teams/server/internal/blobstore"
	"github.com/touwaeriol/agent-teams/server/internal/msg"

	"context"
	"encoding/json"
	"errors"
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
	MergePolicy  string // pr | auto | manual (architecture.md §8.4)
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
	MergePolicy                string // '' = pr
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

// mergePolicy is the policy a new project stores: pr unless one was chosen.
func mergePolicy(p string) string {
	if p == "" {
		return "pr"
	}
	return p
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

// What waits on the user in a project: the sidebar badge (ProjectView.waiting) and GET
// /api/projects/{pid}/waiting count the same things, with these conditions.
const (
	// UserCardOpen is an open card addressed to the user (alias q = at_questions).
	UserCardOpen = `q.status = 'open' AND q.audience = 'user'`
	// ReviewAwaitsUser is a thread in review that waits on the user (alias t = at_threads, p =
	// its at_projects row): an acceptance under merge_policy manual, or a merge that failed
	// (core.AwaitsUser).
	ReviewAwaitsUser = `t.status = 'review' AND (p.merge_policy = 'manual' OR t.merge_error IS NOT NULL)`
	// UserWaiting counts what waits on user $1 across their unarchived projects, muted ones
	// included: the inbox count (web inboxBadge, the sum of ProjectView.waiting) and the app badge.
	UserWaiting = `SELECT (SELECT count(*) FROM at_questions q JOIN at_projects p ON p.id = q.project_id
		WHERE p.user_id = $1 AND NOT p.archived AND ` + UserCardOpen + `)
	  + (SELECT count(*) FROM at_threads t JOIN at_projects p ON p.id = t.project_id
		WHERE p.user_id = $1 AND NOT p.archived AND ` + ReviewAwaitsUser + `)`
)

const projectCols = `p.id, p.user_id, p.name, p.description, p.context,
	COALESCE((SELECT json_agg(json_build_object('repo', r.repo, 'git_connection_id', r.git_connection_id, 'git_repo_id', r.git_repo_id, 'base_branch', r.base_branch)
	  ORDER BY r.position, r.created_at) FROM at_project_repos r WHERE r.project_id = p.id), '[]'::json) AS repos,
	p.created_at, p.updated_at, p.pinned, p.archived, p.sort_order, p.work_mode, p.auto_approve, p.merge_policy,
	p.delivery, p.office_layout, p.icon, p.coordinator_pick, p.lead_pick, p.auto_resume, p.workflows_enabled, p.workflows_disabled, p.kind,
	p.title_source, p.agent_runs_per_thread, p.goal, p.observer, p.digest, p.roles_disabled, p.seen_at,
	p.milestones_confirmed_at IS NOT NULL AS milestones_confirmed,
	(SELECT count(*) FROM at_milestones m WHERE m.project_id = p.id) AS milestones_total,
	(SELECT count(*) FROM at_milestones m WHERE m.project_id = p.id AND m.status = 'done') AS milestones_done,
	COALESCE((SELECT m.title FROM at_milestones m WHERE m.project_id = p.id AND m.status <> 'done'
	  ORDER BY m.status = 'doing' DESC, m.pos LIMIT 1), '') AS milestone_current,
	(SELECT count(*) FROM at_questions q WHERE q.project_id = p.id AND ` + UserCardOpen + `)
	  + (SELECT count(*) FROM at_threads t WHERE t.project_id = p.id AND ` + ReviewAwaitsUser + `) AS waiting,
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
			"merge_policy": mergePolicy(n.MergePolicy), "delivery": delivery,
			"coordinator_pick": n.CoordinatorPick, "lead_pick": n.LeadPick,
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

// UpdateProject applies changes and bumps updated_at.
func (s *Store) UpdateProject(ctx context.Context, userID, id string, changes []Change) (Project, error) {
	set := changeMap(changes)
	set["updated_at"] = gorm.Expr("now()")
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
// queueProjectObjects) and the event logs, partitioned tables without a foreign key.
func dropProjectData(ctx context.Context, tx *Store, ids []string) error {
	if err := queueProjectObjects(ctx, tx, ids); err != nil {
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
