package store

import (
	"context"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
)

// Look is an employee's appearance; outfit/accessory are keys of the layout's looks.
type Look struct {
	Color     string  `json:"color"`
	Outfit    string  `json:"outfit"`
	Accessory string  `json:"accessory"`
	Hair      *string `json:"hair" nullable:"true"`
}

// Permission modes of a role (at_roles.permission_mode).
// bypass (the default) runs without permission prompts on any node; ask asks for every
// non-read tool. "auto" existed before 00097 and is read as bypass.
const (
	PermBypass     = "bypass"
	PermAsk        = "ask"
	PermLegacyAuto = "auto"
)

// Role is a role template (at_roles, user level). JSON tags are the RoleView of api.md.
type Role struct {
	ID    string `json:"id"`
	Tier  string `json:"tier" enum:"coordinator,lead,member"`
	Role  string `json:"role"`
	Title string `json:"title"`
	// Agents is the role's list of agent configurations (#70); the fields below it (runtime,
	// runtimes, models, model, node_ids) are derived from its enabled entries for older clients
	// and snapshots (roles.Normalize), and a client that sends no agents gets them built from
	// those fields. AgentList reads either form.
	Agents          []RoleAgent       `json:"agents" required:"false" gorm:"serializer:jsonb" doc:"The role's agent configurations in display order (runtime, model, candidate nodes, on/off; the same runtime may appear several times). Each new session takes the (agent, node) pair with the lowest load score (used quota plus live sessions) over the enabled ones; the order only breaks ties. Omitted on PUT: built from runtime/runtimes/models/model/node_ids. At least one must be enabled"`
	Runtime         string            `json:"runtime" enum:"claude,codex,antigravity" doc:"Derived: the first enabled agent's runtime"`
	Runtimes        []string          `json:"runtimes,omitempty" enum:"claude,codex,antigravity" gorm:"serializer:pgtext" doc:"Derived: the enabled agents' runtimes, each once, in order (legacy input: every runtime the role may run on; empty = [runtime])"`
	Models          map[string]string `json:"models,omitempty" nullable:"true" gorm:"serializer:jsonb" doc:"Derived: the model of each further runtime (runtimes[1:]) by runtime id, from its first enabled agent; model is the first runtime's"`
	RetiredCount    int               `json:"count,omitempty" hidden:"true" gorm:"-"` // older clients still send the retired headcount: accepted, never read or written
	NodeIDs         []string          `json:"node_ids" gorm:"column:node_ids;serializer:pgtext" doc:"Derived: the union of the enabled agents' nodes ([] when one of them may run on any node). Legacy input: the candidate nodes of every runtime"`
	Description     string            `json:"description"`
	Instructions    string            `json:"instructions"`
	Model           string            `json:"model" doc:"Derived: the first enabled agent's model (legacy input: the model of runtime)"`
	Effort          string            `json:"effort"`
	PermissionMode  string            `json:"permission_mode,omitempty" enum:"bypass,ask" doc:"bypass (default): the role's sessions run without permission prompts on any node; ask: every non-read tool asks (lead or user, per the project's approval routing). Any tier"`
	CanDelegate     bool              `json:"can_delegate"`
	ReadOnly        *bool             `json:"read_only,omitempty" nullable:"true" doc:"Read-only role (the lead by default): its sessions get no write tools (the runtime's own read-only mode) and never push. Omitted: false"`
	PlatformOnly    *bool             `json:"platform_only,omitempty" nullable:"true" doc:"Platform tools only: no built-in file or command tools, no repository credentials (the coordinator's default). Omitted: false"`
	AllowedTools    []string          `json:"allowed_tools" gorm:"serializer:pgtext"`
	DisallowedTools []string          `json:"disallowed_tools" gorm:"serializer:pgtext"`
	BuiltinTools    BuiltinTools      `json:"builtin_tools" required:"false" gorm:"serializer:jsonb" doc:"Which of the runtime's built-in tools the role's writing sessions get (all: every one; allow: only tools; deny: all but tools). The coordinator and read-only sessions keep their fixed tool sets. Omitted on PUT: all"`
	Sandbox         string            `json:"sandbox"`
	MaxTurns        *int              `json:"max_turns" nullable:"true"`
	TaskKinds       []string          `json:"task_kinds" gorm:"serializer:pgtext"`
	Look            Look              `json:"look" gorm:"serializer:jsonb"`
	Skills          []string          `json:"skills" gorm:"serializer:pgtext" doc:"Skill names (built-in or uploaded) the role's sessions load"`
	McpServers      []string          `json:"mcp_servers" gorm:"serializer:pgtext" doc:"Names of the user's MCP servers (/api/mcp-servers) the role's sessions bring (any tier)"`
	Servers         []string          `json:"servers" gorm:"serializer:pgtext" doc:"Names of the user's remote servers (/api/servers) the role's employees may reach (any tier). Projects take them at creation and on POST /api/servers/apply-roles"`
	HiddenCommands  []string          `json:"hidden_commands,omitempty" gorm:"serializer:pgtext" doc:"Platform commands (model, status…) the role's chats do not offer"`
	Commands        []CustomCommand   `json:"commands,omitempty" gorm:"serializer:jsonb" doc:"The role's own slash commands"`
	Sort            int               `json:"sort" doc:"Display order; PUT uses the position in the list"`
	// CompactAtTokens is the auto-compaction threshold (#157); null inherits the user's default
	// (UserCompactDefaults), and with none set the runtime compacts at its own default.
	CompactAtTokens *int   `json:"compact_at_tokens" required:"false" nullable:"true" doc:"The runtime compacts the session by itself once its context reaches this many tokens (100000–10000000; capped by the runtime at what the model allows). Null: the user's default (defaults.compact_at_tokens), then the runtime's default"`
	CompactFocus    string `json:"compact_focus" doc:"What a compaction must keep, added to its instructions"`
	// Retired session settings older clients still send (#157): accepted, never read or written.
	RetiredContextLimit *int `json:"context_limit,omitempty" hidden:"true" gorm:"-"`
	RetiredBetweenPct   *int `json:"compact_between_pct,omitempty" hidden:"true" gorm:"-"`
	RetiredInTaskPct    *int `json:"compact_in_task_pct,omitempty" hidden:"true" gorm:"-"`
	RetiredClearAfter   *int `json:"clear_after_tasks,omitempty" hidden:"true" gorm:"-"`
	// Solo marks the employee of a 多仓库会话 (kind session): a thread's lead that writes code and
	// talks to the user directly (no members, no task pool). Only in employee specs and thread
	// role snapshots, never in at_roles nor the API.
	Solo bool `json:"solo,omitempty" gorm:"-" hidden:"true"`
	// Local marks a session's employee working in a local folder of its own on one node (#53: a
	// session started without repositories, or whose repositories were all removed): it is pinned
	// to the node it first ran on (node_ids), never moved, and its folder is kept until the
	// session is deleted. Repositories added later are checked out inside the folder. Employee
	// specs only.
	Local bool `json:"local,omitempty" gorm:"-" hidden:"true"`
}

// Built-in tool modes of a role (at_roles.builtin_tools.mode).
const (
	BuiltinAll   = "all"
	BuiltinAllow = "allow"
	BuiltinDeny  = "deny"
)

// BuiltinTools picks the runtime built-in tools a role's writing sessions get (#96): every one
// (all, the default), only the listed ones (allow) or all but them (deny). Names are the
// runtime's own (Claude tool names, Codex feature switches); the daemon ignores unknown ones.
type BuiltinTools struct {
	Mode  string   `json:"mode,omitempty" enum:"all,allow,deny" doc:"Omitted: all"`
	Tools []string `json:"tools" nullable:"true" doc:"Tool names for allow / deny (ignored for all), trimmed and each once; allow with an empty list = only the tools the platform needs; each runtime only uses its own names (allow whose list has none of them: all for that runtime). Never null in responses"`
}

// Normalized fills the defaults: no mode (a role or snapshot from before #96) is all, and the
// list is never null.
func (b BuiltinTools) Normalized() BuiltinTools {
	if b.Mode == "" {
		b.Mode = BuiltinAll
	}
	if b.Tools == nil {
		b.Tools = []string{}
	}
	return b
}

// Custom command modes: prompt expands the template on the server before delivery; passthrough
// sends "/name args" to the session unchanged (Claude Code runs it; not for Codex).
const (
	CommandPrompt      = "prompt"
	CommandPassthrough = "passthrough"
)

// CustomCommand is a slash command of a role (at_roles.commands) or a platform built-in
// (at_settings.composer_commands).
type CustomCommand struct {
	Name        string `json:"name" maxLength:"48" doc:"Typed after the slash"`
	Description string `json:"description,omitempty" maxLength:"200"`
	Mode        string `json:"mode,omitempty" enum:"prompt,passthrough" doc:"Default prompt"`
	Prompt      string `json:"prompt,omitempty" maxLength:"8000" doc:"mode prompt: the instruction sent instead; {{args}} is what follows the name"`
}

// TableName maps Role to at_roles.
func (Role) TableName() string { return "at_roles" }

// Roles returns the user's role templates (project_id IS NULL) in display order.
func (s *Store) Roles(ctx context.Context, userID string) ([]Role, error) {
	out := []Role{}
	err := s.g(ctx).Where("user_id = ? AND project_id IS NULL", userID).
		Order("CASE tier WHEN 'coordinator' THEN 0 WHEN 'lead' THEN 1 ELSE 2 END, sort, created_at").Find(&out).Error
	for i := range out {
		if out[i].ReadOnly == nil {
			out[i].ReadOnly = new(bool)
		}
		if out[i].PlatformOnly == nil {
			out[i].PlatformOnly = new(bool)
		}
	}
	return out, err
}

// ReplaceRoles saves the whole set: rows matched by id are updated (keeping
// at_employees.role_id links), missing ones deleted, new ones inserted. Call in a Tx.
func (s *Store) ReplaceRoles(ctx context.Context, userID string, roles []Role) error {
	keep := TextArray{}
	for _, r := range roles {
		if r.ID != "" {
			keep = append(keep, r.ID)
		}
	}
	before, err := s.Roles(ctx, userID)
	if err != nil {
		return err
	}
	templates := func() *gorm.DB { return s.g(ctx).Table("at_roles").Where("user_id = ? AND project_id IS NULL", userID) }
	if err := s.g(ctx).Where("user_id = ? AND project_id IS NULL AND NOT (id = ANY(?))", userID, keep).Delete(&Role{}).Error; err != nil {
		return err
	}
	// Park kept rows on unique placeholder keys so renames and tier swaps cannot collide mid-way.
	park := map[string]any{"role": gorm.Expr("'~' || id"), "tier": "member", "runtime": runtimes.Claude, "read_only": false, "platform_only": false}
	if err := templates().Where("id = ANY(?)", keep).Updates(park).Error; err != nil {
		return err
	}
	for i := range roles {
		if err := s.saveRole(ctx, userID, &roles[i]); err != nil {
			return err
		}
	}
	return s.moveDisabledRoles(ctx, userID, before, roles)
}

// moveDisabledRoles keeps the projects' roles_disabled true to the saved roles: a renamed role goes
// by its new name, one that is gone (or no longer a member's) is dropped.
func (s *Store) moveDisabledRoles(ctx context.Context, userID string, before, after []Role) error {
	names := roleNames(before, after)
	var projects []struct {
		ID            string
		RolesDisabled []string `gorm:"serializer:pgtext"`
	}
	if err := s.g(ctx).Table("at_projects").Select("id, roles_disabled").Where("user_id = ? AND roles_disabled <> '{}'", userID).
		Find(&projects).Error; err != nil {
		return err
	}
	for _, p := range projects {
		next := TextArray{}
		for _, old := range p.RolesDisabled {
			if n := names[old]; n != "" && !slices.Contains(next, n) {
				next = append(next, n)
			}
		}
		if slices.Equal(next, p.RolesDisabled) {
			continue
		}
		if err := s.g(ctx).Table("at_projects").Where("id = ?", p.ID).Update("roles_disabled", next).Error; err != nil {
			return err
		}
	}
	return nil
}

// roleNames maps the member roles' names before a save to their names after it (by id, else a role
// saved anew under the same name); those that are gone are left out.
func roleNames(before, after []Role) map[string]string {
	byID, out := map[string]string{}, map[string]string{}
	for _, r := range after {
		if r.Tier == "member" {
			byID[r.ID], out[r.Role] = r.Role, r.Role
		}
	}
	for _, r := range before {
		if n, kept := byID[r.ID]; kept {
			out[r.Role] = n
		}
	}
	return out
}

func roleColumns(r *Role) map[string]any {
	return map[string]any{"tier": r.Tier, "role": r.Role, "title": r.Title, "agents": agentsJSON(r.Agents), "runtime": r.Runtime, "runtimes": TextArray(r.Runtimes), "models": modelsJSON(r.Models),
		"node_ids": TextArray(r.NodeIDs), "description": r.Description, "instructions": r.Instructions,
		"model": r.Model, "effort": r.Effort, "permission_mode": r.PermissionMode, "can_delegate": r.CanDelegate,
		"read_only": r.ReadOnly != nil && *r.ReadOnly, "platform_only": r.PlatformOnly != nil && *r.PlatformOnly, "allowed_tools": TextArray(r.AllowedTools),
		"disallowed_tools": TextArray(r.DisallowedTools), "builtin_tools": r.BuiltinTools.Normalized(), "sandbox": r.Sandbox, "max_turns": r.MaxTurns,
		"task_kinds": TextArray(r.TaskKinds), "look": r.Look, "sort": r.Sort, "skills": TextArray(r.Skills),
		"mcp_servers": TextArray(r.McpServers), "servers": TextArray(r.Servers), "hidden_commands": TextArray(r.HiddenCommands), "commands": commandsJSON(r.Commands),
		"compact_at_tokens": r.CompactAtTokens, "compact_focus": r.CompactFocus}
}

func modelsJSON(m map[string]string) any {
	if m == nil {
		m = map[string]string{}
	}
	return Param(m)
}

// RoleAgent is one agent configuration of a role (#70): what a session runs (runtime and model)
// and where (candidate nodes). Several entries may share a runtime.
type RoleAgent struct {
	ID      string   `json:"id" required:"false" maxLength:"32" doc:"Unique in the role; given by the server when empty and kept afterwards (employees record the one their session runs: agent_id)"`
	Runtime string   `json:"runtime" enum:"claude,codex,antigravity"`
	Model   string   `json:"model" required:"false" doc:"Typed by hand; '' = the built-in default. Below /model (members) and a coordinator's or lead's own pick of the agent (the project's or a switch's model)"`
	NodeIDs []string `json:"node_ids" required:"false" doc:"Candidate nodes ([] = any of the user's nodes; when every listed node was deleted, any node)"`
	Enabled bool     `json:"enabled" doc:"Off: kept in the list but never scheduled"`
	Effort  string   `json:"effort,omitempty" doc:"Thinking effort of the agent's sessions (one of the runtime's role levels: low, medium, high, xhigh, max; Antigravity up to xhigh, Codex none); '' = the role's effort"`
}

func agentsJSON(list []RoleAgent) any {
	if list == nil {
		list = []RoleAgent{}
	}
	return Param(list)
}

// AgentList is the role's agent configurations: Agents, or for a role (snapshot) saved before
// roles had them one enabled entry per runtime (id = the runtime id, as migration 00610 fills
// at_roles.agents) with that runtime's model and the role's nodes.
func (r Role) AgentList() []RoleAgent {
	if len(r.Agents) > 0 {
		return r.Agents
	}
	list := r.RuntimeList()
	out := make([]RoleAgent, len(list))
	for i, rt := range list {
		model := r.Model
		if i > 0 {
			model = r.Models[rt]
		}
		out[i] = RoleAgent{ID: rt, Runtime: rt, Model: model, NodeIDs: append([]string{}, r.NodeIDs...), Enabled: true}
	}
	return out
}

// EnabledAgents are the agents new sessions may run on, in order.
func (r Role) EnabledAgents() []RoleAgent {
	var out []RoleAgent
	for _, a := range r.AgentList() {
		if a.Enabled {
			out = append(out, a)
		}
	}
	return out
}

// Agent is the enabled agent an employee running rt uses: the one with id when it runs rt, else
// the first enabled one of rt (an id from before the role was edited, or none recorded yet).
// false when no enabled agent runs rt.
func (r Role) Agent(id, rt string) (RoleAgent, bool) {
	enabled := r.EnabledAgents()
	if i := slices.IndexFunc(enabled, func(a RoleAgent) bool { return a.ID == id && a.Runtime == rt }); id != "" && i >= 0 {
		return enabled[i], true
	}
	if i := slices.IndexFunc(enabled, func(a RoleAgent) bool { return a.Runtime == rt }); i >= 0 {
		return enabled[i], true
	}
	return RoleAgent{}, false
}

// AgentByRef is the role agent a switch of a coordinator or lead names (#143): ref is an agent id
// (exact match first) or a runtime (its first enabled agent, else its first one). Disabled agents
// count; false when the role has none that matches.
func (r Role) AgentByRef(ref string) (RoleAgent, bool) {
	list := r.AgentList()
	if i := slices.IndexFunc(list, func(a RoleAgent) bool { return a.ID == ref }); i >= 0 {
		return list[i], true
	}
	if i := slices.IndexFunc(r.EnabledAgents(), func(a RoleAgent) bool { return a.Runtime == ref }); i >= 0 {
		return r.EnabledAgents()[i], true
	}
	if i := slices.IndexFunc(list, func(a RoleAgent) bool { return a.Runtime == ref }); i >= 0 {
		return list[i], true
	}
	return RoleAgent{}, false
}

// MatchAgents narrows agents to those a task binding allows (#93): agent is a role agent id
// (exact match first) or a runtime (the first agent of it); model keeps the agents whose runtime
// can run it. Both empty: agents as they are. Empty result: the binding matches none.
func MatchAgents(agents []RoleAgent, agent, model string) []RoleAgent {
	if agent != "" {
		i := slices.IndexFunc(agents, func(a RoleAgent) bool { return a.ID == agent })
		if i < 0 {
			i = slices.IndexFunc(agents, func(a RoleAgent) bool { return a.Runtime == agent })
		}
		if i < 0 {
			return nil
		}
		agents = agents[i : i+1]
	}
	if model == "" {
		return agents
	}
	var out []RoleAgent
	for _, a := range agents {
		if runtimes.Of(a.Runtime).Runs(model) {
			out = append(out, a)
		}
	}
	return out
}

// RuntimeList is the role's runtimes: Runtimes, or just Runtime for a role saved before roles had
// several (both derived from the enabled agents by roles.Normalize).
func (r Role) RuntimeList() []string {
	if len(r.Runtimes) > 0 {
		return r.Runtimes
	}
	if r.Runtime == "" {
		return []string{runtimes.Default().ID}
	}
	return []string{r.Runtime}
}

// ModelFor is the role's model for an employee on agent id running rt (Agent; ” when none).
func (r Role) ModelFor(id, rt string) string {
	a, _ := r.Agent(id, rt)
	return a.Model
}

func commandsJSON(list []CustomCommand) any {
	if list == nil {
		list = []CustomCommand{}
	}
	return Param(list)
}

func (s *Store) saveRole(ctx context.Context, userID string, r *Role) error {
	cols := roleColumns(r)
	if r.ID != "" {
		cols["updated_at"] = gorm.Expr("now()")
		return Changed(s.g(ctx).Table("at_roles").Where("id = ? AND user_id = ? AND project_id IS NULL", r.ID, userID).
			Updates(cols))
	}
	r.ID = NewID("ro")
	cols["id"], cols["user_id"] = r.ID, userID
	return mapErr(s.g(ctx).Table("at_roles").Create(cols).Error)
}

// OfficeLayoutRow is a database layout (at_office_layouts).
type OfficeLayoutRow struct {
	ID        string
	Version   int `gorm:"default:1"`
	Doc       []byte
	UpdatedBy string
	UpdatedAt time.Time `gorm:"default:now()"`
}

// TableName maps OfficeLayoutRow to at_office_layouts.
func (OfficeLayoutRow) TableName() string { return "at_office_layouts" }

// OfficeLayouts returns every global database layout.
func (s *Store) OfficeLayouts(ctx context.Context) ([]OfficeLayoutRow, error) {
	out := []OfficeLayoutRow{}
	err := s.g(ctx).Where("owner_id IS NULL").Order("id").Find(&out).Error
	return out, err
}

// SaveOfficeLayout upserts a global database layout and bumps its version.
func (s *Store) SaveOfficeLayout(ctx context.Context, id string, doc []byte, by string) (OfficeLayoutRow, error) {
	r := OfficeLayoutRow{ID: id, Doc: doc, UpdatedBy: by}
	err := s.g(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "id"}},
		DoUpdates: clause.Set{
			{Column: clause.Column{Name: "doc"}, Value: gorm.Expr("EXCLUDED.doc")},
			{Column: clause.Column{Name: "updated_by"}, Value: gorm.Expr("EXCLUDED.updated_by")},
			{Column: clause.Column{Name: "version"}, Value: gorm.Expr("at_office_layouts.version + 1")},
			{Column: clause.Column{Name: "updated_at"}, Value: gorm.Expr("now()")},
		},
	}, clause.Returning{}).Create(&r).Error
	return r, mapErr(err)
}

// DeleteOfficeLayout removes a database layout.
func (s *Store) DeleteOfficeLayout(ctx context.Context, id string) error {
	return Changed(s.g(ctx).Where("id = ? AND owner_id IS NULL", id).Delete(&OfficeLayoutRow{}))
}

// RoleDefaults are the user's settings for every role whose own is null (at_users, #157).
type RoleDefaults struct {
	CompactAtTokens *int `json:"compact_at_tokens" required:"false" nullable:"true" doc:"Auto-compaction threshold in tokens of every role without its own (100000–10000000). Null: the runtime's default"`
}

// UserRoleDefaults loads the user's role defaults.
func (s *Store) UserRoleDefaults(ctx context.Context, userID string) (RoleDefaults, error) {
	var out RoleDefaults
	err := s.g(ctx).Table("at_users").Select("compact_at_tokens").Where("id = ?", userID).Take(&out).Error
	return out, mapErr(err)
}

// SaveUserRoleDefaults stores the user's role defaults (callers validate).
func (s *Store) SaveUserRoleDefaults(ctx context.Context, userID string, d RoleDefaults) error {
	return Changed(s.g(ctx).Table("at_users").Where("id = ?", userID).Update("compact_at_tokens", d.CompactAtTokens))
}

// ModelContextWindows are the context windows (tokens) the user's latest session of each model
// reported (at_agent_sessions.context_max, employees' and runs'), by model id; models never seen
// are absent.
func (s *Store) ModelContextWindows(ctx context.Context, userID string) (map[string]int, error) {
	var rows []struct {
		Model  string
		Window int
	}
	err := s.g(ctx).Raw(`SELECT DISTINCT ON (s.controls->>'model') s.controls->>'model' AS model, s.context_max AS window
		FROM at_agent_sessions s LEFT JOIN at_employees e ON e.id = s.employee_id LEFT JOIN at_agent_runs r ON r.id = s.run_id
		JOIN at_projects p ON p.id = COALESCE(e.project_id, r.project_id)
		WHERE p.user_id = ? AND COALESCE(s.controls->>'model', '') <> '' AND s.context_max > 0
		ORDER BY s.controls->>'model', s.opened_at DESC`, userID).Scan(&rows).Error
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.Model] = r.Window
	}
	return out, mapErr(err)
}
