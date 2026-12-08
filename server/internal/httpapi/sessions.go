package httpapi

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/platform"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Sessions (多仓库会话): a lightweight entry next to projects. A session is a project of kind
// session: one employee works in a directory holding every chosen repository side by side and
// the user talks to it directly (one thread, no coordinator, no members).

// SessionRepoRef is a repository of a session with the branch the employee starts from.
type SessionRepoRef struct {
	RepoRef
	Branch string `json:"branch,omitempty" maxLength:"255" doc:"Branch the employee's work branch is cut from; '' = the repository's default branch"`
}

// SessionInput is POST /api/sessions.
type SessionInput struct {
	Message string           `json:"message" maxLength:"50000" doc:"The task: the employee's first message; required unless attachments are given"`
	Title   string           `json:"title,omitempty" maxLength:"200" doc:"'' = the first line of message (title_source truncated), or 附件会话（…） when there is only attachments (fallback); replaced by the first # heading in the employee's reply once one appears (generated)"`
	Repos   []SessionRepoRef `json:"repos" maxItems:"20" doc:"Repositories, all checked out side by side in the employee's directory; [] = none: the employee works in a local folder on the node it starts on, pinned there"`
	Role    string           `json:"role,omitempty" maxLength:"64" doc:"Member role template the employee is made from; '' = the first member role"`
	Runtime string           `json:"runtime,omitempty" maxLength:"32" doc:"The agent (CLI) the session runs on: one of the role's runtimes; '' = the role's (several: spread like any employee). Fixed once the session starts"`
	Model   string           `json:"model,omitempty" maxLength:"100" doc:"'' = the role's model for the runtime"`
	// Session controls (#53): picked on the new-session page; GET /api/session-options lists them.
	PermissionMode string   `json:"permission_mode,omitempty" enum:"auto,default,acceptEdits,plan,bypassPermissions" doc:"'' = the initial mode (Claude: auto when the model supports it, else default; Codex/Antigravity: the role's)"`
	Effort         string   `json:"effort,omitempty" maxLength:"32" doc:"Thinking effort; '' = project / role setting"`
	NodeID         string   `json:"node_id,omitempty" maxLength:"64" doc:"Run on this node; '' = picked automatically (spread over the nodes by load score; nodes whose quota is tight only when all are)"`
	Branch         string   `json:"branch,omitempty" maxLength:"60" doc:"Name of the work branch (after session/<id>-); '' = from the title, or the repositories when the title has no Latin letters"`
	Attachments    []string `json:"attachments,omitempty" maxItems:"20" doc:"Attachment ids uploaded with POST /api/uploads (ready, not expired, not yet used): they join the session's project and go with the first message (if the session then fails to start, the project and these attachments are deleted: upload them again)"`
}

// WorkSessionView is the 多仓库会话 just created (SessionView is the login session).
type WorkSessionView struct {
	Project  ProjectView `json:"project"`
	ThreadID string      `json:"thread_id"`
	ThreadNo int         `json:"thread_no"`
}

type createSessionInput struct{ Body SessionInput }

type sessionOutput struct{ Body WorkSessionView }

type sessionReposInput struct {
	PID  string `path:"pid" maxLength:"64"`
	Body struct {
		Repos []SessionRepoRef `json:"repos" maxItems:"20" doc:"The session's repositories after the change (order kept); new ones are checked out, missing ones removed; [] = none (the session goes on in its local folder, pinned to its node)"`
	}
}

func (s *Server) registerSessions(api huma.API) {
	tags := []string{"sessions"}
	huma.Register(api, huma.Operation{OperationID: "create-session", Method: "POST", Path: "/api/sessions", Tags: tags,
		DefaultStatus: 201, Summary: "Start a session: one employee working in several repositories, talked to directly"}, s.createSession)
	huma.Register(api, huma.Operation{OperationID: "set-session-repos", Method: "PUT", Path: "/api/sessions/{pid}/repos", Tags: tags,
		Summary: "Add or remove a session's repositories while it runs"}, s.setSessionRepos)
}

func (s *Server) createSession(ctx context.Context, in *createSessionInput) (*sessionOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	b := in.Body
	message := strings.TrimSpace(b.Message)
	attachments := dedupeIDs(b.Attachments) // drops blank ids: [""] is no attachment
	if message == "" && len(attachments) == 0 {
		return nil, invalid([]FieldError{{Path: "message", Message: "请写下要做什么"}}, "请写下要做什么")
	}
	// No repository: the employee works in a local folder on the node it starts on (#53).
	start, err := s.sessionStart(ctx, p.User.ID, b)
	if err != nil {
		return nil, err
	}
	repos, err := s.checkRepos(ctx, p.User.ID, refsOf(b.Repos), nil)
	if err != nil {
		return nil, err
	}
	start.Message, start.Repos = message, sessionRepos(repos, b.Repos)
	start.Attachments = attachments
	var source string
	start.Title, source = s.sessionName(ctx, p.User.ID, b.Title, message, start.Attachments)
	row, err := s.createSessionProject(ctx, p.User.ID, start.Title, source, repos, start.Attachments)
	switch {
	case errors.Is(err, store.ErrAttachmentExpired):
		return nil, failErr(http.StatusGone, "attachment_expired", err)
	case errors.Is(err, store.ErrAttachmentUnknown):
		return nil, invalidField("attachments", msg.Of(err))
	case err != nil:
		return nil, err
	}
	t, err := s.hooks.SessionCreated(ctx, row, start)
	if err != nil {
		_ = s.store.DeleteProject(ctx, p.User.ID, row.ID)
		return nil, err
	}
	s.events.User(ctx, p.User.ID, "project", map[string]any{"project_id": row.ID, "op": "create"})
	row, err = s.store.ProjectOf(ctx, p.User.ID, row.ID)
	if err != nil {
		return nil, err
	}
	return &sessionOutput{Body: WorkSessionView{Project: s.projectView(row, s.deliveryDefault(ctx)), ThreadID: t.ID, ThreadNo: t.No}}, nil
}

// sessionStart checks the role and the node and names the session.
func (s *Server) sessionStart(ctx context.Context, userID string, b SessionInput) (platform.SessionStart, error) {
	role, err := s.sessionRole(ctx, userID, strings.TrimSpace(b.Role))
	if err != nil {
		return platform.SessionStart{}, err
	}
	var node *store.Node
	if b.NodeID != "" {
		n, err := s.store.NodeOf(ctx, userID, b.NodeID)
		if err != nil {
			return platform.SessionStart{}, invalid([]FieldError{{Path: "node_id", Message: "没有这个节点"}}, "没有这个节点")
		}
		node = &n
	}
	rt := strings.TrimSpace(b.Runtime)
	if rt != "" && !slices.Contains(role.RuntimeList(), rt) {
		m := msg.T("这个岗位没有配置 {runtime}", "runtime", runtimes.Of(rt).Title)
		if runtimes.Of(rt).ID != rt {
			m = msg.T("没有这个 agent：{runtime}", "runtime", rt)
		}
		return platform.SessionStart{}, invalidField("runtime", m)
	}
	sessRT := rt
	if sessRT == "" {
		sessRT = role.Runtime
	}
	if node != nil && (rt != "" || len(role.RuntimeList()) == 1) {
		if why, err := s.nodeCannotRun(ctx, *node, sessRT); err != nil || why != nil {
			if err != nil {
				return platform.SessionStart{}, err
			}
			return platform.SessionStart{}, invalidField("node_id", *why)
		}
	}
	if err := checkSessionControls(role, sessRT, b.PermissionMode, b.Effort); err != nil {
		return platform.SessionStart{}, err
	}
	return platform.SessionStart{Role: role, Runtime: rt, Model: strings.TrimSpace(b.Model), PermissionMode: b.PermissionMode,
		Effort: strings.TrimSpace(b.Effort), NodeID: b.NodeID, Branch: strings.TrimSpace(b.Branch)}, nil
}

// nodeCannotRun says why a session of runtime cannot run on the node the user picked (nil when it
// can): see runtimeProblem.
func (s *Server) nodeCannotRun(ctx context.Context, n store.Node, runtime string) (*msg.Text, error) {
	rows, err := s.store.NodeRuntimes(ctx, []string{n.ID})
	if err != nil {
		return nil, err
	}
	return runtimeProblem(n, rows[n.ID], runtime), nil
}

// runtimeProblem says why runtime cannot run on node n whose CLI report is clis (nil when it can): a
// runtime that needs an isolated node on one that is not, or a daemon that reports its CLIs
// (at_node_runtimes) without that one installed and logged in. A daemon that never reported is
// not judged (the session waits for it as before).
func runtimeProblem(n store.Node, clis []store.NodeRuntime, runtime string) *msg.Text {
	rt := runtimes.Of(runtime)
	why := func(key string) *msg.Text {
		m := msg.T(key, "node", n.Name, "runtime", rt.Title)
		return &m
	}
	if !runtimes.RunsOn(rt.ID, n.Isolated, n.Isolation) {
		return why("节点 {node} 没有隔离运行，不能跑 {runtime}")
	}
	if len(clis) == 0 {
		return nil
	}
	i := slices.IndexFunc(clis, func(r store.NodeRuntime) bool { return r.Runtime == rt.ID })
	if i < 0 {
		return why("节点 {node} 上没有检测到 {runtime}")
	}
	switch r := clis[i]; {
	case !r.Installed:
		return why("节点 {node} 上没有安装 {runtime}")
	case r.Expired:
		return why("节点 {node} 上 {runtime} 的登录已过期")
	case r.Outdated():
		return why("节点 {node} 上 {runtime} 的版本过低，需要升级")
	case !r.Ready(time.Now()):
		return why("节点 {node} 上 {runtime} 没有登录")
	}
	return nil
}

// canRun reports, for the user's nodes, whether a node can run a runtime now: online and no
// runtimeProblem (the Team page's agentReadiness judges the same).
func (s *Server) canRun(ctx context.Context, nodes map[string]store.Node) (func(nodeID, runtime string) bool, error) {
	rows, err := s.store.NodeRuntimes(ctx, slices.Collect(maps.Keys(nodes)))
	if err != nil {
		return nil, err
	}
	return func(id, rt string) bool {
		n, ok := nodes[id]
		return ok && s.nodes.Status(id).Online && runtimeProblem(n, rows[id], rt) == nil
	}, nil
}

// checkSessionControls refuses a mode the session's runtime does not have, bypass on an ask role and
// an effort on a runtime without one (the effort level itself is the model's: the daemon checks).
func checkSessionControls(role store.Role, runtime, mode, effort string) error {
	rt := runtimes.Of(runtime)
	if mode != "" && (!slices.Contains(rt.Modes, mode) || (mode == "bypassPermissions" && role.PermissionMode == store.PermAsk)) {
		return invalid([]FieldError{{Path: "permission_mode", Message: "这个岗位的会话不能用这个权限模式"}}, "这个岗位的会话不能用这个权限模式")
	}
	if strings.TrimSpace(effort) != "" && !rt.Efforts {
		return invalid([]FieldError{{Path: "effort", Message: "这个运行时的思考强度写在模型里"}}, "这个运行时的思考强度写在模型里")
	}
	return nil
}

// sessionRole is the user's member role template named name (the first member role for ”).
func (s *Server) sessionRole(ctx context.Context, userID, name string) (store.Role, error) {
	roles, err := s.store.Roles(ctx, userID)
	if err != nil {
		return store.Role{}, err
	}
	for _, r := range roles {
		if r.Tier == "member" && (name == "" || r.Role == name) {
			return r, nil
		}
	}
	m := msg.T("没有这个岗位：{role}", "role", name)
	if name == "" {
		m = msg.T("团队里还没有成员岗位，先在设置里添加一个")
	}
	return store.Role{}, invalidField("role", m)
}

// createSessionProject stores the session; a name another project or session has gets a number.
func (s *Server) createSessionProject(ctx context.Context, userID, title, source string, repos []store.ProjectRepo, attachments []string) (store.Project, error) {
	np := store.NewProject{Repos: repos, WorkMode: "worktree", Kind: store.KindSession, Delivery: []byte(`{}`),
		TitleSource: source, Attachments: attachments, AttachmentTTL: s.cfg.AttachmentTTL}
	var row store.Project
	err := store.TryNumbered(title, func(name string) (err error) {
		np.Name = name
		row, err = s.store.CreateProject(ctx, userID, np)
		return err
	})
	if errors.Is(err, store.ErrConflict) {
		return store.Project{}, fail(http.StatusConflict, "project_exists", "同名的会话太多了，换个标题吧")
	}
	return row, err
}

// dedupeIDs drops repeated and empty ids, keeping the order.
func dedupeIDs(ids []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// refsOf: a session repository's branch is also its base (checked to exist when it is added).
func refsOf(in []SessionRepoRef) []RepoRef {
	out := make([]RepoRef, len(in))
	for i, r := range in {
		out[i] = r.RepoRef
		if b := strings.TrimSpace(r.Branch); b != "" {
			out[i].BaseBranch = b
		}
	}
	return out
}

// sessionRepos pairs the checked repositories (same order as the input) with their branches.
func sessionRepos(repos []store.ProjectRepo, in []SessionRepoRef) []platform.SessionRepo {
	out := make([]platform.SessionRepo, len(repos))
	for i, r := range repos {
		out[i] = platform.SessionRepo{Repo: r.Repo, Branch: strings.TrimSpace(in[i].Branch)}
	}
	return out
}

func (s *Server) setSessionRepos(ctx context.Context, in *sessionReposInput) (*projectOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	cur, err := s.store.ProjectOf(ctx, p.User.ID, in.PID)
	if err != nil || !cur.Session() {
		return nil, storeErr(orNotFound(err), "没有这个会话")
	}
	// Removing every repository is fine: the session goes on in its local folder.
	repos, err := s.checkRepos(ctx, p.User.ID, refsOf(in.Body.Repos), cur.Repos)
	if err != nil {
		return nil, err
	}
	row, err := s.store.SetProjectRepos(ctx, p.User.ID, in.PID, repos)
	if err != nil {
		return nil, storeErr(err, "没有这个会话")
	}
	added, removed := repoDiff(cur.Repos, sessionRepos(repos, in.Body.Repos))
	if err := s.hooks.SessionReposChanged(ctx, row.ID, added, removed); err != nil {
		return nil, err
	}
	s.events.User(ctx, p.User.ID, "project", map[string]any{"project_id": row.ID, "op": "update"})
	return &projectOutput{Body: s.projectView(row, s.deliveryDefault(ctx))}, nil
}

func orNotFound(err error) error {
	if err == nil {
		return store.ErrNotFound
	}
	return err
}

// repoDiff: the repositories in next and not in cur (with their branches), and the other way round.
func repoDiff(cur []store.ProjectRepo, next []platform.SessionRepo) ([]platform.SessionRepo, []string) {
	had := map[string]bool{}
	for _, r := range cur {
		had[strings.ToLower(r.Repo)] = true
	}
	keep := map[string]bool{}
	var added []platform.SessionRepo
	for _, r := range next {
		keep[strings.ToLower(r.Repo)] = true
		if !had[strings.ToLower(r.Repo)] {
			added = append(added, r)
		}
	}
	var removed []string
	for _, r := range cur {
		if !keep[strings.ToLower(r.Repo)] {
			removed = append(removed, r.Repo)
		}
	}
	return added, removed
}
