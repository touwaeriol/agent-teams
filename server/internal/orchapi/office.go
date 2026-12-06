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

const (
	officeFinishedWindow = 24 * time.Hour
	maxOfficeRuns        = 200
)

// OfficeSnapshot is GET /api/projects/{pid}/office.
type OfficeSnapshot struct {
	Threads     []core.ThreadView           `json:"threads"`
	Employees   []core.EmployeeBrief        `json:"employees"`
	Nodes       []NodeBrief                 `json:"nodes"`
	CI          map[string][]core.CheckView `json:"ci" doc:"By thread number"`
	Runs        []AgentRunView              `json:"runs" doc:"Open sub-agent runs and runs finished in the last 24h (newest first, up to 200)"`
	LastEventID int64                       `json:"last_event_id"`
}

type officeOutput struct{ Body OfficeSnapshot }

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
	RecentActivity []core.Activity `json:"recent_activity"`
	Session        *SessionBrief   `json:"session"`
}

type employeeOutput struct{ Body EmployeeCard }

func (a *API) registerOffice(api huma.API) {
	huma.Register(api, op("project-office", "GET", "/api/projects/{pid}/office", "office",
		summary("First paint of the office; continue with the event stream from last_event_id")), a.officeSnapshot)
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
	s := OfficeSnapshot{CI: map[string][]core.CheckView{}, Runs: []AgentRunView{}}
	var err error
	if s.LastEventID, err = core.ProjectSeq(ctx, q, p.ID); err != nil {
		return s, err
	}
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
	if err := a.threadChecks(ctx, q, threads, &s); err != nil {
		return s, err
	}
	runs, err := core.OfficeAgentRuns(ctx, q, p.UserID, p.ID, time.Now().Add(-officeFinishedWindow), maxOfficeRuns)
	if err != nil {
		return s, err
	}
	if s.Runs, err = agentRunViews(ctx, q, runs); err != nil {
		return s, err
	}
	s.Nodes, err = a.nodeBriefs(ctx, p.UserID)
	return s, err
}

func (a *API) threadsIn(ctx context.Context, q core.DB, threads []core.Thread) ([]core.ThreadView, error) {
	return a.e.Core.ThreadViewsOf(ctx, q, threads)
}

func (a *API) threadChecks(ctx context.Context, q core.DB, threads []core.Thread, s *OfficeSnapshot) error {
	for _, t := range threads {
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
