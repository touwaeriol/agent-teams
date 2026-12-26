package core

// The per-thread ThreadView implementation before ThreadViewsOf (#75), kept verbatim as the
// reference the batch must match.

import (
	"context"
	"database/sql"
	"path"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

const legacyBriefSelect = `SELECT e.id, e.name, e.tier, e.role, COALESCE(e.spec->>'title', ''), e.runtime, e.agent_id, e.model, e.pin_agent,
	jsonb_strip_nulls(jsonb_build_object('agents', e.spec->'agents', 'runtime', e.spec->'runtime', 'runtimes', e.spec->'runtimes',
		'models', e.spec->'models', 'model', e.spec->'model', 'solo', e.spec->'solo')),
	pj.coordinator_pick, t.no,
	COALESCE((e.spec->>'sort')::int, 0), e.instance_no,
	n.id, n.name, e.look, st.state, st.substate, st.bubble, st.bubble_kind, st.task_id, st.task_kind, st.since, st.seq,
	COALESCE(cur.thread_id <> $1::text, false), (e.thread_id IS NULL AND e.tier = 'member')
	FROM at_employees e JOIN at_projects pj ON pj.id = e.project_id LEFT JOIN at_threads o ON o.id = e.thread_id
	LEFT JOIN LATERAL (SELECT x.thread_id FROM at_tasks x JOIN at_threads xt ON xt.id = x.thread_id
		WHERE e.thread_id IS NULL AND e.tier = 'member' AND xt.project_id = e.project_id AND x.claimed_by = e.name
		AND x.status IN ('claimed','running') AND xt.status NOT IN ('done','failed','archived') AND ` + staffOwned + `
		ORDER BY x.claimed_at DESC LIMIT 1) cur ON true
	LEFT JOIN at_threads t ON t.id = COALESCE(e.thread_id, cur.thread_id, e.current_thread_id)
	LEFT JOIN at_nodes n ON n.id = e.node_id LEFT JOIN at_employee_status st ON st.employee_id = e.id`

func legacyThreadCountsOf(ctx context.Context, q DB, t Thread) (ThreadCounts, error) {
	var c ThreadCounts
	var threadWaits int
	err := store.QueryRow(ctx, q, `SELECT
		(SELECT count(*) FROM at_questions q WHERE q.thread_id = $1 AND `+store.UserCardOpen+` AND q.kind = 'question'),
		(SELECT count(*) FROM at_questions q WHERE q.thread_id = $1 AND `+store.UserCardOpen+` AND q.kind = 'approval'),
		(SELECT count(*) FROM at_tasks WHERE thread_id = $1 AND status <> 'cancelled'),
		(SELECT count(*) FROM at_tasks WHERE thread_id = $1 AND status = 'done'),
		(SELECT count(*) FROM at_tasks WHERE thread_id = $1 AND status NOT IN ('done', 'failed', 'cancelled')),
		(SELECT count(*) FROM at_main_tasks WHERE thread_id = $1),
		(SELECT count(*) FROM at_main_tasks WHERE thread_id = $1 AND status = 'done'),
		(SELECT count(*) FROM at_deliverables d WHERE d.thread_id = $1 AND `+notImageDeliverable+`),
		(SELECT merge_policy FROM at_projects WHERE id = $2),
		(SELECT count(*) FROM at_notification_items i WHERE i.thread_id = $1 AND `+store.AIRequestOpen+`),
		COALESCE((SELECT `+store.ThreadWaitingCount+` FROM at_threads t JOIN at_projects p ON p.id = t.project_id WHERE t.id = $1), 0)`, t.ID, t.ProjectID).
		Scan(&c.QuestionsOpen, &c.ApprovalsOpen, &c.TasksTotal, &c.TasksDone, &c.TasksOpen, &c.MainTotal, &c.MainDone, &c.Deliverables, &c.MergePolicy, &c.AIRequests, &threadWaits)
	c.Waiting = c.QuestionsOpen + c.ApprovalsOpen + c.AIRequests + threadWaits
	return c, err
}

func legacyMainTaskViews(ctx context.Context, q DB, threadID string) ([]MainTaskView, error) {
	return find[MainTaskView](q.Gorm(ctx).Table("at_main_tasks m").Select(`m.id, m.pos, m.title, m.status, m.auto_done,
		(SELECT count(*) FROM at_tasks t WHERE t.thread_id = m.thread_id AND t.main_task_id = m.id
		  AND t.status <> 'cancelled') AS tasks_total,
		(SELECT count(*) FROM at_tasks t WHERE t.thread_id = m.thread_id AND t.main_task_id = m.id
		  AND t.status = 'done') AS tasks_done`).Where("m.thread_id = ?", threadID).Order("m.pos"))
}

func (s *Store) legacyThreadViewOf(ctx context.Context, q DB, t Thread) (ThreadView, error) {
	v := ThreadView{ID: t.ID, ProjectID: t.ProjectID, No: t.No, Title: t.Title, Brief: t.Brief, Status: t.Status,
		PauseReason: t.PauseReason, Branch: t.Branch, BaseBranch: t.BaseBranch, PRNumber: t.PRNumber, PRURL: t.PRURL,
		PRState: t.PRState, MergeError: t.MergeError, Summary: t.Summary, AutoApprove: t.AutoApprove, OpenedBy: t.OpenedBy,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, StartedAt: t.StartedAt, FinishedAt: t.FinishedAt,
		PinnedAt: t.PinnedAt, RemindAt: t.RemindAt, RemindedAt: t.RemindedAt}
	var err error
	if v.ParentNo, err = ThreadNoOf(ctx, q, t.ParentID); err != nil {
		return v, err
	}
	if v.Members, err = s.legacyEmployeeBriefs(ctx, q, t.ProjectID, &t.ID); err != nil {
		return v, err
	}
	if v.MainTasks, err = legacyMainTaskViews(ctx, q, t.ID); err != nil {
		return v, err
	}
	if v.Counts, err = legacyThreadCountsOf(ctx, q, t); err != nil {
		return v, err
	}
	v.Delivery = DeliveryOfThread(t, v.Counts.MergePolicy)
	v.MergePolicy = legacyPolicy(v.Delivery, v.Counts.MergePolicy)
	if v.Repos, err = ThreadRepoViews(ctx, q, t.ID); err != nil {
		return v, err
	}
	if v.LeadLast, err = legacyLeadLast(ctx, q, t.ID); err != nil {
		return v, err
	}
	if v.CostUSDEst, err = legacyThreadCost(ctx, q, t.ID); err != nil {
		return v, err
	}
	if err = legacyThreadActivity(ctx, q, t, &v); err != nil {
		return v, err
	}
	if v.Dispatch, err = legacyDispatchOf(ctx, q, t); err != nil {
		return v, err
	}
	if v.Solo = t.Solo(); v.Solo {
		if v.Session, err = legacyThreadSession(ctx, q, v.Members); err != nil {
			return v, err
		}
	}
	if v.QueuePosition, err = legacyQueuePosition(ctx, q, t); err != nil {
		return v, err
	}
	// The redesign's fields (#175) come from the row and from the view above.
	base := baseView(t)
	v.Goal, v.StatusSince, v.MilestoneID, v.Flows = base.Goal, base.StatusSince, base.MilestoneID, base.Flows
	v.Phase = PhaseOf(v)
	return v, nil
}

func legacyThreadSession(ctx context.Context, q DB, members []EmployeeBrief) (*ThreadSession, error) {
	for _, m := range members {
		if m.Tier != "lead" {
			continue
		}
		s, err := LatestSession(ctx, q, m.ID)
		if err == ErrNotFound {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		cwd, err := legacyNodePath(ctx, q, s.NodeID, s.Cwd)
		if err != nil {
			return nil, err
		}
		return &ThreadSession{NodeID: s.NodeID, Runtime: s.Runtime, AgentID: m.AgentID, State: s.State, Cwd: cwd,
			ContextUsed: s.ContextUsed, ContextMax: s.ContextMax}, nil
	}
	return nil, nil
}

func legacyNodePath(ctx context.Context, q DB, nodeID *string, rel string) (string, error) {
	if nodeID == nil || rel == "" || strings.HasPrefix(rel, "/") {
		return rel, nil
	}
	var roots []string
	err := q.Gorm(ctx).Table("at_nodes").Where("id = ?", *nodeID).Pluck("COALESCE(last_hello->>'root', '')", &roots).Error
	if err != nil || len(roots) == 0 || !strings.HasPrefix(roots[0], "/") {
		return rel, err
	}
	return path.Join(roots[0], rel), nil
}

func legacyDispatchOf(ctx context.Context, q DB, t Thread) (*ThreadDispatch, error) {
	if strings.TrimSpace(t.Brief) == "" || t.ForwardedBrief || t.Solo() {
		return nil, nil
	}
	d := &ThreadDispatch{OpenedBy: t.OpenedBy, At: t.CreatedAt}
	m, err := SourceMessage(ctx, q, t)
	if err != nil || m == nil {
		return d, err
	}
	atts := AttachmentsOf(*m)
	if atts == nil {
		atts = []AttachmentRef{}
	}
	// The page shows expired ones without probing each card (#58).
	if len(atts) > 0 {
		if err := MarkExpiredRefs(ctx, q, atts); err != nil {
			return nil, err
		}
	}
	d.Source = &DispatchSource{MessageID: m.ID, Content: m.Content, Attachments: atts, CreatedAt: m.CreatedAt}
	return d, nil
}

func legacyLeadLast(ctx context.Context, q DB, threadID string) (*LeadLast, error) {
	l, err := take[LeadLast](q.Gorm(ctx).Table("at_messages").Select("content AS text, created_at AS at").
		Where("conversation_id = ? AND role = 'leader'", threadID).Order("id DESC"))
	if err == ErrNotFound {
		return nil, nil
	}
	return &l, err
}

func legacyThreadActivity(ctx context.Context, q DB, t Thread, v *ThreadView) error {
	v.LastActivityAt = t.UpdatedAt
	ds, err := Deliverables(ctx, q, t.ProjectID, DeliverableFilter{ThreadID: t.ID, Limit: 1, NoImages: true})
	if err != nil {
		return err
	}
	if len(ds) == 1 {
		d, no := ds[0], t.No
		v.LatestDeliverable = &DeliverableView{ID: d.ID, ProjectID: d.ProjectID, ThreadNo: &no, Kind: d.Kind, Title: d.Title,
			URL: d.URL, Detail: d.Detail, PublishedBy: d.PublishedBy, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt}
		if d.UpdatedAt.After(v.LastActivityAt) {
			v.LastActivityAt = d.UpdatedAt
		}
	}
	var last *time.Time
	if err := q.Gorm(ctx).Table("at_messages").Select("max(created_at)").Where("conversation_id = ?", t.ID).Row().Scan(&last); err != nil {
		return err
	}
	if last != nil && last.After(v.LastActivityAt) {
		v.LastActivityAt = *last
	}
	return nil
}

func legacyThreadCost(ctx context.Context, q DB, threadID string) (*float64, error) {
	var cost *float64
	err := q.Gorm(ctx).Table("at_usage").Select("sum(cost_usd)::float8").Where("thread_id = ?", threadID).Row().Scan(&cost)
	return cost, err
}

func legacyQueuePosition(ctx context.Context, q DB, t Thread) (*int, error) {
	if t.Status != "queued" {
		return nil, nil
	}
	n, err := count(threads(ctx, q).Where("user_id = ? AND status = 'queued' AND (created_at, no) < (?, ?)",
		t.UserID, t.CreatedAt, t.No))
	return &n, err
}

func (s *Store) legacyEmployeeBriefs(ctx context.Context, q DB, projectID string, threadID *string) ([]EmployeeBrief, error) {
	ids, err := legacyParticipantIDs(ctx, q, threadID)
	if err != nil {
		return nil, err
	}
	rows, err := store.Query(ctx, q, legacyBriefSelect+`
		WHERE e.project_id = $2 AND e.active AND ($1::text IS NULL OR e.id = ANY($3))
		AND ($1::text IS NOT NULL OR o.id IS NULL OR o.status NOT IN ('done','failed','archived'))
		ORDER BY (e.thread_id IS NULL AND e.tier = 'member'), o.no NULLS FIRST, CASE e.tier WHEN 'coordinator' THEN 0 WHEN 'lead' THEN 1 ELSE 2 END, e.role, e.instance_no`,
		threadID, projectID, ids)
	return collect(rows, err, s.scanBrief)
}

func legacyParticipantIDs(ctx context.Context, q DB, threadID *string) ([]string, error) {
	ids := []string{}
	if threadID == nil {
		return ids, nil
	}
	ps, err := legacyThreadParticipants(ctx, q, *threadID)
	for _, e := range ps {
		ids = append(ids, e.ID)
	}
	return ids, err
}

func legacyThreadParticipants(ctx context.Context, q DB, threadID string) ([]Employee, error) {
	return find[Employee](employees(ctx, q).Where(`active AND (thread_id = @t OR (thread_id IS NULL AND tier = 'member'
		AND project_id = (SELECT project_id FROM at_threads WHERE id = @t)
		AND NOT EXISTS (SELECT 1 FROM at_employees l WHERE l.thread_id = @t AND l.name = at_employees.name)
		AND (current_thread_id = @t
			OR EXISTS (SELECT 1 FROM at_tasks x WHERE x.thread_id = @t AND x.claimed_by = at_employees.name)
			OR EXISTS (SELECT 1 FROM at_agent_sessions a WHERE a.employee_id = at_employees.id AND a.thread_id = @t))))`,
		sql.Named("t", threadID)).Order(participantOrder))
}
