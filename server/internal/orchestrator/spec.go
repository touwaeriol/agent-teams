package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Built-in tool sets (architecture.md §6.1).
var (
	leadTools   = []string{"Read", "Glob", "Grep", "Bash"}
	memberTools = []string{"Read", "Glob", "Grep", "Edit", "Write", "Bash"}
	// chatTools talk to the user through the chat (§6.6): TodoWrite is the live checklist,
	// AskUserQuestion becomes the platform question card. Every tier has them.
	chatTools = []string{"TodoWrite", "AskUserQuestion"}
	// planTools let a writing member plan first; the plan shows as a card (approval for ask roles).
	planTools         = []string{"EnterPlanMode", "ExitPlanMode"}
	writeTools        = []string{"Edit", "Write", "NotebookEdit", "MultiEdit"}
	coordinatorDeny   = []string{"Bash", "Edit", "Write", "MultiEdit", "NotebookEdit", "Read", "Glob", "Grep", "WebFetch", "WebSearch", "Task"}
	readOnlyBashAllow = []string{"git log", "git diff", "git show", "git status", "git rev-parse", "git ls-files", "git blame",
		"git merge-base", "git branch:list", "git tag:list", "git remote:list", "git remote get-url", "git remote show",
		"git fetch:fetch", "git ls-remote:fetch", "git reflog:reflog", "git describe", "git shortlog", "git show-ref",
		"git for-each-ref", "git name-rev", "git rev-list", "git cat-file", "git count-objects", "git stash list", "git worktree list",
		"gh pr view", "gh pr diff", "gh pr checks", "gh pr list", "gh pr status",
		"gh pr create", "gh pr comment", "gh pr review", "gh pr edit", "gh issue", "gh run list", "gh run view",
		"gh workflow list", "gh workflow view", "gh repo view", "gh search", "gh release list", "gh release view", "gh auth status"}
	readOnlyDenyFlags = []string{"--output", "-o", "--ext-diff", "--textconv", "--filters", "-c", "--exec-path", "--git-dir", "--work-tree", "--upload-pack"}
)

// ProtectedRefsEnv names the branches an employee may not push, space separated (read by the pre-push hook).
const ProtectedRefsEnv = "AT_PROTECTED_REFS"

// Paths are an employee's directory and branch on the node (relative to the node root).
// The directory holds one checkout per project repository, named owner__name (RepoCwd).
type Paths struct {
	Cwd    string
	Branch string
}

// PathsOf computes where an employee works (architecture.md §8.1).
func PathsOf(e core.Employee, t *core.Thread) Paths {
	root := path.Join("projects", e.ProjectID)
	switch {
	case e.Tier == "coordinator" || t == nil:
		return Paths{Cwd: path.Join(root, "coordinator")}
	case e.Tier == "lead":
		return Paths{Cwd: path.Join(root, "threads", fmt.Sprint(t.No), "lead"), Branch: t.Branch}
	case e.IsRun(): // a sub-agent run: its own worktree and branch
		// a read-only run checks its base out on a local branch of the same name it never pushes
		return Paths{Cwd: path.Join(root, "threads", fmt.Sprint(t.No), "agent", e.Run.Handle), Branch: RunBranch(t.No, e.Run.Handle)}
	}
	return Paths{Cwd: path.Join(root, "threads", fmt.Sprint(t.No), e.Name), Branch: MemberBranch(t.No, e.Name)}
}

// RepoCwd is the employee's checkout of one repository.
func (p Paths) RepoCwd(slug string) string { return path.Join(p.Cwd, ghops.Dir(slug)) }

// SharedDir is the node's shared clone of a repository that worktrees hang off (worktree mode).
func SharedDir(projectID, slug string) string {
	return path.Join("projects", projectID, "repos", ghops.Dir(slug))
}

// LegacySharedDir is the single shared clone of projects from before multi-repository support.
func LegacySharedDir(projectID string) string { return path.Join("projects", projectID, "repo") }

// sharedGitDirs are the .git directories of the shared clones a sandboxed member writes commits into.
func sharedGitDirs(projectID string, repos []string) []string {
	out := make([]string, 0, len(repos))
	for _, slug := range repos {
		out = append(out, path.Join(SharedDir(projectID, slug), ".git"))
	}
	return out
}

// RunBranch is a sub-agent run's one-off branch thread/<no>/agent/a<n>.
func RunBranch(threadNo int, handle string) string { return MemberBranch(threadNo, "agent/"+handle) }

// MemberBranch is a member's branch thread/<no>/<name>.
func MemberBranch(threadNo int, name string) string {
	return fmt.Sprintf("thread/%d/%s", threadNo, name)
}

// A session's capabilities come from its role, whatever the tier: platform_only (the coordinator's
// default), read_only (the lead's default; a session's employee has none) or else a writer.

// platformOnly reports whether the employee keeps to platform tools: no built-in file or command
// tools, no repository credentials.
func platformOnly(e core.Employee) bool { return e.Spec.PlatformOnly != nil && *e.Spec.PlatformOnly }

// readOnly reports whether the employee gets the read-only policy; platform_only wins over it.
func readOnly(e core.Employee) bool {
	return !platformOnly(e) && e.Spec.ReadOnly != nil && *e.Spec.ReadOnly
}

// Writer reports whether the employee writes files and runs commands: neither platform-only nor read-only.
func Writer(e core.Employee) bool { return !platformOnly(e) && !readOnly(e) }

// Bypass reports whether a writer runs without permission prompts (§9): every writer whose role
// is not ask (bypass, and the pre-00097 auto), on any node.
func Bypass(e core.Employee) bool { return Writer(e) && e.Spec.PermissionMode != store.PermAsk }

// soloTools are the platform tools of a session's employee: talking to the user and publishing
// files. The team tools of a lead (tasks, merge queue, PRs, other threads, memory, schedules) do
// not exist in a session.
var soloTools = []string{"ask_user", "close_question", "tell_user", "notify_user", "set_status", "publish_file", "publish_deliverable",
	"read_deliverable", "list_deliverables"}

// platformTools are the platform tools an employee's (or a run's) session gets.
func platformTools(e core.Employee) ([]protocol.PlatformToolSpec, error) {
	flags := []string{}
	if e.Spec.CanDelegate && !e.IsRun() {
		flags = append(flags, "can_delegate")
	}
	if e.IsRun() {
		flags = append(flags, "agent_run")
	}
	tools, err := protocol.PlatformTools(protocol.Tier(e.Tier), flags...)
	only := map[bool][]string{true: soloTools}[e.Spec.Solo]
	if e.IsRun() {
		only = RunTools
	}
	if err != nil || only == nil {
		return tools, err
	}
	return slices.DeleteFunc(tools, func(t protocol.PlatformToolSpec) bool { return !slices.Contains(only, t.Name) }), nil
}

// ClaudeMode is the Claude permission mode a writing member opens in: bypassPermissions,
// or default for ask roles (every non-read tool goes through canUseTool).
func ClaudeMode(e core.Employee) string {
	if Bypass(e) {
		return "bypassPermissions"
	}
	return "default"
}

// sessionInput is everything buildOpen needs.
type sessionInput struct {
	emp      core.Employee
	thread   *core.Thread
	project  store.Project
	node     store.Node
	sess     core.AgentSession
	prepare  []string
	first    *protocol.FirstMessage
	resume   *protocol.ResumeRef
	system   string
	rules    []string
	hasRepo  bool     // the project binds a repository, even one without a connection (re-attached later)
	repos    []string // repository slugs checked out under the employee's directory
	protRefs []string
	gitHosts []protocol.SessionOpenGitHostsElem // standalone repositories' hosts (git-repos.md §5)
	window   *int                               // the context window the employee's last session of the runtime reported
	// controls: the node's daemon has session_controls (#53), so a session's employee opens in the
	// mode picked in the session (Claude: auto). Older daemons get the role's mode as before.
	controls bool
	// agentSpec: the node's daemon has agent_spec (#96): session.open carries the AgentSpec and,
	// once the session's mode is recorded, no legacy block (agentOpen).
	agentSpec bool
}

// buildOpen renders session.open for an employee.
func buildOpen(in sessionInput) (protocol.SessionOpen, error) {
	tools, err := platformTools(in.emp)
	if err != nil {
		return protocol.SessionOpen{}, err
	}
	gitCreds := in.hasRepo && !platformOnly(in.emp)
	open := protocol.SessionOpen{SessionID: protocol.SessionID(in.sess.ID), OpenGen: protocol.OpenGen(in.sess.OpenGen),
		Employee: employeeRef(in.emp, in.thread), Runtime: protocol.Runtime(in.emp.Runtime), Cwd: protocol.RelPath(in.sess.Cwd),
		PlatformTools: tools, Env: protocol.SessionOpenEnv{"LANG": "C.UTF-8"}, GitCredentials: &gitCreds,
		FirstMessage: in.first, Resume: in.resume, Context: sessionContext(in.emp.Spec, in.window)}
	if gitCreds {
		open.GitHosts = in.gitHosts
	}
	if gitCreds && len(in.protRefs) > 0 {
		// The platform pre-push hook refuses these (architecture.md §8.1), whatever the runtime.
		open.Env[ProtectedRefsEnv] = strings.Join(in.protRefs, " ")
	}
	setPrepare(&open, in.prepare)
	// Legacy: the per-runtime block, still built for every daemon (it records the session's mode);
	// only sent to daemons without agent_spec. Remove once every node has it.
	runtimeOptions[runtimes.Of(in.emp.Runtime).ID](&open, in)
	if in.agentSpec {
		a := buildAgentSpec(in)
		open.Agent = &a
	}
	return open, nil
}

// runtimeOptions fills session.open's options block of each runtime (one entry per runtime in
// the registry; TestRuntimeOptionsCoverRegistry).
var runtimeOptions = map[string]func(*protocol.SessionOpen, sessionInput){
	runtimes.Claude: func(open *protocol.SessionOpen, in sessionInput) { c := claudeOptions(in); open.Claude = &c },
	runtimes.Codex:  func(open *protocol.SessionOpen, in sessionInput) { c := codexOptions(in); open.Codex = &c },
	runtimes.Antigravity: func(open *protocol.SessionOpen, in sessionInput) {
		a := antigravityOptions(in)
		open.Antigravity = &a
	},
}

// setPrepare names the git.prepare jobs session.open waits for (first one in prepare for older daemons).
func setPrepare(open *protocol.SessionOpen, jobs []string) {
	if len(jobs) == 0 {
		return
	}
	first := protocol.JobID(jobs[0])
	open.Prepare = &first
	open.PrepareJobs = make([]protocol.JobID, len(jobs))
	for i, j := range jobs {
		open.PrepareJobs[i] = protocol.JobID(j)
	}
}

func employeeRef(e core.Employee, t *core.Thread) protocol.EmployeeRef {
	role := e.Role
	scope := protocol.EmployeeRefScopeThread
	if e.ThreadID == nil {
		scope = protocol.EmployeeRefScopeProject // the coordinator and the project members
	}
	ref := protocol.EmployeeRef{Name: e.Name, ProjectID: e.ProjectID, Role: &role, Tier: protocol.Tier(e.Tier), Scope: &scope}
	if t != nil {
		no := t.No
		ref.ThreadNo = &no
	}
	return ref
}

// effort is the effort the employee's sessions run: a coordinator or lead its pin's (the
// coordinator's mirrors the project's coordinator_pick; a lead's is the user's switch, or lead_pick
// when its thread opened), else the project's coordinator_pick / lead_pick; a session's employee the effort its user picked in the session, then
// lead_pick's; then the role's. Members and runs take no project effort.
func effort(e core.Employee, p store.Project) string {
	switch {
	case e.Spec.Solo:
		return firstNonEmpty(e.SessionEffort, taken(e, p.LeadPick.Effort), e.Spec.Effort)
	case core.LeadTier(e.Tier) && e.PinAgent != nil:
		return firstNonEmpty(taken(e, e.PinAgent.Effort), e.Spec.Effort)
	case e.Tier == "coordinator":
		return firstNonEmpty(taken(e, p.CoordinatorPick.Effort), e.Spec.Effort)
	case e.Tier == "lead":
		return firstNonEmpty(taken(e, p.LeadPick.Effort), e.Spec.Effort)
	}
	return e.Spec.Effort
}

// taken is a picked effort the employee's runtime runs as a role effort, else "" (Codex takes
// none, Antigravity only its levels: an auto lead_pick's effort reaches the runtimes that take it).
func taken(e core.Employee, level string) string {
	if !runtimes.Of(e.Runtime).TakesEffort(level) {
		return ""
	}
	return level
}

// shownEffort is the effort GET /model shows: what the runtime runs (” for one without role
// effort, whatever the role says).
func shownEffort(e core.Employee, p store.Project) string {
	if !runtimes.Of(e.Runtime).RoleEffort {
		return ""
	}
	return effort(e, p)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func claudeOptions(in sessionInput) protocol.ClaudeSessionOptions {
	e := in.emp
	system := in.system
	c := protocol.ClaudeSessionOptions{Model: core.Model(e, in.project), SystemAppend: &system, SettingSources: []string{},
		AllowedTools: []string{"mcp__platform__*"}}
	if eff := effort(e, in.project); eff != "" {
		c.Effort = &eff
	}
	if e.Spec.MaxTurns != nil {
		c.MaxTurns = e.Spec.MaxTurns
	}
	switch {
	case platformOnly(e):
		coordinatorClaude(&c)
	case readOnly(e):
		readOnlyClaude(&c, in)
	default:
		memberClaude(&c, in)
	}
	return c
}

func coordinatorClaude(c *protocol.ClaudeSessionOptions) {
	t := true
	c.Tools = slices.Clone(chatTools)
	c.DisallowedTools = coordinatorDeny
	c.PermissionMode = "dontAsk"
	c.DenyNonPlatformTools = &t
}

// FeatureMemoryFiles is the hello feature of daemons that let a platform-only or read-only session
// use the file tools inside the memory directories (claude.memory_files).
const FeatureMemoryFiles = "memory_files"

// memoryFileTools are the file tools a platform-only or read-only session keeps for the memory
// directories of the shared folder; the daemon refuses them anywhere else.
var memoryFileTools = []string{"Read", "Glob", "Grep", "Edit", "Write"}

// allowMemoryFiles lets a platform-only or read-only Claude session edit the memory files itself
// (writers can already); the daemon's PreToolUse hook keeps the tools inside .memory/.
func allowMemoryFiles(e core.Employee, c *protocol.ClaudeSessionOptions) {
	if c == nil || Writer(e) {
		return
	}
	t := true
	c.MemoryFiles = &t
	c.Tools = mergeLists(c.Tools, memoryFileTools)
	c.AllowedTools = mergeLists(c.AllowedTools, memoryFileTools)
	// Lift only the platform's own denials: a tool the role itself disallows stays off.
	c.DisallowedTools = slices.DeleteFunc(slices.Clone(c.DisallowedTools), func(t string) bool {
		return slices.Contains(memoryFileTools, t) && !slices.Contains(e.Spec.DisallowedTools, t)
	})
}

func readOnlyClaude(c *protocol.ClaudeSessionOptions, in sessionInput) {
	t := true
	c.Tools = mergeLists(leadTools, chatTools)
	c.DisallowedTools = mergeLists(writeTools, in.emp.Spec.DisallowedTools)
	c.PermissionMode = "dontAsk"
	c.ReadOnly = &t
	c.BashPolicy = &protocol.BashPolicy{Mode: "argv", Allow: readOnlyBashAllow, DenyFlags: readOnlyDenyFlags, DenyMetachar: &t}
	c.Sandbox = &protocol.SandboxPolicy{Enabled: in.node.Isolation != "none", WritePaths: []string{}}
	c.ProtectedRefs = in.protRefs
	// dontAsk denies whatever is not pre-approved: the read tools are allowed here,
	// Bash is narrowed further by bash_policy in the daemon's PreToolUse hook.
	c.AllowedTools = mergeLists(c.AllowedTools, leadTools, chatTools, in.emp.Spec.AllowedTools, in.rules)
}

func memberClaude(c *protocol.ClaudeSessionOptions, in sessionInput) {
	e := in.emp
	c.Tools = mergeLists(memberTools, chatTools, planTools)
	c.AllowedTools = mergeLists(c.AllowedTools, e.Spec.AllowedTools, in.rules)
	c.DisallowedTools = mergeLists(e.Spec.DisallowedTools)
	c.PermissionMode = protocol.PermissionMode(ClaudeMode(e))
	c.ProtectedRefs = in.protRefs
	if c.PermissionMode == "bypassPermissions" {
		t := true
		c.AllowDangerouslySkipPermissions = &t
	}
	if e.Spec.Solo && in.controls {
		soloClaude(c, e)
	}
	if in.node.Isolation == "sandbox" {
		c.Sandbox = &protocol.SandboxPolicy{Enabled: true, WritePaths: []string{"."},
			ExtraWritePaths: sharedGitDirs(e.ProjectID, in.repos)}
	}
}

func codexOptions(in sessionInput) protocol.CodexSessionOptions {
	e := in.emp
	dev := in.system
	c := protocol.CodexSessionOptions{Model: core.Model(e, in.project), DeveloperInstructions: &dev, Sandbox: "read-only", ApprovalPolicy: "never"}
	switch {
	case !Writer(e): // a platform-only session writes no files either
	case Bypass(e):
		c.Sandbox = "danger-full-access"
	default:
		c.Sandbox, c.ApprovalPolicy = "workspace-write", "untrusted"
		cfg, _ := json.Marshal(map[string]any{"sandbox_workspace_write": map[string]any{
			"writable_roots": sharedGitDirs(e.ProjectID, in.repos), "network_access": true}})
		raw := json.RawMessage(cfg)
		c.Config = &raw
	}
	if e.Spec.Solo && !readOnly(e) && in.controls {
		soloCodex(&c, e, writableRoots(e, in.repos))
	}
	return c
}

// writableRoots is the workspace-write config of a Codex employee: the shared clones' .git
// directories it commits into, with network access.
func writableRoots(e core.Employee, repos []string) json.RawMessage {
	cfg, _ := json.Marshal(map[string]any{"sandbox_workspace_write": map[string]any{
		"writable_roots": sharedGitDirs(e.ProjectID, repos), "network_access": true}})
	return cfg
}

// antigravityOptions: read-only roles get read_only (agy's own deny rules: no
// writing tools, no web; commands are not restricted) with permission requests allowed by the
// daemon, as bypass members; ask members forward them as approval.request.
func antigravityOptions(in sessionInput) protocol.AntigravitySessionOptions {
	e := in.emp
	system := in.system
	a := protocol.AntigravitySessionOptions{Model: core.Model(e, in.project), SystemAppend: &system,
		Approval: protocol.AntigravitySessionOptionsApprovalAsk}
	switch {
	case readOnly(e):
		// Only agy's own deny rules (read_only: no file writes, no web); no command filter, no cards.
		a.ReadOnly, a.Approval = true, protocol.AntigravitySessionOptionsApprovalAuto
	case Bypass(e) || platformOnly(e): // the daemon refuses a platform-only session's every non-platform tool, so no cards
		a.Approval = protocol.AntigravitySessionOptionsApprovalAuto
	}
	if e.Spec.Solo && !readOnly(e) && in.controls {
		soloAntigravity(&a, e)
	}
	return a
}

// textInstructions is the instructions field of a runtime without skill or plugin loading
// (Codex developer_instructions, Antigravity system_append): skills and plugin commands are
// appended there as text. nil for Claude.
func textInstructions(open *protocol.SessionOpen) **string {
	switch {
	case open.Codex != nil:
		return &open.Codex.DeveloperInstructions
	case open.Antigravity != nil:
		return &open.Antigravity.SystemAppend
	}
	return nil
}

func appendInstructions(field **string, text string) {
	cur := ""
	if *field != nil {
		cur = **field
	}
	cur += text
	*field = &cur
}

func mergeLists(lists ...[]string) []string {
	out := []string{}
	for _, l := range lists {
		for _, v := range l {
			if v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out
}

// ToolsAllowed checks the init tool list of a session against its role (§10.2 third line of
// defence). memoryFiles: the session may have the memory file tools (claude.memory_files; the
// daemon keeps them inside .memory/).
func ToolsAllowed(e core.Employee, tools []string, memoryFiles bool) (bool, string) {
	for _, t := range tools {
		if memoryFiles && slices.Contains(memoryFileTools, t) {
			continue
		}
		if platformOnly(e) && !strings.HasPrefix(t, "mcp__platform__") && !slices.Contains(chatTools, t) && !roleTool(e, t) {
			return false, t
		}
		if readOnly(e) && slices.Contains(writeTools, t) {
			return false, t
		}
	}
	return true, ""
}

// roleTool reports whether a tool is the role's own, which a platform-only session keeps (as the
// daemon's hook does): the Skill tool with skills, and the tools of its MCP servers (mcp__<name>__…).
func roleTool(e core.Employee, t string) bool {
	if t == skillTool {
		return len(e.Spec.Skills) > 0
	}
	return slices.ContainsFunc(e.Spec.McpServers, func(name string) bool { return strings.HasPrefix(t, "mcp__"+name+"__") })
}

// MemoryFilesOn reports whether a session reporting tools may have the memory file tools among
// them: only asked (of its node's daemon, which keeps them inside the memory directories) when a
// platform-only or read-only session reports one.
func MemoryFilesOn(ctx context.Context, q core.DB, e core.Employee, s core.AgentSession, tools []string) (bool, error) {
	if s.NodeID == nil || Writer(e) || !slices.ContainsFunc(tools, isMemoryFileTool) {
		return false, nil
	}
	return core.NodeHasFeature(ctx, q, *s.NodeID, FeatureMemoryFiles)
}

func isMemoryFileTool(t string) bool { return slices.Contains(memoryFileTools, t) }
