package orchapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/httpapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// maxReplay is the longest replay window per request (api.md §3.11).
const maxReplay = 6 * time.Hour

// BoardCounts are task counts of one thread by status.
type BoardCounts map[string]int

// The office board lists at most queueCardsPerThread pending tasks of each thread (a long
// backlog of one thread never hides another's) and maxQueueCards in all.
const (
	queueCardsPerThread = 12
	maxQueueCards       = 120
)

// Board is the task board part of the office.
type Board struct {
	Claimable int                    `json:"claimable" doc:"Pending tasks members can claim now: dependencies done, in running, waiting and review threads"`
	Waiting   int                    `json:"waiting" doc:"Pending tasks of those threads still waiting for a dependency"`
	ByThread  map[string]BoardCounts `json:"by_thread" doc:"By thread number"`
	Pool      map[string]PoolCounts  `json:"pool" doc:"By thread number, threads members claim from only"`
	Queue     []QueueCard            `json:"queue" doc:"The project queue: pending tasks of running, waiting and review threads, by thread, then in claim order (priority, then readiness); at most 12 per thread and 120 in all"`
}

// PoolCounts splits one thread's pending tasks by readiness.
type PoolCounts struct {
	Claimable int `json:"claimable"`
	Waiting   int `json:"waiting"`
}

// Upstream is an unfinished dependency of a locked card and where it stands.
type Upstream struct {
	ID    string `json:"id"`
	State string `json:"state" enum:"pending,running,reviewing,deciding,awaiting_merge,merging,merge_failed,blocked,failed,cancelled,missing" doc:"reviewing / deciding: a gate is open; awaiting_merge: gates passed, not queued for merging yet; merge_failed: blocked by a merge conflict or failed CI; missing: no such task"`
}

// upstreamState names where a dependency stands from its status (claimed counts as running),
// whether a review or decision gate is open on it and whether its last merge failed.
func upstreamState(status string, gateOpen, mergeFailed bool) string {
	switch {
	case status == "":
		return "missing"
	case status == "claimed":
		return "running"
	case status == "review" && gateOpen:
		return "reviewing"
	case status == "review":
		return "awaiting_merge"
	case status == "decision":
		return "deciding"
	case status == "blocked" && mergeFailed:
		return "merge_failed"
	}
	return status
}

// QueueCard is one pending task on the office board (shared-members.md §9).
type QueueCard struct {
	ThreadNo    int        `json:"thread_no"`
	ID          string     `json:"id"`
	Role        string     `json:"role"`
	Assignee    string     `json:"assignee" doc:"Named active member, or empty when anyone of the role may claim it (a role name or a retired member)"`
	Locked      bool       `json:"locked" doc:"Some dependency is not done yet"`
	ReservedFor string     `json:"reserved_for" doc:"Rework kept for this member until the reservation runs out (empty: none or expired)"`
	Upstream    []Upstream `json:"upstream,omitempty" doc:"A locked card's unfinished dependencies, in depends_on order"`
}

// OfficeSnapshot is GET /api/projects/{pid}/office.
type OfficeSnapshot struct {
	LayoutID      string                      `json:"layout_id"`
	LayoutVersion string                      `json:"layout_version"`
	Threads       []core.ThreadView           `json:"threads"`
	Employees     []core.EmployeeBrief        `json:"employees"`
	Board         Board                       `json:"board"`
	Nodes         []NodeBrief                 `json:"nodes"`
	MergeQueue    []core.MergeEntryView       `json:"merge_queue"`
	CI            map[string][]core.CheckView `json:"ci" doc:"By thread number"`
	Runs          []core.OfficeRun            `json:"runs" doc:"Sub-agent runs not in a final state (desk tags)"`
	LastEventID   int64                       `json:"last_event_id"`
}

type officeOutput struct{ Body OfficeSnapshot }

type replayInput struct {
	PID    string    `path:"pid" maxLength:"64"`
	From   time.Time `query:"from" required:"true"`
	To     time.Time `query:"to" required:"true"`
	Thread int       `query:"thread" minimum:"0"`
}

// ReplayEvent is one event of the replay window.
type ReplayEvent struct {
	ID   int64     `json:"id"`
	At   time.Time `json:"at"`
	Type string    `json:"type"`
	Data any       `json:"data"`
}

// Replay is a snapshot at from plus the events until to.
type Replay struct {
	Snapshot OfficeSnapshot `json:"snapshot"`
	Events   []ReplayEvent  `json:"events"`
}

type replayOutput struct{ Body Replay }

type employeeInput struct {
	ID string `path:"id" maxLength:"64"`
}

// SessionBrief is the employee's session in the card.
type SessionBrief struct {
	State string        `json:"state"`
	Node  *core.NodeRef `json:"node"`
}

// EmployeeCard is the office popup of one employee.
type EmployeeCard struct {
	core.EmployeeBrief
	CurrentTask    *core.TaskView  `json:"current_task"`
	RecentActivity []core.Activity `json:"recent_activity"`
	Session        *SessionBrief   `json:"session"`
}

type employeeOutput struct{ Body EmployeeCard }

func (a *API) registerOffice(api huma.API) {
	huma.Register(api, op("project-office", "GET", "/api/projects/{pid}/office", "office",
		summary("First paint of the office; continue with the event stream from last_event_id")), a.officeSnapshot)
	huma.Register(api, op("project-office-replay", "GET", "/api/projects/{pid}/office/replay", "office"), a.officeReplay)
	huma.Register(api, op("get-employee", "GET", "/api/employees/{id}", "office"), a.employeeCard)
}

func (a *API) officeSnapshot(ctx context.Context, in *pidInput) (*officeOutput, error) {
	_, p, err := a.project(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	var snap OfficeSnapshot
	err = store.InTx(ctx, a.e.Core.Pool, func(tx store.DB) error {
		var err error
		snap, err = a.snapshot(ctx, tx, p)
		return err
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return &officeOutput{Body: snap}, err
}

// snapshot reads everything in one REPEATABLE READ transaction so it matches last_event_id.
func (a *API) snapshot(ctx context.Context, q core.DB, p store.Project) (OfficeSnapshot, error) {
	s := OfficeSnapshot{CI: map[string][]core.CheckView{}, MergeQueue: []core.MergeEntryView{}}
	var err error
	if s.LastEventID, err = core.ProjectSeq(ctx, q, p.ID); err != nil {
		return s, err
	}
	s.LayoutID, s.LayoutVersion = a.layoutOf(ctx, p)
	threads, err := core.Threads(ctx, q, p.ID, []string{"queued", "running", "waiting", "review", "paused"})
	if err != nil {
		return s, err
	}
	if s.Threads, err = a.threadsIn(ctx, q, threads); err != nil {
		return s, err
	}
	if s.Employees, err = a.e.Core.EmployeeBriefs(ctx, q, p.ID, nil); err != nil {
		return s, err
	}
	if s.Board, err = board(ctx, q, p.ID); err != nil {
		return s, err
	}
	if err := a.queuesAndChecks(ctx, q, threads, &s); err != nil {
		return s, err
	}
	if s.Runs, err = core.OfficeRuns(ctx, q, p.ID); err != nil {
		return s, err
	}
	s.Nodes, err = a.nodeBriefs(ctx, p.UserID)
	return s, err
}

func (a *API) threadsIn(ctx context.Context, q core.DB, threads []core.Thread) ([]core.ThreadView, error) {
	return a.e.Core.ThreadViewsOf(ctx, q, threads)
}

func (a *API) queuesAndChecks(ctx context.Context, q core.DB, threads []core.Thread, s *OfficeSnapshot) error {
	for _, t := range threads {
		entries, err := core.MergeQueue(ctx, q, t.ID, true)
		if err != nil {
			return err
		}
		for _, m := range entries {
			s.MergeQueue = append(s.MergeQueue, core.MergeViewOf(m, t.No))
		}
		_, checks, err := core.LatestChecks(ctx, q, t.ID)
		if err != nil {
			return err
		}
		if len(checks) > 0 {
			s.CI[strconv.Itoa(t.No)] = checks
		}
	}
	return nil
}

// layoutOf is the project's layout id (project setting → global default → default) and version.
func (a *API) layoutOf(ctx context.Context, p store.Project) (string, string) {
	id := p.OfficeLayout
	if id == "" {
		var def struct {
			Layout string `json:"layout"`
		}
		if found, err := a.e.Store.Setting(ctx, "office_default", &def); err == nil && found {
			id = def.Layout
		}
	}
	if id == "" {
		id = "default"
	}
	if a.office == nil {
		return id, ""
	}
	if l, err := a.office.Get(id); err == nil && l != nil {
		return id, l.Version
	}
	return id, ""
}

func board(ctx context.Context, q core.DB, projectID string) (Board, error) {
	b := Board{ByThread: map[string]BoardCounts{}, Pool: map[string]PoolCounts{}, Queue: []QueueCard{}}
	rows, err := store.Query(ctx, q, `SELECT th.no, t.status, count(*), count(*) FILTER (WHERE `+core.TaskReady+`), `+core.ClaimingThread+` FROM at_tasks t JOIN at_threads th ON th.id = t.thread_id
		WHERE th.project_id = $1 AND th.status IN ('queued','running','waiting','review','paused') GROUP BY th.no, t.status, th.status`, projectID)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var no, n, ready int
		var st string
		var claiming bool
		if err := rows.Scan(&no, &st, &n, &ready, &claiming); err != nil {
			return b, err
		}
		key := strconv.Itoa(no)
		if b.ByThread[key] == nil {
			b.ByThread[key] = BoardCounts{}
		}
		b.ByThread[key][st] = n
		if st == "pending" && claiming {
			b.Pool[key] = PoolCounts{Claimable: ready, Waiting: n - ready}
			b.Claimable += ready
			b.Waiting += n - ready
		}
	}
	if err := rows.Err(); err != nil {
		return b, err
	}
	b.Queue, err = queueCards(ctx, q, projectID)
	return b, err
}

// queueCards lists the pending tasks members can claim now (those of running, waiting and
// review threads) for the board, per thread in claim order: locked while not ready (core.TaskReady, the
// claim's own notion: some dependency is not done) with its unfinished dependencies, reserved_for
// only while the reservation holds. A named assignee that is a role or no active member is not a
// person, so it is left out.
func queueCards(ctx context.Context, q core.DB, projectID string) ([]QueueCard, error) {
	rows, err := store.Query(ctx, q, `SELECT no, id, role, assignee, locked, reserved_for, upstream FROM (
			SELECT th.no, t.id, t.role, CASE WHEN `+core.NamedActive+` THEN t.assignee ELSE '' END AS assignee,
				NOT (`+core.TaskReady+`) AS locked,
				CASE WHEN `+core.TaskReady+` THEN '[]'::jsonb ELSE `+upstreamSQL+` END AS upstream,
				CASE WHEN t.reserved_until > now() THEN t.reserved_for ELSE '' END AS reserved_for,
				row_number() OVER (PARTITION BY th.no ORDER BY t.priority, t.downstream DESC, COALESCE(t.ready_at, t.created_at), t.created_at, t.id) AS rank
			FROM at_tasks t JOIN at_threads th ON th.id = t.thread_id
			WHERE th.project_id = $1 AND `+core.ClaimingThread+` AND t.status = 'pending') q
		WHERE rank <= $2 ORDER BY no, rank LIMIT $3`, projectID, queueCardsPerThread, maxQueueCards)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []QueueCard{}
	for rows.Next() {
		var c QueueCard
		var up []byte
		if err := rows.Scan(&c.ThreadNo, &c.ID, &c.Role, &c.Assignee, &c.Locked, &c.ReservedFor, &up); err != nil {
			return nil, err
		}
		if c.Upstream, err = upstreamOf(up); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// upstreamSQL lists the dependencies a task (alias t) still waits for (core.DepOpen) as a jsonb array of their
// status, whether a platform gate is open on them and whether the last merge entry of one of
// their repositories failed.
const upstreamSQL = `(SELECT COALESCE(jsonb_agg(jsonb_build_object('id', dep.id, 'status', COALESCE(d.status, ''),
		'gate', EXISTS (SELECT 1 FROM at_tasks g WHERE g.conversation_id = t.conversation_id AND g.parent = dep.id
			AND ` + core.OpenGateSQL + `),
		'merge_failed', EXISTS (SELECT 1 FROM at_merge_queue m WHERE m.thread_id = t.thread_id AND m.task_id = dep.id
			AND m.status IN ('conflict','ci_failed') AND NOT EXISTS (SELECT 1 FROM at_merge_queue l WHERE l.thread_id = m.thread_id
			AND l.task_id = m.task_id AND l.repo = m.repo AND l.position > m.position))) ORDER BY dep.n), '[]'::jsonb)
	FROM jsonb_array_elements_text(t.depends_on) WITH ORDINALITY dep(id, n)
	LEFT JOIN at_tasks d ON d.conversation_id = t.conversation_id AND d.id = dep.id WHERE ` + core.DepOpen + `)`

func upstreamOf(raw []byte) ([]Upstream, error) {
	var deps []struct {
		ID          string `json:"id"`
		Status      string `json:"status"`
		Gate        bool   `json:"gate"`
		MergeFailed bool   `json:"merge_failed"`
	}
	if err := json.Unmarshal(raw, &deps); err != nil || len(deps) == 0 {
		return nil, err
	}
	out := make([]Upstream, len(deps))
	for i, d := range deps {
		out[i] = Upstream{ID: d.ID, State: upstreamState(d.Status, d.Gate, d.MergeFailed)}
	}
	return out, nil
}

func (a *API) officeReplay(ctx context.Context, in *replayInput) (*replayOutput, error) {
	_, p, err := a.project(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	if !in.To.After(in.From) || in.To.Sub(in.From) > maxReplay {
		return nil, httpapi.Fail(http.StatusUnprocessableEntity, "validation", "回放时段必须大于 0 且不超过 6 小时")
	}
	snap, err := a.snapshot(ctx, a.e.Core.Pool, p)
	if err != nil {
		return nil, err
	}
	if err := a.statusesAt(ctx, p.ID, in.From, snap.Employees); err != nil {
		return nil, err
	}
	evs, err := core.EventsBetween(ctx, a.e.Core.Pool, p.ID, in.From, in.To, 20000)
	if err != nil {
		return nil, err
	}
	return &replayOutput{Body: Replay{Snapshot: snap, Events: filterThread(evs, in.Thread)}}, nil
}

// statusesAt replaces each employee's status with its last status before t.
func (a *API) statusesAt(ctx context.Context, projectID string, t time.Time, emps []core.EmployeeBrief) error {
	rows, err := store.Query(ctx, a.e.Core.Pool, `SELECT DISTINCT ON (employee_id) employee_id, state, substate, bubble, bubble_kind,
		task_id, task_kind, tier, role, created_at, seq FROM at_status_events WHERE project_id = $1 AND created_at < $2
		ORDER BY employee_id, created_at DESC`, projectID, t)
	if err != nil {
		return err
	}
	defer rows.Close()
	at := map[string]core.EmployeeStatusView{}
	for rows.Next() {
		var id string
		var s core.EmployeeStatusView
		if err := rows.Scan(&id, &s.State, &s.Substate, &s.Bubble, &s.BubbleKind, &s.TaskID, &s.TaskKind, &s.Tier, &s.Role, &s.Since, &s.Seq); err != nil {
			return err
		}
		at[id] = s
	}
	for i := range emps {
		emps[i].Status = nil
		if s, ok := at[emps[i].ID]; ok {
			emps[i].Status = &s
		}
	}
	return rows.Err()
}

func filterThread(evs []core.Event, no int) []ReplayEvent {
	out := []ReplayEvent{}
	for _, e := range evs {
		if no != 0 && (e.ThreadNo == nil || *e.ThreadNo != no) {
			continue
		}
		var data any
		_ = json.Unmarshal(e.Data, &data)
		out = append(out, ReplayEvent{ID: e.Seq, At: e.CreatedAt, Type: e.Type, Data: data})
	}
	return out
}

func (a *API) employeeCard(ctx context.Context, in *employeeInput) (*employeeOutput, error) {
	u, err := a.user(ctx)
	if err != nil {
		return nil, err
	}
	emp, err := core.EmployeeByID(ctx, a.e.Core.Pool, in.ID)
	if err == nil {
		_, err = a.e.Store.ProjectOf(ctx, u.ID, emp.ProjectID)
	}
	if err != nil {
		return nil, httpapi.Fail(http.StatusNotFound, "not_found", "没有这个员工")
	}
	card, err := a.card(ctx, emp)
	return &employeeOutput{Body: card}, err
}

func (a *API) card(ctx context.Context, emp core.Employee) (EmployeeCard, error) {
	brief, err := a.e.Core.EmployeeBriefOf(ctx, a.e.Core.Pool, emp.ID)
	if err != nil {
		return EmployeeCard{}, err
	}
	c := EmployeeCard{EmployeeBrief: brief, RecentActivity: []core.Activity{}}
	if task, err := core.CurrentTaskOf(ctx, a.e.Core.Pool, emp); err == nil {
		no := 0
		if brief.ThreadNo != nil {
			no = *brief.ThreadNo
		}
		v := core.TaskViewOf(task, no)
		c.CurrentTask = &v
	}
	if s, err := core.LiveSession(ctx, a.e.Core.Pool, emp.ID); err == nil {
		c.Session = &SessionBrief{State: s.State, Node: brief.Node}
	}
	c.RecentActivity, err = a.employeeActivity(ctx, emp)
	return c, err
}

func (a *API) employeeActivity(ctx context.Context, emp core.Employee) ([]core.Activity, error) {
	rows, err := store.Query(ctx, a.e.Core.Pool, `SELECT seq, actor, COALESCE(payload->>'text', ''), payload->'msg', created_at FROM at_events
		WHERE project_id = $1 AND type = 'activity' AND actor = $2 AND COALESCE(thread_id, '') = COALESCE($3, '')
		ORDER BY seq DESC LIMIT 10`, emp.ProjectID, emp.Name, emp.WorkThreadID())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.Activity{}
	for rows.Next() {
		var x core.Activity
		var m []byte
		if err := rows.Scan(&x.ID, &x.Employee, &x.Text, &m, &x.At); err != nil {
			return nil, err
		}
		if len(m) > 0 && json.Unmarshal(m, &x.Msg) != nil {
			x.Msg = nil
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
