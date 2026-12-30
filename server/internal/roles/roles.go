// Package roles holds the role templates (at_roles): validation for
// PUT /api/roles, defaults and the YAML view (threads.md format).
package roles

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Tiers and runtimes.
const (
	Coordinator = "coordinator"
	Lead        = "lead"
	Member      = "member"
	Claude      = runtimes.Claude
	Codex       = runtimes.Codex
	// MaxAgents is how many agent configurations one role may list.
	MaxAgents = 12
)

var (
	keyPattern   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,23}$`)
	agentPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	colorPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	permModes    = []string{store.PermBypass, store.PermAsk}
	sandboxes    = []string{"", "read-only", "workspace-write", "danger-full-access"}
)

// Problem is one validation error; Path is like "roles[2].count".
type Problem struct {
	Path    string    `json:"path"`
	Message string    `json:"message"`
	Text    *msg.Text `json:"text,omitempty" doc:"Translatable form of message"`
}

// prob is a Problem whose message is translatable: prob(path, "人数在 1 到 {n} 之间", "n", 8).
func prob(path, key string, kv ...any) Problem {
	m := msg.T(key, kv...)
	return Problem{Path: path, Message: m.String(), Text: &m}
}

// Warning is shown on the Team page for a saved role that cannot run as configured.
type Warning struct {
	Role    string    `json:"role"`
	Message string    `json:"message"`
	Text    *msg.Text `json:"text,omitempty" doc:"Translatable form of message"`
}

func warn(role string, m msg.Text) Warning { return Warning{Role: role, Message: m.String(), Text: &m} }

// Context is what validation needs besides the roles themselves.
type Context struct {
	Nodes map[string]store.Node // the user's nodes by id
	Looks Looks                 // the role avatar palette
	// Skills are the skill names the user may give roles (built-in + uploaded); nil skips the check.
	Skills map[string]bool
	// McpServers maps the user's MCP server names to whether the server only reads; nil skips the check.
	McpServers map[string]bool
	// Servers are the names of the user's remote servers; nil skips the check.
	Servers map[string]bool
	// CanRun reports whether a node can run a runtime now (online, isolated enough, installed and
	// logged in); nil skips the check that a new agent has such a node (newAgentProblems).
	CanRun func(nodeID, runtime string) bool
	// Saved are the user's saved roles by id: their unchanged agents are not checked by CanRun.
	Saved map[string]store.Role
}

// Normalize fills defaults in place: read_only and platform_only false when
// omitted, look from the palette.
func Normalize(roles []store.Role, looks Looks) {
	for i := range roles {
		normalizeOne(&roles[i], looks)
	}
}

func normalizeOne(r *store.Role, looks Looks) {
	r.Role = strings.TrimSpace(r.Role)
	normalizeAgents(r)
	if r.PermissionMode == "" || r.PermissionMode == store.PermLegacyAuto {
		r.PermissionMode = store.PermBypass
	}
	if r.ReadOnly == nil {
		r.ReadOnly = new(bool)
	}
	if r.PlatformOnly == nil {
		r.PlatformOnly = new(bool)
	}
	r.Look = fillLook(r.Look, defaultLook(looks, r.Role, r.Tier))
	r.Skills = dedupe(r.Skills)
	r.McpServers = dedupe(r.McpServers)
	r.Servers = dedupe(r.Servers)
	r.HiddenCommands = dedupe(r.HiddenCommands)
	r.Commands = composer.NormalizeCommands(r.Commands)
	r.BuiltinTools = normalizeBuiltin(r.BuiltinTools)
	normalizeContext(r)
}

// normalizeAgents makes agents the role's list of agent configurations: a client that sends none
// (an older one, YAML in the old format, the defaults) gets one per runtime built from runtime,
// runtimes, models, model and node_ids (store.Role.AgentList, the rule migration 00610 used).
// Every entry gets an id that is unique in the role: one the client sent is kept, a missing or
// repeated one is made from the runtime (claude, claude-2…). The legacy fields are then derived
// from the enabled entries (deriveLegacy) so older clients and readers keep working.
func normalizeAgents(r *store.Role) {
	if len(r.Agents) == 0 {
		normalizeRuntimes(r)
		r.NodeIDs = dedupe(r.NodeIDs)
		r.Agents = r.AgentList()
	}
	agents := make([]store.RoleAgent, len(r.Agents))
	used := map[string]bool{}
	for i, a := range r.Agents {
		a.ID, a.Runtime, a.Model, a.NodeIDs = strings.TrimSpace(a.ID), strings.TrimSpace(a.Runtime), strings.TrimSpace(a.Model), dedupe(a.NodeIDs)
		a.Effort = strings.TrimSpace(a.Effort)
		if !agentPattern.MatchString(a.ID) || used[a.ID] {
			a.ID = ""
		}
		used[a.ID] = true
		agents[i] = a
	}
	for i := range agents {
		if agents[i].ID == "" {
			agents[i].ID = freeAgentID(agents[i].Runtime, used)
		}
	}
	r.Agents = agents
	deriveLegacy(r)
}

// LegacyEdit lets a client that does not know agents (a page from before #70) edit a saved role
// through runtime, runtimes, models, model and node_ids: when the incoming role carries the saved
// agents unchanged but different legacy fields, its agents are dropped so Normalize rebuilds them
// from those fields. A client that edits agents wins over whatever legacy fields it sends.
func LegacyEdit(in, saved store.Role) store.Role {
	if len(in.Agents) == 0 || !reflect.DeepEqual(cleanAgents(in.Agents), cleanAgents(saved.Agents)) ||
		reflect.DeepEqual(legacyOf(in), legacyOf(saved)) {
		return in
	}
	in.Agents = nil
	return in
}

// cleanAgents are the agents as normalizeAgents keeps them (trimmed, nodes deduplicated).
func cleanAgents(list []store.RoleAgent) []store.RoleAgent {
	r := store.Role{Agents: slices.Clone(list)}
	if len(list) > 0 {
		normalizeAgents(&r)
	}
	return r.Agents
}

// legacyOf is the role's legacy agent fields as normalizeRuntimes reads them.
func legacyOf(r store.Role) store.Role {
	out := store.Role{Runtime: r.Runtime, Runtimes: r.Runtimes, Models: r.Models, Model: r.Model}
	normalizeRuntimes(&out)
	out.NodeIDs = dedupe(r.NodeIDs)
	return out
}

// freeAgentID is the first of rt, rt-2, rt-3… not in used (agent for a runtime id unfit as one).
func freeAgentID(rt string, used map[string]bool) string {
	base := rt
	if !agentPattern.MatchString(base) || len(base) > 24 {
		base = "agent"
	}
	id := base
	for n := 2; used[id]; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	used[id] = true
	return id
}

// deriveLegacy fills runtime, runtimes, models, model and node_ids from the enabled agents (all of
// them when none is, which Validate refuses): runtime and model are the first one's, runtimes
// each runtime once, models the first agent's model of each further runtime, and node_ids the
// union of their nodes, or [] (any node) when one of them may run anywhere, so that node_ids
// still names every node the role may run on.
func deriveLegacy(r *store.Role) {
	on := r.EnabledAgents()
	if len(on) == 0 {
		on = r.Agents
	}
	r.Runtime, r.Model = on[0].Runtime, on[0].Model
	r.Runtimes, r.Models, r.NodeIDs = []string{}, map[string]string{}, []string{}
	anyNode := false
	for _, a := range on {
		if !slices.Contains(r.Runtimes, a.Runtime) {
			r.Runtimes = append(r.Runtimes, a.Runtime)
			if len(r.Runtimes) > 1 && a.Model != "" {
				r.Models[a.Runtime] = a.Model
			}
		}
		anyNode = anyNode || len(a.NodeIDs) == 0
		r.NodeIDs = dedupe(append(r.NodeIDs, a.NodeIDs...))
	}
	if anyNode {
		r.NodeIDs = []string{}
	}
}

// normalizeRuntimes makes runtimes the role's list (one entry each, runtime first) and runtime its
// first entry; a client that only knows runtime (or sends a single-entry list next to a changed
// runtime) gets [runtime]. models keeps the further runtimes' models only, and model is the first
// runtime's.
func normalizeRuntimes(r *store.Role) {
	list := dedupe(r.Runtimes)
	if len(list) == 0 || (len(list) == 1 && r.Runtime != "" && r.Runtime != list[0]) {
		list = []string{first(r.Runtime, Claude)}
	}
	r.Runtimes, r.Runtime = list, list[0]
	r.Model = strings.TrimSpace(first(r.Model, r.Models[r.Runtime]))
	models := map[string]string{}
	for _, rt := range list[1:] {
		if m := strings.TrimSpace(r.Models[rt]); m != "" {
			models[rt] = m
		}
	}
	r.Models = models
}

func defaultLook(looks Looks, role, tier string) LookDefault {
	for _, key := range []string{role, tier, "*"} {
		if d, ok := looks.Defaults[key]; ok {
			return d
		}
	}
	return LookDefault{Color: "#4C7BD0", Outfit: "tee", Accessory: "none"}
}

func fillLook(l store.Look, d LookDefault) store.Look {
	if l.Color == "" {
		l.Color = first(d.Color, "#4C7BD0")
	}
	if l.Outfit == "" {
		l.Outfit = first(d.Outfit, "tee")
	}
	if l.Accessory == "" {
		l.Accessory = first(d.Accessory, "none")
	}
	if l.Hair == nil && d.Hair != nil {
		l.Hair = d.Hair
	}
	return l
}

// Validate checks a normalized set (api.md §3.7 PUT /api/roles).
func Validate(roles []store.Role, c Context) []Problem {
	var out []Problem
	out = append(out, tierCounts(roles)...)
	seen := map[string]bool{}
	for i := range roles {
		path := fmt.Sprintf("roles[%d]", i)
		if seen[roles[i].Role] {
			out = append(out, prob(path+".role", "岗位键重复：{role}", "role", roles[i].Role))
		}
		seen[roles[i].Role] = true
		out = append(out, validateOne(path, &roles[i], c)...)
	}
	return out
}

func tierCounts(roles []store.Role) []Problem {
	count := map[string]int{}
	for _, r := range roles {
		count[r.Tier]++
	}
	var out []Problem
	if count[Coordinator] != 1 {
		out = append(out, prob("roles", "需要恰好一个统筹（coordinator）岗位"))
	}
	if count[Lead] != 1 {
		out = append(out, prob("roles", "需要恰好一个组长（lead）岗位"))
	}
	return out
}

type check struct {
	field string
	bad   bool
	text  msg.Text
}

func validateOne(path string, r *store.Role, c Context) []Problem {
	checks := []check{
		{"tier", !slices.Contains([]string{Coordinator, Lead, Member}, r.Tier), msg.T("tier 只能是 coordinator、lead 或 member")},
		{"role", !keyPattern.MatchString(r.Role), msg.T("岗位键只能用小写字母开头的小写字母、数字和 -，最多 24 个字符")},
		{"sandbox", !slices.Contains(sandboxes, r.Sandbox), msg.T("sandbox 只能是 read-only、workspace-write 或 danger-full-access")},
		{"max_turns", r.MaxTurns != nil && *r.MaxTurns < 1, msg.T("max_turns 至少为 1")},
		{"permission_mode", !slices.Contains(permModes, r.PermissionMode), msg.T("权限模式只能是 bypass 或 ask")},
		{"look.color", !colorPattern.MatchString(r.Look.Color), msg.T("颜色格式是 #RRGGBB")},
		{"look.outfit", !slices.Contains(c.Looks.Outfits, r.Look.Outfit), msg.T("当前办公室布局里没有这种服装：{outfit}", "outfit", r.Look.Outfit)},
		{"look.accessory", !slices.Contains(c.Looks.Accessories, r.Look.Accessory), msg.T("当前办公室布局里没有这种配饰：{accessory}", "accessory", r.Look.Accessory)},
	}
	checks = append(checks, contextChecks(r)...)
	var out []Problem
	for _, ch := range checks {
		if ch.bad {
			t := ch.text
			out = append(out, Problem{Path: path + "." + ch.field, Message: t.String(), Text: &t})
		}
	}
	out = append(out, skillProblems(path, r, c.Skills)...)
	out = append(out, mcpProblems(path, r, c.McpServers)...)
	out = append(out, serverProblems(path, r, c.Servers)...)
	out = append(out, commandProblems(path, r)...)
	out = append(out, builtinProblems(path+".builtin_tools", r.BuiltinTools)...)
	out = append(out, agentProblems(path+".agents", r, c.Nodes)...)
	return append(out, newAgentProblems(path+".agents", r, c)...)
}

// newAgentProblems refuses a new agent (one the saved role does not have with the same id, runtime
// and nodes) that no candidate node can run now; a saved agent whose nodes went offline is kept.
func newAgentProblems(path string, r *store.Role, c Context) []Problem {
	if c.CanRun == nil {
		return nil
	}
	var saved []store.RoleAgent
	if old, ok := c.Saved[r.ID]; ok {
		saved = old.AgentList()
	}
	var out []Problem
	for j, a := range r.Agents {
		if slices.ContainsFunc(saved, func(s store.RoleAgent) bool { return sameAgent(s, a) }) || runnable(a, c) {
			continue
		}
		out = append(out, prob(fmt.Sprintf("%s[%d].runtime", path, j), "没有可用节点能运行 {runtime}（离线、没安装或没登录），不能添加这个方案",
			"runtime", runtimes.Of(a.Runtime).Title))
	}
	return out
}

// sameAgent: the same id, runtime and candidate nodes (in any order).
func sameAgent(x, y store.RoleAgent) bool {
	return x.ID == y.ID && x.Runtime == y.Runtime && slices.Equal(slices.Sorted(slices.Values(x.NodeIDs)), slices.Sorted(slices.Values(y.NodeIDs)))
}

// runnable: some candidate node of a (its existing node_ids, all nodes when none is left) can run its runtime.
func runnable(a store.RoleAgent, c Context) bool {
	var cands []string
	for _, id := range a.NodeIDs {
		if _, ok := c.Nodes[id]; ok {
			cands = append(cands, id)
		}
	}
	if len(cands) == 0 {
		cands = slices.Collect(maps.Keys(c.Nodes))
	}
	return slices.ContainsFunc(cands, func(id string) bool { return c.CanRun(id, a.Runtime) })
}

// agentProblems checks the role's agent configurations: how many, at least one enabled, each
// one's runtime, model and nodes, and that some enabled one can be placed on a
// node (isolation). Paths are like roles[2].agents[1].node_ids.
func agentProblems(path string, r *store.Role, nodes map[string]store.Node) []Problem {
	switch {
	case len(r.Agents) > MaxAgents:
		return []Problem{prob(path, "一个岗位最多 {n} 个 agent 方案", "n", MaxAgents)}
	case len(r.EnabledAgents()) == 0:
		return []Problem{prob(path, "至少要启用一个 agent 方案")}
	}
	var out []Problem
	for j, a := range r.Agents {
		out = append(out, agentOneProblems(fmt.Sprintf("%s[%d]", path, j), a, nodes)...)
	}
	if len(out) > 0 {
		return out
	}
	return placeProblems(path, r, nodes)
}

func agentOneProblems(path string, a store.RoleAgent, nodes map[string]store.Node) []Problem {
	var out []Problem
	// Every tier may pick every runtime: what a runtime only holds a coordinator or a lead to as far
	// as it can is a caveat on the role (web lib/runtimes.ts), not a refusal.
	if !runtimes.Valid(a.Runtime) {
		out = append(out, prob(path+".runtime", "runtime 只能是 {runtimes}", "runtimes", strings.Join(runtimes.IDs(), " / ")))
	}
	// Typed by hand for every tier: '' follows the built-in default
	// (orchestrator.Model); otherwise only the id's format is checked, there is no list.
	if a.Model != "" && !composer.ValidModel(a.Model) {
		out = append(out, Problem{Path: path + ".model", Message: composer.ModelFormatProblem})
	}
	if bad := EffortProblem(a.Runtime, a.Effort); bad != nil && runtimes.Valid(a.Runtime) {
		out = append(out, Problem{Path: path + ".effort", Message: bad.String(), Text: bad})
	}
	if i := slices.IndexFunc(a.NodeIDs, func(id string) bool { _, ok := nodes[id]; return !ok }); i >= 0 {
		out = append(out, prob(path+".node_ids", "候选节点不存在或不属于你：{id}", "id", a.NodeIDs[i]))
	}
	return out
}

// placeProblems: when no enabled agent can be placed (its runtime needs isolation and its
// candidate nodes do not isolate it), the first one is refused; while some enabled agent can,
// the others are only warned about (Warnings).
func placeProblems(path string, r *store.Role, nodes map[string]store.Node) []Problem {
	on := r.EnabledAgents()
	if slices.ContainsFunc(on, func(a store.RoleAgent) bool { return placeable(a, a.NodeIDs, nodes) }) {
		return nil
	}
	j := slices.IndexFunc(r.Agents, func(a store.RoleAgent) bool { return a.Enabled })
	return []Problem{prob(fmt.Sprintf("%s[%d].node_ids", path, j), "{runtime} 岗位不能派到 sandbox 或 none 隔离级别的节点（需要 agent_user 或 isolated）",
		"runtime", runtimes.Of(r.Agents[j].Runtime).Title)}
}

// placeable reports whether agent a can run on its candidate nodes nodeIDs: its runtime needs no
// isolation, or they isolate it.
func placeable(a store.RoleAgent, nodeIDs []string, nodes map[string]store.Node) bool {
	return !runtimes.Of(a.Runtime).NeedsIsolation || candidatesQualify(nodeIDs, nodes)
}

// promptRuntime is the runtime the role's commands are checked against: one without slash
// commands if the role has one (its passthrough commands would not run there), else the first.
func promptRuntime(list []string) string {
	for _, rt := range list {
		if !runtimes.Of(rt).SlashCommands {
			return rt
		}
	}
	return list[0]
}

func commandProblems(path string, r *store.Role) []Problem {
	var out []Problem
	for _, p := range composer.HiddenProblems(path+".hidden_commands", r.HiddenCommands) {
		out = append(out, Problem{Path: p.Path, Message: p.Message})
	}
	for _, p := range composer.ValidateCommands(path+".commands", r.Commands, composer.For(promptRuntime(r.RuntimeList()), r.Tier)) {
		out = append(out, Problem{Path: p.Path, Message: p.Message})
	}
	return out
}

// builtinModes are the valid builtin_tools modes.
var builtinModes = []string{store.BuiltinAll, store.BuiltinAllow, store.BuiltinDeny}

// normalizeBuiltin fills builtin_tools' defaults and trims the tool names, keeping each once (an
// empty name stays for builtinProblems to report).
func normalizeBuiltin(b store.BuiltinTools) store.BuiltinTools {
	b = b.Normalized()
	tools := []string{}
	for _, t := range b.Tools {
		if t = strings.TrimSpace(t); t == "" || !slices.Contains(tools, t) {
			tools = append(tools, t)
		}
	}
	b.Tools = tools
	return b
}

// builtinProblems checks a role's builtin_tools: a known mode and no empty tool name. allow with
// no tools is valid: only the tools the platform needs.
func builtinProblems(path string, b store.BuiltinTools) []Problem {
	var out []Problem
	if !slices.Contains(builtinModes, b.Mode) {
		out = append(out, prob(path+".mode", "内置工具模式只能是 all、allow 或 deny"))
	}
	for i, t := range b.Tools {
		if strings.TrimSpace(t) == "" {
			out = append(out, prob(fmt.Sprintf("%s.tools[%d]", path, i), "内置工具名不能为空"))
		}
	}
	return out
}

// MaxSkills is how many skills one role may load.
const MaxSkills = 16

func skillProblems(path string, r *store.Role, known map[string]bool) []Problem {
	switch {
	case len(r.Skills) == 0:
		return nil
	case len(r.Skills) > MaxSkills:
		return []Problem{prob(path+".skills", "一个岗位最多 {n} 个技能", "n", MaxSkills)}
	}
	for _, name := range r.Skills {
		if known != nil && !known[name] {
			return []Problem{prob(path+".skills", "没有这个技能：{name}", "name", name)}
		}
	}
	return nil
}

// MaxMcpServers is how many MCP servers one role may bring.
const MaxMcpServers = 16

// mcpProblems checks the count and that each server exists; which of them a session gets is
// decided at session open.
func mcpProblems(path string, r *store.Role, known map[string]bool) []Problem {
	field := path + ".mcp_servers"
	switch {
	case len(r.McpServers) == 0:
		return nil
	case len(r.McpServers) > MaxMcpServers:
		return []Problem{prob(field, "一个岗位最多 {n} 个 MCP 服务器", "n", MaxMcpServers)}
	}
	for _, name := range r.McpServers {
		if _, ok := known[name]; known != nil && !ok {
			return []Problem{prob(field, "没有这个 MCP 服务器：{name}", "name", name)}
		}
	}
	return nil
}

// serverProblems: every ticked server must exist; any role may reach servers.
func serverProblems(path string, r *store.Role, known map[string]bool) []Problem {
	for _, name := range r.Servers {
		if known != nil && !known[name] {
			return []Problem{prob(path+".servers", "没有这台服务器：{name}", "name", name)}
		}
	}
	return nil
}

// Isolated reports whether a node may run runtimes that need isolation (Codex, architecture.md §10.3).
func Isolated(n store.Node) bool { return runtimes.Isolated(n.Isolated, n.Isolation) }

// candidatesQualify: an explicit list must all qualify; an empty list (any node) needs at least one.
func candidatesQualify(ids []string, nodes map[string]store.Node) bool {
	if len(ids) == 0 {
		for _, n := range nodes {
			if Isolated(n) {
				return true
			}
		}
		return false
	}
	for _, id := range ids {
		if !Isolated(nodes[id]) {
			return false
		}
	}
	return true
}

// Warnings lists problems with saved roles that appeared later (deleted nodes, isolation).
func Warnings(roles []store.Role, nodes map[string]store.Node) []Warning {
	out := []Warning{}
	for _, r := range roles {
		out = append(out, roleWarnings(r, nodes)...)
	}
	return out
}

// roleWarnings reports, per enabled agent, nodes that were deleted and a runtime that needs
// isolation without an isolated candidate node (the role then only uses its other agents).
func roleWarnings(r store.Role, nodes map[string]store.Node) []Warning {
	var out []Warning
	on := r.EnabledAgents()
	for _, a := range on {
		var live []string
		for _, id := range a.NodeIDs {
			if _, ok := nodes[id]; ok {
				live = append(live, id)
			}
		}
		if len(live) < len(a.NodeIDs) {
			out = append(out, warn(r.Role, msg.T("{agent} 的候选节点已删除", "agent", agentTitle(a))))
		}
		if placeable(a, live, nodes) {
			continue
		}
		key := "{runtime} 没有 agent_user 或 isolated 节点"
		if len(on) > 1 {
			key = "{runtime} 没有 agent_user 或 isolated 节点，这个岗位只会用其他 agent"
		}
		out = append(out, warn(r.Role, msg.T(key, "runtime", agentTitle(a))))
	}
	return out
}

// agentTitle names an agent in messages: its runtime's title, with the model when one is set.
func agentTitle(a store.RoleAgent) string {
	if a.Model == "" {
		return runtimes.Of(a.Runtime).Title
	}
	return runtimes.Of(a.Runtime).Title + "（" + a.Model + "）"
}

// Profile is a role's session profile: read_only and platform_only.
type Profile struct{ ReadOnly, PlatformOnly bool }

// TierDefaults is the profile a new role of a tier starts with (#125: what the tiers used to force):
// the coordinator uses platform tools only, the lead is read-only. Any role may change it.
func TierDefaults(tier string) Profile {
	return Profile{ReadOnly: tier == Lead, PlatformOnly: tier == Coordinator}
}

// withTierDefaults gives r its tier's profile.
func withTierDefaults(r store.Role) store.Role {
	p := TierDefaults(r.Tier)
	r.ReadOnly, r.PlatformOnly = ptr(p.ReadOnly), ptr(p.PlatformOnly)
	return r
}

// Defaults is the starting team for a user with no templates.
func Defaults(looks Looks) []store.Role {
	roles := []store.Role{
		withTierDefaults(store.Role{Tier: Coordinator, Role: "coordinator", Title: "项目统筹", Runtime: Claude,
			Description: "和你对话，开任务，跟进进度"}),
		withTierDefaults(store.Role{Tier: Lead, Role: "lead", Title: "组长", Runtime: Claude,
			Description: "拆分工作、审查、合并、开 PR", CanDelegate: true}),
		{Tier: Member, Role: "dev", Title: "开发", Runtime: Claude,
			Description: "改代码、跑测试", Skills: []string{"browser"}},
	}
	for i := range roles {
		roles[i].Sort = i // as PUT /api/roles numbers them, so saving the defaults back changes nothing
	}
	Normalize(roles, looks)
	return roles
}

// Presets are ready-made member roles the Team page offers ("从预设添加"), with the browser skill as
// every member role; the designer also gets the built-in design and docs skills.
func Presets(looks Looks) []store.Role {
	presets := []store.Role{
		{Tier: Member, Role: "designer", Title: "设计师", Runtime: Claude,
			Description: "做 HTML 原型、界面稿、示意图和设计文档，发布成交付物",
			Instructions: "你是设计师。按 design 技能做单文件 HTML 原型或示意图（SVG 内嵌在 HTML 里，不单独发布），按 docs 技能写设计文档；" +
				"做完用 publish_file 发布，收到批注后改稿并用同一个 deliverable_id 发布新版本；改已有的稿（包括别人做的）先 read_deliverable 取回文件，在原处修改后再发布。不要改产品代码，除非任务明确要求。",
			TaskKinds: []string{"design", "doc"}, Skills: []string{"design", "docs", "browser"},
			Look: store.Look{Accessory: "glasses"}},
		{Tier: Member, Role: "reviewer", Title: "审查员", Runtime: Claude,
			Description: "审查每个开发任务的改动，不改被审代码",
			Instructions: "你是审查子代理，不要改被审的代码（可以跑测试、写临时文件来验证）。按组长的说明审查被审分支的改动（diff）：核对是否满足原任务和验收方式，有没有补上相应的测试，" +
				"有没有明显的 bug、遗漏或越界改动；有代码改动时核对作者交付里写的检查结果（跑了什么、结果如何），没写或没通过就驳回。" +
				"用 report_result 交结论：summary 写通过或驳回及理由（驳回写清要改的点），data 可以按组长给的 output_schema 写。",
			Skills: []string{"browser"}, Look: store.Look{Accessory: "headset"}},
		{Tier: Member, Role: "helper", Title: "助手", Runtime: Claude,
			Description: "做简单、机械的杂活：跑命令收集信息、批量改文案或配置、格式化、更新文档",
			Instructions: "你是助手，只做明确、机械的事：跑命令收集信息、批量改文案或配置、格式化、更新文档。" +
				"不做设计决定，不扩大改动范围；拿不准就用 ask_lead 问组长。做完写清改了什么、结果如何。",
			Skills: []string{"browser"}, Look: store.Look{Accessory: "cap"}},
	}
	Normalize(presets, looks)
	return presets
}

// RandomLook picks a look from the palette, outfits and accessories.
func RandomLook(looks Looks, rng *rand.Rand) store.Look {
	pick := func(xs []string, fallback string) string {
		if len(xs) == 0 {
			return fallback
		}
		return xs[rng.IntN(len(xs))]
	}
	return store.Look{
		Color:     pick(looks.Colors, "#4C7BD0"),
		Outfit:    pick(looks.Outfits, "tee"),
		Accessory: pick(looks.Accessories, "none"),
	}
}

func dedupe(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
