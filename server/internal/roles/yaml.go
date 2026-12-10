package roles

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// yamlRole is one role in the threads.md YAML format (type: claude_code | codex).
type yamlRole struct {
	Role            string            `yaml:"role,omitempty"`
	Title           string            `yaml:"title,omitempty"`
	Type            string            `yaml:"type,omitempty"`
	Agents          []yamlAgent       `yaml:"agents,omitempty"` // agent configurations; replace type/types/models/model/nodes
	Types           []string          `yaml:"types,omitempty"`  // several runtimes (claude_code, codex…); replaces type
	Models          map[string]string `yaml:"models,omitempty"` // the model of each further type, by type
	Count           int               `yaml:"count,omitempty"`  // retired headcount: read (older YAML) and ignored
	Node            string            `yaml:"node,omitempty"`
	Nodes           []string          `yaml:"nodes,omitempty"`
	Description     string            `yaml:"description,omitempty"`
	Instructions    string            `yaml:"instructions,omitempty"`
	Model           string            `yaml:"model,omitempty"`
	Effort          string            `yaml:"effort,omitempty"`
	PermissionMode  string            `yaml:"permission_mode,omitempty"`
	SkipPermissions bool              `yaml:"skip_permissions,omitempty"` // legacy: true reads as permission_mode: bypass
	CanDelegate     bool              `yaml:"can_delegate,omitempty"`
	ReadOnly        *bool             `yaml:"read_only,omitempty"`     // omitted: the tier's default (TierDefaults)
	PlatformOnly    *bool             `yaml:"platform_only,omitempty"` // omitted: the tier's default (TierDefaults)
	AllowedTools    []string          `yaml:"allowed_tools,omitempty"`
	DisallowedTools []string          `yaml:"disallowed_tools,omitempty"`
	BuiltinTools    *yamlBuiltin      `yaml:"builtin_tools,omitempty"` // omitted: all
	Sandbox         string            `yaml:"sandbox,omitempty"`
	MaxTurns        *int              `yaml:"max_turns,omitempty"`
	Gate            string            `yaml:"gate,omitempty"` // legacy: review or decision reads as read_only: true
	TaskKinds       []string          `yaml:"task_kinds,omitempty"`
	Skills          []string          `yaml:"skills,omitempty"`
	McpServers      []string          `yaml:"mcp_servers,omitempty"`
	Servers         []string          `yaml:"servers,omitempty"`
	HiddenCommands  []string          `yaml:"hidden_commands,omitempty"`
	Commands        []yamlCommand     `yaml:"commands,omitempty"`
	Look            *yamlLook         `yaml:"look,omitempty"`
	Context         *yamlContext      `yaml:"context,omitempty"`
}

// yamlBuiltin is a role's builtin_tools (store.BuiltinTools).
type yamlBuiltin struct {
	Mode  string   `yaml:"mode"`
	Tools []string `yaml:"tools,omitempty"`
}

func builtinFromYAML(y *yamlBuiltin) store.BuiltinTools {
	if y == nil {
		return store.BuiltinTools{}.Normalized()
	}
	return store.BuiltinTools{Mode: y.Mode, Tools: y.Tools}.Normalized()
}

// builtinToYAML leaves the default (all) out of the YAML.
func builtinToYAML(b store.BuiltinTools) *yamlBuiltin {
	if b = b.Normalized(); b.Mode == store.BuiltinAll && len(b.Tools) == 0 {
		return nil
	}
	return &yamlBuiltin{Mode: b.Mode, Tools: b.Tools}
}

// yamlAgent is one agent configuration (store.RoleAgent): type as in a role's type, node names.
type yamlAgent struct {
	ID      string   `yaml:"id,omitempty"` // only when not the one the server would give (claude, claude-2…)
	Type    string   `yaml:"type"`
	Model   string   `yaml:"model,omitempty"`
	Nodes   []string `yaml:"nodes,omitempty"`
	Enabled *bool    `yaml:"enabled,omitempty"` // default true
	Effort  string   `yaml:"effort,omitempty"`
}

func agentsFromYAML(list []yamlAgent, nodeIDs map[string]string, role string, report *[]string) []store.RoleAgent {
	var out []store.RoleAgent
	for _, a := range list {
		out = append(out, store.RoleAgent{ID: a.ID, Runtime: runtimeOf(a.Type), Model: a.Model,
			NodeIDs: resolveNodes(a.Nodes, nodeIDs, role, report), Enabled: a.Enabled == nil || *a.Enabled, Effort: a.Effort})
	}
	return out
}

// agentsToYAML renders the role's agents, nil when the legacy fields (type/types, model/models,
// nodes) say the same (one enabled agent per runtime on the role's nodes, the default ids), so
// such roles keep the old format.
func agentsToYAML(r store.Role, nodeNames map[string]string) []yamlAgent {
	plain := r
	plain.Agents = nil
	if reflect.DeepEqual(cleanAgents(plain.AgentList()), cleanAgents(r.Agents)) {
		return nil
	}
	auto := cleanAgents(slices.Clone(r.Agents))
	for i := range auto {
		auto[i].ID = ""
	}
	auto = cleanAgents(auto)
	out := make([]yamlAgent, len(r.Agents))
	for i, a := range r.Agents {
		out[i] = yamlAgent{Type: runtimes.Of(a.Runtime).YAMLType, Model: a.Model, Nodes: nodeNamesOf(a.NodeIDs, nodeNames), Effort: a.Effort}
		if a.ID != auto[i].ID {
			out[i].ID = a.ID
		}
		if !a.Enabled {
			out[i].Enabled = new(bool)
		}
	}
	return out
}

func nodeNamesOf(ids []string, nodeNames map[string]string) []string {
	var out []string
	for _, id := range ids {
		if name, ok := nodeNames[id]; ok {
			out = append(out, name)
		}
	}
	return out
}

type yamlCommand struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description,omitempty"`
	Mode        string `yaml:"mode,omitempty"`
	Prompt      string `yaml:"prompt,omitempty"`
}

func commandsFromYAML(list []yamlCommand) []store.CustomCommand {
	out := make([]store.CustomCommand, len(list))
	for i, c := range list {
		out[i] = store.CustomCommand(c)
	}
	return out
}

func commandsToYAML(list []store.CustomCommand) []yamlCommand {
	var out []yamlCommand
	for _, c := range list {
		out = append(out, yamlCommand(c))
	}
	return out
}

type yamlLook struct {
	Color     string  `yaml:"color,omitempty"`
	Outfit    string  `yaml:"outfit,omitempty"`
	Accessory string  `yaml:"accessory,omitempty"`
	Hair      *string `yaml:"hair,omitempty"`
}

type yamlTeam struct {
	Defaults    *yamlDefaults `yaml:"defaults,omitempty"`
	Coordinator *yamlRole     `yaml:"coordinator,omitempty"`
	Lead        *yamlRole     `yaml:"lead,omitempty"`
	Members     []yamlRole    `yaml:"members"`
}

// yamlDefaults is the team's defaults: block (store.RoleDefaults).
type yamlDefaults struct {
	CompactAtTokens *int `yaml:"compact_at_tokens,omitempty"`
}

// Parsed is the result of reading YAML: roles plus a conversion report.
type Parsed struct {
	Roles    []store.Role
	Defaults *store.RoleDefaults // nil: the YAML has no defaults: block (the saved ones stay)
	Report   []string            // dropped settings, unknown nodes
}

// FromYAML reads the coordinator/lead/members format. nodeIDs maps node names to ids.
func FromYAML(text string, nodeIDs map[string]string) (Parsed, error) {
	var probe map[string]any
	if err := yaml.Unmarshal([]byte(text), &probe); err != nil {
		return Parsed{}, msg.Wrap(err, "YAML 格式错误：{reason}", "reason", err.Error())
	}
	if probe == nil {
		return Parsed{}, msg.Err("团队配置是空的")
	}
	if _, old := probe["employees"]; old {
		return Parsed{}, msg.Err("旧平台的 leader/employees 格式已不再支持，请改用 coordinator/lead/members")
	}
	return fromNew(text, nodeIDs)
}

func fromNew(text string, nodeIDs map[string]string) (Parsed, error) {
	var team yamlTeam
	dec := yaml.NewDecoder(bytes.NewReader([]byte(text)))
	dec.KnownFields(true)
	if err := dec.Decode(&team); err != nil {
		return Parsed{}, msg.Wrap(err, "YAML 格式错误：{reason}", "reason", err.Error())
	}
	var p Parsed
	if team.Defaults != nil {
		p.Defaults = &store.RoleDefaults{CompactAtTokens: team.Defaults.CompactAtTokens}
	}
	if team.Coordinator != nil {
		p.add(fromYAMLRole(*team.Coordinator, Coordinator, "coordinator", nodeIDs, &p.Report))
	}
	if team.Lead != nil {
		p.add(fromYAMLRole(*team.Lead, Lead, "lead", nodeIDs, &p.Report))
	}
	for i, m := range team.Members {
		r := fromYAMLRole(m, Member, m.Role, nodeIDs, &p.Report)
		r.Sort = i + 1
		p.add(r)
	}
	return p, nil
}

func (p *Parsed) add(r store.Role) { p.Roles = append(p.Roles, r) }

// yamlMode reads permission_mode, or the legacy skip_permissions flag.
func yamlMode(y yamlRole) string {
	if y.PermissionMode == "" || y.PermissionMode == store.PermLegacyAuto || y.SkipPermissions {
		return store.PermBypass
	}
	return y.PermissionMode
}

// yamlReadOnly reads read_only, else the tier's default; an older export's reviewer (gate review /
// decision) stays read-only.
func yamlReadOnly(y yamlRole, tier string) *bool {
	if y.Gate == "review" || y.Gate == "decision" {
		return ptr(true)
	}
	return orDefault(y.ReadOnly, TierDefaults(tier).ReadOnly)
}

// orDefault is v, or def when omitted.
func orDefault(v *bool, def bool) *bool {
	if v == nil {
		return ptr(def)
	}
	return v
}

// unlessDefault is v for the YAML, nil when it is def.
func unlessDefault(v *bool, def bool) *bool {
	if (v != nil && *v) == def {
		return nil
	}
	return ptr(!def)
}

func fromYAMLRole(y yamlRole, tier, key string, nodeIDs map[string]string, report *[]string) store.Role {
	r := store.Role{Tier: tier, Role: first(y.Role, key), Title: y.Title, Runtime: runtimeOf(y.Type),
		Runtimes: runtimesOf(y.Types), Models: modelsFromYAML(y.Models),
		Description: y.Description, Instructions: y.Instructions, Model: y.Model, Effort: y.Effort,
		PermissionMode: yamlMode(y), CanDelegate: y.CanDelegate, ReadOnly: yamlReadOnly(y, tier),
		PlatformOnly: orDefault(y.PlatformOnly, TierDefaults(tier).PlatformOnly),
		AllowedTools: y.AllowedTools, DisallowedTools: y.DisallowedTools, BuiltinTools: builtinFromYAML(y.BuiltinTools),
		Sandbox: y.Sandbox, MaxTurns: y.MaxTurns,
		TaskKinds: y.TaskKinds, Skills: y.Skills, McpServers: y.McpServers, Servers: y.Servers,
		HiddenCommands: y.HiddenCommands, Commands: commandsFromYAML(y.Commands)}
	contextFromYAML(y.Context, &r)
	r.NodeIDs = resolveNodes(append(nonEmpty(y.Node), y.Nodes...), nodeIDs, r.Role, report)
	r.Agents = agentsFromYAML(y.Agents, nodeIDs, r.Role, report)
	if y.Look != nil {
		r.Look = store.Look{Color: y.Look.Color, Outfit: y.Look.Outfit, Accessory: y.Look.Accessory, Hair: y.Look.Hair}
	}
	return r
}

func runtimeOf(t string) string { return runtimes.FromYAMLType(t) }

func runtimesOf(types []string) []string {
	var out []string
	for _, t := range types {
		out = append(out, runtimeOf(t))
	}
	return out
}

func modelsFromYAML(m map[string]string) map[string]string {
	out := map[string]string{}
	for t, model := range m {
		out[runtimeOf(t)] = model
	}
	return out
}

func resolveNodes(names []string, nodeIDs map[string]string, role string, report *[]string) []string {
	ids := []string{}
	for _, name := range names {
		if id, ok := nodeIDs[name]; ok {
			ids = append(ids, id)
			continue
		}
		*report = append(*report, fmt.Sprintf("%s：没有叫 %s 的节点，已忽略", role, name))
	}
	return ids
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

// ToYAML renders roles in the threads.md format. nodeNames maps ids to names.
func ToYAML(roles []store.Role, defaults store.RoleDefaults, nodeNames map[string]string) (string, error) {
	team := yamlTeam{Members: []yamlRole{}}
	if defaults.CompactAtTokens != nil {
		team.Defaults = &yamlDefaults{CompactAtTokens: defaults.CompactAtTokens}
	}
	for _, r := range roles {
		y := toYAMLRole(r, nodeNames)
		switch r.Tier {
		case Coordinator:
			y.Role = ""
			team.Coordinator = &y
		case Lead:
			y.Role = ""
			team.Lead = &y
		default:
			team.Members = append(team.Members, y)
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(team); err != nil {
		return "", err
	}
	return buf.String(), enc.Close()
}

// yamlModeOf leaves the default (bypass) out of the YAML.
func yamlModeOf(r store.Role) string {
	if r.PermissionMode == store.PermBypass {
		return ""
	}
	return r.PermissionMode
}

func toYAMLRole(r store.Role, nodeNames map[string]string) yamlRole {
	y := yamlRole{Role: r.Role, Title: r.Title, Type: runtimes.Of(r.Runtime).YAMLType, Description: r.Description,
		Instructions: r.Instructions, Model: r.Model, Effort: r.Effort, PermissionMode: yamlModeOf(r),
		CanDelegate: r.CanDelegate, AllowedTools: r.AllowedTools, DisallowedTools: r.DisallowedTools, BuiltinTools: builtinToYAML(r.BuiltinTools),
		Sandbox: r.Sandbox, MaxTurns: r.MaxTurns, TaskKinds: r.TaskKinds, Skills: r.Skills, McpServers: r.McpServers,
		Servers: r.Servers, HiddenCommands: r.HiddenCommands, Commands: commandsToYAML(r.Commands),
		Look:    &yamlLook{Color: r.Look.Color, Outfit: r.Look.Outfit, Accessory: r.Look.Accessory, Hair: r.Look.Hair},
		Context: contextToYAML(r)}
	if list := r.RuntimeList(); len(list) > 1 {
		y.Type = ""
		for _, rt := range list {
			y.Types = append(y.Types, runtimes.Of(rt).YAMLType)
		}
		for rt, m := range r.Models {
			if y.Models == nil {
				y.Models = map[string]string{}
			}
			y.Models[runtimes.Of(rt).YAMLType] = m
		}
	}
	def := TierDefaults(r.Tier)
	y.ReadOnly, y.PlatformOnly = unlessDefault(r.ReadOnly, def.ReadOnly), unlessDefault(r.PlatformOnly, def.PlatformOnly)
	y.Nodes = nodeNamesOf(r.NodeIDs, nodeNames)
	if y.Agents = agentsToYAML(r, nodeNames); y.Agents != nil {
		y.Type, y.Types, y.Model, y.Models, y.Nodes = "", nil, "", nil, nil
	}
	return y
}
