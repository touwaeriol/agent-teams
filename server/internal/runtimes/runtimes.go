// Package runtimes describes the agent runtimes an employee can run on (Claude Code, Codex…).
// Everything the control plane decides by runtime reads a capability here instead of comparing
// ids, so adding a runtime is one more entry in the registry (plus its daemon adapter and its
// session.open options block in the protocol).
package runtimes

import (
	"slices"
	"strings"
)

// ClaudeDefaultModel is the built-in model of Claude sessions (CLAUDE.md).
const ClaudeDefaultModel = "claude-opus-5-5"

// Runtime ids (protocol Runtime, at_roles.runtime, at_employees.runtime).
const (
	Claude      = "claude"
	Codex       = "codex"
	Antigravity = "antigravity"
)

// Runtime is what the control plane knows about one runtime.
type Runtime struct {
	ID    string
	Title string // shown in messages
	// YAMLType is the role's `type:` in the team YAML; TeamType is list_team's member type.
	YAMLType string
	TeamType string
	// DefaultModel is the last resort when no level names a model; "" leaves the choice to the
	// runtime itself (the daemon then leaves the model out).
	DefaultModel string
	// SlashCommands: the runtime runs "/name" text as a command (passthrough commands, session
	// init command list). Without it only prompt templates work.
	SlashCommands bool
	// LiveModeSwitch: a live session can change its permission mode, model and effort
	// (session.set_mode; a session's controls, #53).
	LiveModeSwitch bool
	// ModeSwitchNow: set_mode is in force at once (Claude: setPermissionMode); without it the
	// change applies from the next turn (Codex turn/start, Antigravity's permission answers).
	// The thread auto-approve switch only goes to these runtimes.
	ModeSwitchNow bool
	// Modes are the session.set_mode permission modes a session's user may pick, in menu order
	// ("auto" is shown only when the model supports it; "bypassPermissions" only when the role
	// lets the employee skip permission prompts).
	Modes []string
	// Efforts: the runtime has a thinking effort apart from the model id.
	Efforts bool
	// RoleEffort: without a session's pick the project's thread effort, then the role's, apply
	// (Claude, Antigravity); otherwise only an effort picked in a session's controls does (Codex).
	RoleEffort bool
	// DefaultEfforts are the effort levels offered when the daemon reported none for the model.
	DefaultEfforts []string
	// EffortFeature: the hello feature a daemon needs to apply the effort ('' = any daemon with
	// session controls); on other daemons a session has no effort to pick.
	EffortFeature string
	// NeedsIsolation: may only run on nodes that isolate it (agent_user or isolated,
	// architecture.md §10.3), because the runtime cannot be held to the platform's tool policy.
	NeedsIsolation bool
	// NeedsHelloReady: may only run on nodes whose hello reports the runtime installed and logged
	// in (it has no node.usage report to tell whether it is logged in).
	NeedsHelloReady bool
	// BuiltinTools is how far a role's builtin_tools reaches the runtime (#96): BuiltinFull picks
	// any built-in tool by name, BuiltinFeatures only switches whole features on and off,
	// BuiltinNone cannot narrow them (everything stays on).
	BuiltinTools string
	// ToolNames are the names a role's builtin_tools may list for the runtime: its built-in tools
	// (Claude) or its feature switches (Codex); empty for BuiltinNone.
	ToolNames []string
	// NativeSkills: the daemon loads the role's skills (session.open skills) natively (a plugin or
	// a skills directory) on daemons with the agent_spec feature; no skill text in the instructions.
	NativeSkills bool
	// ForeignModels are prefixes of model ids that obviously belong to another runtime (a task
	// bound to a model goes only to runtimes that can run it, #93).
	ForeignModels []string
}

// Runs reports whether the runtime can plausibly run model: nothing about it names another
// runtime's family (models are typed by hand; there is no list to check them against).
func (r Runtime) Runs(model string) bool {
	m := strings.ToLower(model)
	for _, p := range r.ForeignModels {
		if strings.HasPrefix(m, p) {
			return false
		}
	}
	return true
}

// Built-in tool support levels (Runtime.BuiltinTools).
const (
	BuiltinFull     = "full"
	BuiltinFeatures = "features"
	BuiltinNone     = "none"
)

// order is the registry's display order; the first entry is the default runtime.
var order = []Runtime{
	{ID: Claude, Title: "Claude Code", YAMLType: "claude_code", TeamType: "claude_code", DefaultModel: ClaudeDefaultModel,
		SlashCommands: true, LiveModeSwitch: true, ModeSwitchNow: true, Efforts: true, RoleEffort: true,
		Modes:        []string{"auto", "default", "acceptEdits", "plan", "bypassPermissions"},
		BuiltinTools: BuiltinFull, NativeSkills: true,
		ForeignModels: []string{"gpt-", "o1", "o3", "o4", "codex", "gemini"},
		// From the SDK's BUILTIN_TOOL_NAMES (claude-agent-sdk 0.3.325 sdk.d.ts): the ones a role may
		// sensibly pick (no MultiEdit or Task there: Agent is the subagent tool).
		ToolNames: []string{"Read", "Glob", "Grep", "Edit", "Write", "NotebookEdit", "Bash", "WebFetch", "WebSearch", "Agent",
			"Skill", "TodoWrite", "AskUserQuestion", "EnterPlanMode", "ExitPlanMode", "ToolSearch", "LSP", "Monitor",
			"TaskCreate", "TaskGet", "TaskList", "TaskUpdate", "TaskStop", "CronCreate", "CronDelete", "CronList",
			"ScheduleWakeup", "EnterWorktree", "ExitWorktree", "ListMcpResourcesTool", "ReadMcpResourceTool"}},
	// Codex: auto = workspace-write + on-request with approvals reviewed by its auto_review subagent.
	{ID: Codex, Title: "Codex", YAMLType: "codex", TeamType: "codex", NeedsIsolation: true, LiveModeSwitch: true, Efforts: true,
		Modes:        []string{"auto", "default", "bypassPermissions"},
		BuiltinTools: BuiltinFeatures, NativeSkills: true, // thread/start config: features.<name>, web_search, agents.enabled
		ForeignModels: []string{"claude", "opus", "sonnet", "haiku", "fable", "gemini"},
		ToolNames:     []string{"shell_tool", "unified_exec", "view_image", "web_search", "agents", "update_plan", "image_generation", "js_repl"}},
	// Google Antigravity CLI (agy acp); agy picks the model when none is set, and it has no usage
	// API. Every tier may pick it, as every runtime: what a runtime cannot hold a coordinator or a
	// lead to natively is only shown as a caveat on the role (web lib/runtimes.ts), never emulated.
	// Its effort is ACP's thought_level config option (the levels session.opened reports per model,
	// else DefaultEfforts); only daemons with agent_spec get it (session.open antigravity.effort).
	{ID: Antigravity, Title: "Antigravity", YAMLType: "antigravity", TeamType: "antigravity", NeedsIsolation: true,
		NeedsHelloReady: true, LiveModeSwitch: true, Modes: []string{"default", "bypassPermissions"},
		Efforts: true, RoleEffort: true, DefaultEfforts: []string{"low", "medium", "high", "xhigh"},
		EffortFeature: "agent_spec",
		// agy has no built-in tool list for its main agent (its deny rules are per action).
		BuiltinTools: BuiltinNone, NativeSkills: true},
}

var byID = func() map[string]Runtime {
	m := make(map[string]Runtime, len(order))
	for _, r := range order {
		m[r.ID] = r
	}
	return m
}()

// effortLevels are every thinking effort level, lowest first.
var effortLevels = []string{"low", "medium", "high", "xhigh", "max"}

// RoleEfforts are the effort levels a role, a project pick or a switch may give the runtime (#151):
// none when it takes no role effort (Codex: only a session's own pick), its DefaultEfforts when it
// has a shorter menu (Antigravity), else every level.
func (r Runtime) RoleEfforts() []string {
	switch {
	case !r.RoleEffort:
		return nil
	case len(r.DefaultEfforts) > 0:
		return r.DefaultEfforts
	}
	return effortLevels
}

// TakesEffort reports whether the runtime runs a role effort of level e ("" = none: always).
func (r Runtime) TakesEffort(e string) bool { return e == "" || slices.Contains(r.RoleEfforts(), e) }

// Default is the runtime of a role or employee that names none.
func Default() Runtime { return order[0] }

// Get looks a runtime up by id.
func Get(id string) (Runtime, bool) {
	r, ok := byID[id]
	return r, ok
}

// Of is the runtime with this id; "" or an unknown id is the default runtime.
func Of(id string) Runtime {
	if r, ok := byID[id]; ok {
		return r
	}
	return Default()
}

// Valid reports whether id names a registered runtime.
func Valid(id string) bool {
	_, ok := byID[id]
	return ok
}

// All lists the registered runtimes in display order.
func All() []Runtime { return append([]Runtime(nil), order...) }

// IDs lists the registered runtime ids in display order.
func IDs() []string {
	out := make([]string, len(order))
	for i, r := range order {
		out[i] = r.ID
	}
	return out
}

// FromYAMLType maps a team-YAML `type:` to a runtime id: "" and unknown types are the default
// runtime, and a bare runtime id is accepted too.
func FromYAMLType(t string) string {
	for _, r := range order {
		if t == r.YAMLType || t == r.ID {
			return r.ID
		}
	}
	return Default().ID
}

// Isolated reports whether a node with these settings may run runtimes that need isolation.
func Isolated(isolatedFlag bool, isolation string) bool {
	return isolatedFlag || isolation == "agent_user"
}

// RunsOn reports whether runtime id may run on a node with these isolation settings.
func RunsOn(id string, isolatedFlag bool, isolation string) bool {
	return !Of(id).NeedsIsolation || Isolated(isolatedFlag, isolation)
}

// RuntimeInfo is what the web shows of a runtime's support (the roles API's runtimes): how far
// builtin_tools reaches it, the names it offers and whether skills load natively.
type RuntimeInfo struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	BuiltinTools string   `json:"builtin_tools" enum:"full,features,none" doc:"full: any built-in tool by name; features: whole feature switches only; none: builtin_tools cannot narrow it"`
	ToolNames    []string `json:"tool_names" doc:"Names builtin_tools may list for this runtime (Claude tools, Codex feature switches)"`
	NativeSkills bool     `json:"native_skills" doc:"Skills load natively (plugin / skills directory) on daemons with agent_spec"`
}

// Infos lists every runtime's RuntimeInfo in display order.
func Infos() []RuntimeInfo {
	out := make([]RuntimeInfo, len(order))
	for i, r := range order {
		out[i] = RuntimeInfo{ID: r.ID, Title: r.Title, BuiltinTools: r.BuiltinTools, ToolNames: append([]string{}, r.ToolNames...),
			NativeSkills: r.NativeSkills}
	}
	return out
}
