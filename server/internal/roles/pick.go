package roles

import (
	"slices"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Efforts are the effort levels a pick or a role may name ("" = the role's / the runtime's default).
var Efforts = []string{"", "low", "medium", "high", "xhigh", "max"}

// missingAgent is the problem of a pick naming an agent its role does not have, by tier.
var missingAgent = map[string]string{Coordinator: "统筹岗位里没有方案 {agent}", Lead: "组长岗位里没有方案 {agent}"}

// PickProblem is what is wrong with a project's agent pick: the field (agent, model, effort) and why.
type PickProblem struct {
	Field   string
	Message msg.Text
}

// TierRole is the user's role template of a tier (coordinator, lead), else the built-in one.
func TierRole(list []store.Role, tier string) store.Role {
	if i := slices.IndexFunc(list, func(r store.Role) bool { return r.Tier == tier }); i >= 0 {
		return list[i]
	}
	defaults := Defaults(DefaultLooks())
	return defaults[slices.IndexFunc(defaults, func(r store.Role) bool { return r.Tier == tier })]
}

// CheckPick checks a project's agent pick (#151) against the role it picks in and returns it with
// the agent resolved to its id (a runtime names the role's first agent of it; disabled agents
// count). auto lets the agent be empty (the lead's: its role's enabled agents by load), with no model.
func CheckPick(r store.Role, p store.AgentPick, auto bool) (store.AgentPick, *PickProblem) {
	p.Agent, p.Model = strings.TrimSpace(p.Agent), strings.TrimSpace(p.Model)
	if !slices.Contains(Efforts, p.Effort) {
		return p, &PickProblem{"effort", msg.T("思考强度只能是 low、medium、high、xhigh 或 max")}
	}
	if p.Model != "" && !composer.ValidModel(p.Model) {
		return p, &PickProblem{"model", msg.T(composer.ModelFormatProblem)}
	}
	if p.Agent == "" {
		switch {
		case !auto:
			return p, &PickProblem{"agent", msg.T("请选一个统筹方案")}
		case p.Model != "":
			return p, &PickProblem{"model", msg.T("自动分配方案时不能指定模型")}
		}
		return p, nil
	}
	a, ok := r.AgentByRef(p.Agent)
	if !ok {
		return p, &PickProblem{"agent", msg.T(missingAgent[r.Tier], "agent", p.Agent)}
	}
	p.Agent = a.ID
	if p.Model != "" && !runtimes.Of(a.Runtime).Runs(p.Model) {
		return p, &PickProblem{"model", msg.T("这个模型不能在所选方案的运行时上跑，请换一个模型或方案")}
	}
	if bad := EffortProblem(a.Runtime, p.Effort); bad != nil {
		return p, &PickProblem{"effort", *bad}
	}
	return p, nil
}

// EffortProblem is why runtime cannot run a role effort of level e (nil when it can): Codex takes
// none, Antigravity only its own levels (runtimes.RoleEfforts).
func EffortProblem(runtime, e string) *msg.Text {
	rt := runtimes.Of(runtime)
	switch {
	case rt.TakesEffort(e):
		return nil
	case len(rt.RoleEfforts()) == 0:
		m := msg.T("{runtime} 方案不支持设置思考强度", "runtime", rt.Title)
		return &m
	}
	m := msg.T("{runtime} 方案的思考强度只能是 {levels}", "runtime", rt.Title, "levels", strings.Join(rt.RoleEfforts(), "、"))
	return &m
}

// FirstAgentOf is the role's first enabled agent of the runtime ("" when it has none).
func FirstAgentOf(r store.Role, runtime string) string {
	on := r.EnabledAgents()
	if i := slices.IndexFunc(on, func(a store.RoleAgent) bool { return a.Runtime == runtime }); i >= 0 {
		return on[i].ID
	}
	return ""
}
