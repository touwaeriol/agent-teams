// Package roles holds the role templates (at_roles): validation for
// PUT /api/roles, defaults and the YAML view (threads.md format).
package roles

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/office"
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
	MaxCount    = 8
)

var (
	keyPattern   = regexp.MustCompile(`^[a-z][a-z0-9-]{0,23}$`)
	colorPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	gates        = []string{"", "review", "decision"}
	permModes    = []string{store.PermBypass, store.PermAsk}
	sandboxes    = []string{"", "read-only", "workspace-write", "danger-full-access"}
)

// Problem is one validation error; Path is like "roles[2].count".
type Problem struct {
	Path    string    `json:"path"`
	Message string    `json:"message"`
	Text    *msg.Text `json:"text,omitempty" doc:"Translatable form of message"`
}

// prob is a Problem whose message is translatable: prob(path, "人数在 1 到 {n} 之间", "n", MaxCount).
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
	Looks office.Looks          // the current global layout's looks
	// Skills are the skill names the user may give roles (built-in + uploaded); nil skips the check.
	Skills map[string]bool
	// McpServers maps the user's MCP server names to whether the server only reads; nil skips the check.
	McpServers map[string]bool
	// Servers are the names of the user's remote servers; nil skips the check.
	Servers map[string]bool
}

// Normalize fills defaults in place: fixed counts, read_only from gate, look from the layout.
func Normalize(roles []store.Role, looks office.Looks) {
	for i := range roles {
		normalizeOne(&roles[i], looks)
	}
}

func normalizeOne(r *store.Role, looks office.Looks) {
	r.Role = strings.TrimSpace(r.Role)
	normalizeRuntimes(r)
	if r.Tier != Member {
		r.Count = 1
	}
	if r.Count == 0 {
		r.Count = 1
	}
	if r.PermissionMode == "" || r.PermissionMode == store.PermLegacyAuto || r.Tier != Member {
		r.PermissionMode = store.PermBypass
	}
	if r.ReadOnly == nil {
		ro := r.Gate == "review" || r.Gate == "decision"
		r.ReadOnly = &ro
	}
	r.Look = fillLook(r.Look, defaultLook(looks, r.Role, r.Tier))
	r.NodeIDs = dedupe(r.NodeIDs)
	r.Skills = dedupe(r.Skills)
	r.McpServers = dedupe(r.McpServers)
	r.Servers = dedupe(r.Servers)
	r.HiddenCommands = dedupe(r.HiddenCommands)
	r.Commands = composer.NormalizeCommands(r.Commands)
	normalizeContext(r)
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

func defaultLook(looks office.Looks, role, tier string) office.LookDefault {
	for _, key := range []string{role, tier, "*"} {
		if d, ok := looks.Defaults[key]; ok {
			return d
		}
	}
	return office.LookDefault{Color: "#4C7BD0", Outfit: "tee", Accessory: "none"}
}

func fillLook(l store.Look, d office.LookDefault) store.Look {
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
	leaders := runtimes.LeaderTitles()
	checks := []check{
		{"tier", !slices.Contains([]string{Coordinator, Lead, Member}, r.Tier), msg.T("tier 只能是 coordinator、lead 或 member")},
		{"role", !keyPattern.MatchString(r.Role), msg.T("岗位键只能用小写字母开头的小写字母、数字和 -，最多 24 个字符")},
		{"runtime", !all(r.RuntimeList(), runtimes.Valid), msg.T("runtime 只能是 {runtimes}", "runtimes", strings.Join(runtimes.IDs(), " / "))},
		{"runtime", r.Tier == Coordinator && !all(r.RuntimeList(), canLead), msg.T("统筹只能用 {runtimes}", "runtimes", leaders)},
		{"runtime", r.Tier == Lead && !all(r.RuntimeList(), canLead), msg.T("组长只能用 {runtimes}", "runtimes", leaders)},
		{"count", r.Count < 1 || r.Count > MaxCount, msg.T("人数在 1 到 {n} 之间", "n", MaxCount)},
		{"gate", !slices.Contains(gates, r.Gate), msg.T("gate 只能是空、review 或 decision")},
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
	out = append(out, modelProblems(path, r)...)
	return append(out, nodeProblems(path, r, c.Nodes)...)
}

// modelProblems checks role.model, typed by hand for every tier (coordinator and lead too): empty
// follows the project setting and then the built-in default (orchestrator.Model); otherwise only
// the id's format is checked (composer.ValidModel), there is no list to check it against.
func modelProblems(path string, r *store.Role) []Problem {
	if r.Model == "" || composer.ValidModel(r.Model) {
		return nil
	}
	return []Problem{{Path: path + ".model", Message: composer.ModelFormatProblem}}
}

func all(list []string, ok func(string) bool) bool {
	for _, v := range list {
		if !ok(v) {
			return false
		}
	}
	return true
}

func canLead(rt string) bool { return runtimes.Of(rt).CanLead }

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

// MaxSkills is how many skills one role may load.
const MaxSkills = 16

func skillProblems(path string, r *store.Role, known map[string]bool) []Problem {
	switch {
	case len(r.Skills) == 0:
		return nil
	case r.Tier == Coordinator:
		return []Problem{prob(path+".skills", "统筹只能用平台工具，不能加载技能")}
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

// mcpProblems: the coordinator brings none. Read-only sessions (thread leads, review roles) are
// given only the reading ones at session open, so a writing server may still be ticked on them
// (a 多仓库会话's lead writes and gets it).
func mcpProblems(path string, r *store.Role, known map[string]bool) []Problem {
	field := path + ".mcp_servers"
	switch {
	case len(r.McpServers) == 0:
		return nil
	case r.Tier == Coordinator:
		return []Problem{prob(field, "统筹只能用平台工具，不能带 MCP 服务器")}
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

// serverProblems: only member roles that are not read-only reach remote servers (the same rule as
// project grants, store.ServerGrantReason).
func serverProblems(path string, r *store.Role, known map[string]bool) []Problem {
	field := path + ".servers"
	if len(r.Servers) == 0 {
		return nil
	}
	if store.ServerGrantReason(r.Tier, r.ReadOnly != nil && *r.ReadOnly, r.Gate) != "" {
		return []Problem{prob(field, "只有非只读的成员岗位能访问服务器")}
	}
	for _, name := range r.Servers {
		if known != nil && !known[name] {
			return []Problem{prob(field, "没有这台服务器：{name}", "name", name)}
		}
	}
	return nil
}

func nodeProblems(path string, r *store.Role, nodes map[string]store.Node) []Problem {
	for _, id := range r.NodeIDs {
		if _, ok := nodes[id]; !ok {
			return []Problem{prob(path+".node_ids", "候选节点不存在或不属于你：{id}", "id", id)}
		}
	}
	if rt, ok := unplaceable(r.RuntimeList(), r.NodeIDs, nodes); ok && !anyPlaceable(r.RuntimeList(), r.NodeIDs, nodes) {
		return []Problem{prob(path+".node_ids", "{runtime} 岗位不能派到 sandbox 或 none 隔离级别的节点（需要 agent_user 或 isolated）", "runtime", rt.Title)}
	}
	return nil
}

// unplaceable is the first of the role's runtimes that needs isolation while no candidate node
// isolates it.
func unplaceable(list, nodeIDs []string, nodes map[string]store.Node) (runtimes.Runtime, bool) {
	for _, id := range list {
		if rt := runtimes.Of(id); rt.NeedsIsolation && !candidatesQualify(nodeIDs, nodes) {
			return rt, true
		}
	}
	return runtimes.Runtime{}, false
}

// anyPlaceable reports whether some runtime of the role can run on its candidate nodes.
func anyPlaceable(list, nodeIDs []string, nodes map[string]store.Node) bool {
	for _, id := range list {
		if !runtimes.Of(id).NeedsIsolation || candidatesQualify(nodeIDs, nodes) {
			return true
		}
	}
	return false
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

func roleWarnings(r store.Role, nodes map[string]store.Node) []Warning {
	var out []Warning
	var live []string
	for _, id := range r.NodeIDs {
		if _, ok := nodes[id]; ok {
			live = append(live, id)
		}
	}
	if len(live) < len(r.NodeIDs) {
		out = append(out, warn(r.Role, msg.T("候选节点已删除")))
	}
	if rt, ok := unplaceable(r.RuntimeList(), live, nodes); ok {
		key := "{runtime} 没有 agent_user 或 isolated 节点"
		if len(r.RuntimeList()) > 1 {
			key = "{runtime} 没有 agent_user 或 isolated 节点，这个岗位只会用其他 agent"
		}
		out = append(out, warn(r.Role, msg.T(key, "runtime", rt.Title)))
	}
	return out
}

// Defaults is the starting team for a user with no templates.
func Defaults(looks office.Looks) []store.Role {
	roles := []store.Role{
		{Tier: Coordinator, Role: "coordinator", Title: "项目统筹", Runtime: Claude,
			Description: "和你对话，开讨论串，跟进进度"},
		{Tier: Lead, Role: "lead", Title: "组长", Runtime: Claude,
			Description: "拆任务、审查、合并、开 PR", CanDelegate: true},
		{Tier: Member, Role: "dev", Title: "开发", Runtime: Claude, Count: 2,
			Description: "改代码、跑测试", Sort: 1},
	}
	Normalize(roles, looks)
	return roles
}

// Presets are ready-made member roles the Team page offers ("从预设添加"); the designer
// gets the built-in design and docs skills.
func Presets(looks office.Looks) []store.Role {
	presets := []store.Role{
		{Tier: Member, Role: "designer", Title: "设计师", Runtime: Claude, Count: 1,
			Description: "做 HTML 原型、界面稿、示意图和设计文档，发布成交付物",
			Instructions: "你是设计师。按 design 技能做单文件 HTML 原型或示意图（SVG 内嵌在 HTML 里，不单独发布），按 docs 技能写设计文档；" +
				"做完用 publish_file 发布，收到批注后改稿并用同一个 deliverable_id 发布新版本；改已有的稿（包括别人做的）先 read_deliverable 取回文件，在原处修改后再发布。不要改产品代码，除非任务明确要求。",
			TaskKinds: []string{"design", "doc"}, Skills: []string{"design", "docs"},
			Look: store.Look{Accessory: "glasses"}},
		{Tier: Member, Role: "reviewer", Title: "审查员", Runtime: Claude, Count: 3, Gate: "review",
			Description: "只读审查每个开发任务的改动，不改代码",
			Instructions: "你是审查员，只读，不改代码。按任务说明审查被审分支的改动（diff）：核对是否满足原任务和验收方式，有没有补上相应的测试，" +
				"有没有明显的 bug、遗漏或越界改动。通过用 complete_task(status=done) 写结论；驳回用 status=failed 写清原因和要改的点。" +
				"工作目录不是被审提交（平台没准备好）时不要审、不要驳回，用 status=platform_error 上报。",
			Look: store.Look{Accessory: "headset"}},
		{Tier: Member, Role: "helper", Title: "助手", Runtime: Claude, Count: 3,
			Description: "做简单、机械的杂活：跑命令收集信息、批量改文案或配置、格式化、更新文档",
			Instructions: "你是助手，只做明确、机械的事：跑命令收集信息、批量改文案或配置、格式化、更新文档。" +
				"不做设计决定，不扩大改动范围；拿不准就用 ask_lead 问组长。做完写清改了什么、结果如何。",
			Look: store.Look{Accessory: "cap"}},
	}
	Normalize(presets, looks)
	return presets
}

// RandomLook picks a look from the layout's palette, outfits and accessories.
func RandomLook(looks office.Looks, rng *rand.Rand) store.Look {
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
