package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// ProjectView is api.md §2 ProjectView.
type ProjectView struct {
	ID                 string          `json:"id"`
	Name               string          `json:"name"`
	Description        string          `json:"description"`
	Context            string          `json:"context" doc:"项目指令: the owner's instructions (like CLAUDE.md), read by every session"`
	Repos              []RepoRef       `json:"repos" doc:"Bound repositories in project order; base branches belong in context (the project instructions)"`
	Pinned             bool            `json:"pinned"`
	Archived           bool            `json:"archived"`
	SortOrder          int64           `json:"sort_order" doc:"The user's manual order (ascending, after pinned DESC): new projects come first, only PUT /api/projects/order changes it, activity never does"`
	WorkMode           string          `json:"work_mode" enum:"worktree,clone"`
	AutoApprove        bool            `json:"auto_approve"`
	MergePolicy        string          `json:"merge_policy" enum:"pr,auto,manual" deprecated:"true" doc:"Always pr, for older clients: how a thread is delivered is set by its workflow's last step (FlowView.delivery)"`
	Delivery           Delivery        `json:"delivery"`
	OfficeLayout       string          `json:"office_layout"`
	Icon               string          `json:"icon" doc:"'' = initial on the default color; an emoji; or color:#RRGGBB"`
	CoordinatorPick    store.AgentPick `json:"coordinator_pick" doc:"The coordinator's agent, model and effort (switching it in its conversation changes this)"`
	LeadPick           store.AgentPick `json:"lead_pick" doc:"The agent, model and effort new threads' leads start on (agent '' = auto: the lead role's enabled agents by load)"`
	AutoResume         bool            `json:"auto_resume" doc:"Continue threads paused by a usage limit once it resets"`
	AgentRunsPerThread int             `json:"agent_runs_per_thread" doc:"Sub-agent runs a thread may have running at once; more queue (default 8)"`
	WorkflowsEnabled   []string        `json:"workflows_enabled" doc:"Workflows (流程图) off by default that its thread leads follow anyway (ids)"`
	WorkflowsDisabled  []string        `json:"workflows_disabled" doc:"Workflows on by default that its thread leads do not follow (ids); the rest of the on-by-default ones apply (the lead picks the one that fits each task)"`
	Kind               string          `json:"kind" enum:"project,session" doc:"project, or session (多仓库会话: one employee the user talks to directly in thread 1; no coordinator)"`
	TitleSource        string          `json:"title_source" enum:"manual,generated,truncated,fallback" doc:"Where name came from: manual (typed by the user; never replaced), generated (the first # heading of the employee's reply, taken while the title still is truncated or fallback), truncated (the first line of a session's first message), fallback (a session started with attachments only)"`
	Goal               string          `json:"goal" doc:"What the project is for: read by the coordinator, checked by the observer"`
	Observer           bool            `json:"observer" doc:"The daily check against the goal is on (it runs a model; the rule checks always run)"`
	Digest             bool            `json:"digest" doc:"The project takes part in the owner's daily digest"`
	RolesDisabled      []string        `json:"roles_disabled" doc:"Member roles (role keys) this project does not use"`
	Milestones         MilestonesBrief `json:"milestones"`
	Waiting            int             `json:"waiting"`
	ThreadsActive      int             `json:"threads_active"`
	SessionStatus      string          `json:"session_status" doc:"A session's state for the sidebar ('' for a project), the same rule as the session page: working (in a turn, waking or using a tool), finished (not in a turn and nothing to answer: 已完成), resolved (the user confirmed: 已解决), attention (node offline, session crashed or no node can run it: 等你处理), queued (waiting for a slot), or the thread's status (queued, waiting, review, paused, failed). Open cards are in waiting"`
	CreatedAt          time.Time       `json:"created_at"`
	UpdatedAt          time.Time       `json:"updated_at"`
}

// MilestonesBrief is how far a project's milestones are (GET /api/projects/{pid}/milestones has them).
type MilestonesBrief struct {
	State   string `json:"state" enum:"none,draft,ready" doc:"draft = waits for the user's confirmation"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Current string `json:"current" doc:"Title of the milestone under way, else of the next one ('' = all done, or none)"`
}

func (s *Server) projectView(p store.Project, defaults Delivery) ProjectView {
	return ProjectViewOf(p, overlay(defaults, p.Delivery))
}

// ProjectViewOf renders a project with its effective delivery settings.
func ProjectViewOf(p store.Project, d Delivery) ProjectView {
	return ProjectView{ID: p.ID, Name: p.Name, Description: p.Description, Context: p.Context, Repos: RepoRefs(p.Repos),
		Pinned: p.Pinned, Archived: p.Archived, SortOrder: p.SortOrder,
		WorkMode: p.WorkMode, AutoApprove: p.AutoApprove, MergePolicy: "pr",
		Delivery: d.shown(), OfficeLayout: p.OfficeLayout, Icon: p.Icon, CoordinatorPick: p.CoordinatorPick,
		LeadPick: p.LeadPick, AutoResume: p.AutoResume, AgentRunsPerThread: p.AgentRunsPerThread, WorkflowsEnabled: nonNilStrings(p.WorkflowsEnabled), WorkflowsDisabled: nonNilStrings(p.WorkflowsDisabled), Kind: p.Kind, TitleSource: p.TitleSource, Waiting: p.Waiting,
		Goal: p.Goal, Observer: p.Observer, Digest: p.Digest, RolesDisabled: nonNilStrings(p.RolesDisabled),
		Milestones: MilestonesBrief{State: store.MilestonesState(p.MilestonesTotal, p.MilestonesConfirmed), Done: p.MilestonesDone,
			Total: p.MilestonesTotal, Current: p.MilestoneCurrent},
		ThreadsActive: p.ThreadsActive, SessionStatus: p.SessionStatus, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
}

// ProjectInput is POST /api/projects.
type ProjectInput struct {
	Name             string         `json:"name" maxLength:"200"`
	Description      string         `json:"description,omitempty" maxLength:"2000"`
	Goal             string         `json:"goal,omitempty" maxLength:"2000" doc:"What the project is for; the coordinator splits it into milestones"`
	Context          string         `json:"context,omitempty" maxLength:"16000" doc:"项目指令"`
	Repos            []RepoRef      `json:"repos,omitempty" maxItems:"20"`
	WorkMode         string         `json:"work_mode,omitempty" enum:"worktree,clone"`
	AutoApprove      bool           `json:"auto_approve,omitempty"`
	MergePolicy      string         `json:"merge_policy,omitempty" enum:"pr,auto,manual" deprecated:"true" doc:"Ignored (older clients send it): delivery is set in the workflows"`
	Delivery         *DeliveryPatch `json:"delivery,omitempty"`
	FirstMessage     string         `json:"first_message,omitempty" maxLength:"50000" doc:"Delivered to the project coordinator"`
	CoordinatorPick  *PickInput     `json:"coordinator_pick,omitempty" doc:"The coordinator's agent, model and effort; agent omitted = the coordinator role's first enabled agent. Not in the role: 422"`
	LeadPick         *PickInput     `json:"lead_pick,omitempty" doc:"What new threads' leads start on; omitted = auto"`
	CoordinatorAgent string         `json:"coordinator_agent,omitempty" maxLength:"32" deprecated:"true" doc:"coordinator_pick.agent"`
	CoordinatorModel *string        `json:"coordinator_model,omitempty" maxLength:"100" deprecated:"true" doc:"coordinator_pick.model"`
	ThreadModel      *string        `json:"thread_model,omitempty" maxLength:"100" deprecated:"true" doc:"lead_pick: the lead role's first Claude agent with this model"`
	ThreadCodexModel *string        `json:"thread_codex_model,omitempty" maxLength:"100" deprecated:"true" doc:"lead_pick: the lead role's first Codex agent with this model"`
}

func (b ProjectInput) picks() pickFields {
	return pickFields{Coordinator: b.CoordinatorPick.pick(), Lead: b.LeadPick.pick(), CoordinatorAgent: b.CoordinatorAgent,
		CoordinatorModel: b.CoordinatorModel, ThreadModel: b.ThreadModel, ThreadCodexModel: b.ThreadCodexModel}
}

// ProjectUpdate is PATCH /api/projects/{pid}.
type ProjectUpdate struct {
	Name               *string        `json:"name,omitempty" maxLength:"200"`
	Description        *string        `json:"description,omitempty" maxLength:"2000"`
	Context            *string        `json:"context,omitempty" maxLength:"16000" doc:"项目指令"`
	Repos              *[]RepoRef     `json:"repos,omitempty" maxItems:"20" doc:"Replaces the bound repositories (order kept); [] unbinds all"`
	Pinned             *bool          `json:"pinned,omitempty"`
	Archived           *bool          `json:"archived,omitempty"`
	WorkMode           *string        `json:"work_mode,omitempty" enum:"worktree,clone"`
	AutoApprove        *bool          `json:"auto_approve,omitempty"`
	MergePolicy        *string        `json:"merge_policy,omitempty" enum:"pr,auto,manual" deprecated:"true" doc:"Refused with 422 (older clients): delivery is set in the workflows"`
	Delivery           *DeliveryPatch `json:"delivery,omitempty"`
	OfficeLayout       *string        `json:"office_layout,omitempty" doc:"'' = global default"`
	Icon               *string        `json:"icon,omitempty" maxLength:"32" doc:"'' = initial; an emoji; or color:#RRGGBB"`
	CoordinatorPick    *PickInput     `json:"coordinator_pick,omitempty" doc:"Switches the coordinator to it at once, as its model menu does (a running session of the same runtime switches; another runtime takes over with the old transcript after the running turn). Not in the role, or a model its runtime cannot run: 422"`
	LeadPick           *PickInput     `json:"lead_pick,omitempty" doc:"What new threads' leads start on (running threads keep theirs)"`
	CoordinatorModel   *string        `json:"coordinator_model,omitempty" maxLength:"100" deprecated:"true" doc:"coordinator_pick.model (an agent that runs it)"`
	ThreadModel        *string        `json:"thread_model,omitempty" maxLength:"100" deprecated:"true" doc:"lead_pick: the lead role's first Claude agent with this model ('' = auto when the pick is a Claude agent)"`
	ThreadCodexModel   *string        `json:"thread_codex_model,omitempty" maxLength:"100" deprecated:"true" doc:"lead_pick: the lead role's first Codex agent with this model ('' = auto when the pick is a Codex agent)"`
	ThreadEffort       *string        `json:"thread_effort,omitempty" maxLength:"16" deprecated:"true" doc:"lead_pick.effort"`
	AutoResume         *bool          `json:"auto_resume,omitempty"`
	AgentRunsPerThread *int           `json:"agent_runs_per_thread,omitempty" minimum:"1" maximum:"50" doc:"Sub-agent runs per thread at once"`
	WorkflowsEnabled   *[]string      `json:"workflows_enabled,omitempty" maxItems:"20" doc:"Replaces the workflows off by default turned on for this project (ids)"`
	WorkflowsDisabled  *[]string      `json:"workflows_disabled,omitempty" maxItems:"20" doc:"Replaces the workflows on by default turned off for this project (ids)"`
	Goal               *string        `json:"goal,omitempty" maxLength:"2000"`
	Observer           *bool          `json:"observer,omitempty"`
	Digest             *bool          `json:"digest,omitempty"`
	RolesDisabled      *[]string      `json:"roles_disabled,omitempty" maxItems:"100" doc:"Replaces the member roles (role keys) this project does not use"`
}

// ProjectOrder is PUT /api/projects/order.
type ProjectOrder struct {
	IDs []string `json:"ids" minItems:"1" maxItems:"1000" doc:"Projects of one group (pinned or not, projects or sessions) in their new order after a drag; the slots they hold are handed out again in this order, other projects keep their places. Archived projects are refused"`
}

type reorderProjectsInput struct{ Body ProjectOrder }

type projectsInput struct {
	Q string `query:"q" maxLength:"200"`
}

type projectIDInput struct {
	PID string `path:"pid" maxLength:"64"`
}

type projectOutput struct{ Body ProjectView }

type projectsOutput struct{ Body []ProjectView }

type createProjectInput struct{ Body ProjectInput }

type updateProjectInput struct {
	PID  string `path:"pid" maxLength:"64"`
	Body ProjectUpdate
}

func (s *Server) registerProjects(api huma.API) {
	tags := []string{"projects"}
	huma.Register(api, huma.Operation{OperationID: "list-projects", Method: "GET", Path: "/api/projects", Tags: tags,
		Summary: "My projects, pinned first"}, s.listProjects)
	huma.Register(api, huma.Operation{OperationID: "create-project", Method: "POST", Path: "/api/projects", Tags: tags,
		DefaultStatus: 201}, s.createProject)
	huma.Register(api, huma.Operation{OperationID: "reorder-projects", Method: "PUT", Path: "/api/projects/order", Tags: tags,
		Summary: "Save the order of projects the user dragged", DefaultStatus: 204}, s.reorderProjects)
	huma.Register(api, huma.Operation{OperationID: "get-project", Method: "GET", Path: "/api/projects/{pid}", Tags: tags}, s.getProject)
	huma.Register(api, huma.Operation{OperationID: "update-project", Method: "PATCH", Path: "/api/projects/{pid}", Tags: tags,
		Summary: "Rename, pin, archive, change repository and settings"}, s.updateProject)
	huma.Register(api, huma.Operation{OperationID: "delete-project", Method: "DELETE", Path: "/api/projects/{pid}", Tags: tags,
		DefaultStatus: 204}, s.deleteProject)
}

func (s *Server) listProjects(ctx context.Context, in *projectsInput) (*projectsOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.ListProjects(ctx, p.User.ID, strings.TrimSpace(in.Q))
	if err != nil {
		return nil, err
	}
	defaults := s.deliveryDefault(ctx)
	out := make([]ProjectView, len(rows))
	for i, row := range rows {
		out[i] = s.projectView(row, defaults)
	}
	return &projectsOutput{Body: out}, nil
}

func (s *Server) reorderProjects(ctx context.Context, in *reorderProjectsInput) (*struct{}, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	err = s.store.ReorderProjects(ctx, p.User.ID, in.Body.IDs)
	if errors.Is(err, store.ErrProjectArchived) {
		return nil, failErr(http.StatusBadRequest, "archived", err)
	}
	if err != nil {
		return nil, storeErr(err, "没有这个项目")
	}
	s.events.User(ctx, p.User.ID, "project", map[string]any{"op": "order"})
	return nil, nil
}

func (s *Server) getProject(ctx context.Context, in *projectIDInput) (*projectOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	row, err := s.store.ProjectOf(ctx, p.User.ID, in.PID)
	if err != nil {
		return nil, storeErr(err, "没有这个项目")
	}
	return &projectOutput{Body: s.projectView(row, s.deliveryDefault(ctx))}, nil
}

func (s *Server) createProject(ctx context.Context, in *createProjectInput) (*projectOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	b := in.Body
	name := strings.TrimSpace(b.Name)
	if name == "" {
		return nil, invalid([]FieldError{{Path: "name", Message: "请填写项目名称"}}, "请填写项目名称")
	}
	repos, err := s.checkRepos(ctx, p.User.ID, b.Repos, nil)
	if err != nil {
		return nil, err
	}
	np := newProject(b, name, repos, s.deliveryDefault(ctx))
	if np.CoordinatorPick, np.LeadPick, err = s.projectPicks(ctx, p.User.ID, store.Project{}, b.picks()); err != nil {
		return nil, err
	}
	row, err := s.store.CreateProject(ctx, p.User.ID, np)
	if errors.Is(err, store.ErrConflict) {
		return nil, failf(http.StatusConflict, "project_exists", "已经有叫 {name} 的项目了", "name", name)
	}
	if err != nil {
		return nil, err
	}
	if err := s.hooks.ProjectCreated(ctx, row, strings.TrimSpace(b.FirstMessage)); err != nil {
		s.log.Warn("project created hook", "project_id", row.ID, "err", err)
	}
	s.events.User(ctx, p.User.ID, "project", map[string]any{"project_id": row.ID, "op": "create"})
	return &projectOutput{Body: s.projectView(row, s.deliveryDefault(ctx))}, nil
}

func newProject(b ProjectInput, name string, repos []store.ProjectRepo, defaults Delivery) store.NewProject {
	raw, _ := json.Marshal(applyPatch(defaults, b.Delivery))
	workMode := b.WorkMode
	if workMode == "" {
		workMode = "worktree"
	}
	return store.NewProject{Name: name, Description: b.Description, Context: b.Context, Goal: strings.TrimSpace(b.Goal), Repos: repos,
		WorkMode: workMode, AutoApprove: b.AutoApprove, Delivery: raw}
}

func (s *Server) updateProject(ctx context.Context, in *updateProjectInput) (*projectOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	current, err := s.store.ProjectOf(ctx, p.User.ID, in.PID)
	if err != nil {
		return nil, storeErr(err, "没有这个项目")
	}
	changes, err := s.projectChanges(ctx, p.User.ID, current, in.Body)
	if err != nil {
		return nil, err
	}
	repos, err := s.patchRepos(ctx, p.User.ID, current, in.Body.Repos)
	if err != nil {
		return nil, err
	}
	coord, err := s.patchPicks(ctx, p.User.ID, current, in.Body, &changes)
	if err != nil {
		return nil, err
	}
	row, err := s.store.UpdateProject(ctx, p.User.ID, in.PID, changes)
	if err == nil && repos != nil {
		row, err = s.store.SetProjectRepos(ctx, p.User.ID, in.PID, repos)
	}
	if errors.Is(err, store.ErrConflict) {
		return nil, failf(http.StatusConflict, "project_exists", "已经有叫 {name} 的项目了", "name", deref(in.Body.Name))
	}
	if err != nil {
		return nil, storeErr(err, "没有这个项目")
	}
	if coord != nil { // the rest is stored: now the coordinator switches (saving the pick)
		if err := s.hooks.CoordinatorPicked(ctx, row.ID, *coord); err != nil {
			return nil, s.mapError(err, "没有这个项目")
		}
		row.CoordinatorPick = *coord
	}
	if row.Archived && !current.Archived {
		if err := s.hooks.ProjectArchived(ctx, p.User.ID, row.ID); err != nil {
			return nil, err
		}
	}
	s.hooks.ProjectUpdated(ctx, row.ID)
	s.events.User(ctx, p.User.ID, "project", map[string]any{"project_id": row.ID, "op": "update"})
	return &projectOutput{Body: s.projectView(row, s.deliveryDefault(ctx))}, nil
}

func (s *Server) projectChanges(ctx context.Context, userID string, cur store.Project, b ProjectUpdate) ([]store.Change, error) {
	var ch []store.Change
	add := func(cond bool, col string, val any) {
		if cond {
			ch = append(ch, store.Change{Col: col, Val: val})
		}
	}
	if b.Name != nil && strings.TrimSpace(*b.Name) == "" {
		return nil, invalid([]FieldError{{Path: "name", Message: "请填写项目名称"}}, "请填写项目名称")
	}
	if b.MergePolicy != nil {
		return nil, invalidField("merge_policy", msg.T("没有保存：交付方式改在流程图的最后一步设置，请在流程图里改，或更新客户端"))
	}
	renamed := b.Name != nil && strings.TrimSpace(*b.Name) != cur.Name
	add(renamed, "name", strings.TrimSpace(deref(b.Name)))
	add(renamed, "title_source", store.TitleManual)
	add(b.Description != nil, "description", deref(b.Description))
	add(b.Context != nil, "context", deref(b.Context))
	add(b.Goal != nil, "goal", strings.TrimSpace(deref(b.Goal)))
	add(b.Observer != nil, "observer", deref(b.Observer))
	add(b.Digest != nil, "digest", deref(b.Digest))
	add(b.Pinned != nil, "pinned", deref(b.Pinned))
	add(b.Archived != nil, "archived", deref(b.Archived))
	add(b.WorkMode != nil, "work_mode", deref(b.WorkMode))
	add(b.AutoResume != nil, "auto_resume", deref(b.AutoResume))
	add(b.AgentRunsPerThread != nil, "agent_runs_per_thread", deref(b.AgentRunsPerThread))
	chromeCh, err := chromeChanges(b)
	if err != nil {
		return nil, err
	}
	ch = append(ch, chromeCh...)
	settingCh, err := s.settingChanges(ctx, userID, cur, b)
	if err != nil {
		return nil, err
	}
	return append(ch, settingCh...), nil
}

// patchPicks checks an update's agent picks and adds a new lead_pick to its changes; a new
// coordinator_pick is returned: the coordinator switches to it once the update is stored
// (Hooks.CoordinatorPicked, which saves it).
func (s *Server) patchPicks(ctx context.Context, userID string, cur store.Project, b ProjectUpdate, ch *[]store.Change) (*store.AgentPick, error) {
	f := pickFields{Coordinator: b.CoordinatorPick.pick(), Lead: b.LeadPick.pick(), CoordinatorModel: b.CoordinatorModel,
		ThreadModel: b.ThreadModel, ThreadCodexModel: b.ThreadCodexModel, ThreadEffort: b.ThreadEffort}
	coord, lead, err := s.projectPicks(ctx, userID, cur, f)
	if err != nil {
		return nil, err
	}
	if lead != cur.LeadPick {
		*ch = append(*ch, store.Change{Col: "lead_pick", Val: lead})
	}
	if coord == cur.CoordinatorPick {
		return nil, nil
	}
	return &coord, nil
}

func (s *Server) settingChanges(ctx context.Context, userID string, cur store.Project, b ProjectUpdate) ([]store.Change, error) {
	var ch []store.Change
	if b.AutoApprove != nil {
		ch = append(ch, store.Change{Col: "auto_approve", Val: *b.AutoApprove})
		if *b.AutoApprove != cur.AutoApprove {
			s.audit(ctx, userID, "auto_approve_toggle", "project", cur.ID, map[string]bool{"on": *b.AutoApprove})
		}
	}
	if b.Delivery != nil {
		merged := applyPatch(overlay(s.deliveryDefault(ctx), cur.Delivery), b.Delivery)
		raw, _ := json.Marshal(merged)
		ch = append(ch, store.Change{Col: "delivery", Val: raw})
	}
	if b.OfficeLayout != nil {
		ch = append(ch, store.Change{Col: "office_layout", Val: *b.OfficeLayout})
	}
	if b.RolesDisabled != nil {
		off, err := s.rolesDisabledChange(ctx, userID, *b.RolesDisabled)
		if err != nil {
			return nil, err
		}
		ch = append(ch, off)
	}
	wf, err := s.workflowChanges(ctx, userID, b)
	if err != nil {
		return nil, err
	}
	return append(ch, wf...), nil
}

// rolesDisabledChange checks the names against the user's member roles.
func (s *Server) rolesDisabledChange(ctx context.Context, userID string, names []string) (store.Change, error) {
	roles, err := s.store.Roles(ctx, userID)
	if err != nil {
		return store.Change{}, err
	}
	names = uniqueStrings(names)
	for _, n := range names {
		if !slices.ContainsFunc(roles, func(r store.Role) bool { return r.Role == n && r.Tier == "member" }) {
			return store.Change{}, invalidField("roles_disabled", msg.T("没有这个岗位：{role}", "role", n))
		}
	}
	return store.Change{Col: "roles_disabled", Val: store.TextArray(names)}, nil
}

func (s *Server) deleteProject(ctx context.Context, in *projectIDInput) (*struct{}, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.ProjectOf(ctx, p.User.ID, in.PID); err != nil {
		return nil, storeErr(err, "没有这个项目")
	}
	if err := s.hooks.ProjectDeleting(ctx, p.User.ID, in.PID); err != nil {
		return nil, err
	}
	if err := s.store.DeleteProject(ctx, p.User.ID, in.PID); err != nil {
		return nil, storeErr(err, "没有这个项目")
	}
	s.hooks.ProjectDeleted(ctx, p.User.ID, in.PID)
	s.events.User(ctx, p.User.ID, "project", map[string]any{"project_id": in.PID, "op": "delete"})
	return nil, nil
}
