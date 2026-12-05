package workflows

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The step detail lines of #93: the agent and model a step binds, its independent copies (Multi),
// the cross review of copies (#119: subagents when the project has them, else group tasks) and
// what it waits for when several arrows point into it (Join).

// agentTag is the Mermaid note of a step's agents: "codex", "claude/codex ×3", "any/gemini ×2", "×2".
func agentTag(s FlowStep) string {
	if s.Multi == nil {
		return s.Agent
	}
	agents := strings.Join(copyAgents(s.Multi), "/")
	return strings.TrimSpace(firstNonEmpty(agents, s.Agent) + " ×" + strconv.Itoa(s.Multi.Count))
}

// copyAgents is the agent of each copy, "any" where unset (nil when no copy names one).
func copyAgents(m *StepMulti) []string {
	if len(nonEmpty(m.Agents...)) == 0 {
		return nil
	}
	list := make([]string, m.Count)
	for i := range list {
		list[i] = "any"
		if i < len(m.Agents) && m.Agents[i] != "" {
			list[i] = m.Agents[i]
		}
	}
	return list
}

func agentLine(s FlowStep, team Team) string {
	if s.Agent == "" && s.Model == "" {
		return ""
	}
	var pass []string
	head := "Model: " + s.Model
	if s.Agent != "" {
		pass = append(pass, fmt.Sprintf("agent=%q", s.Agent))
		head = "Agent: " + s.Agent
		if s.Model != "" {
			head += " (model " + s.Model + ")"
		}
	}
	if s.Model != "" {
		pass = append(pass, fmt.Sprintf("model=%q", s.Model))
	}
	tool := "assign_task"
	if team.Subagents {
		tool = "spawn_agent"
	}
	return head + " — pass " + strings.Join(pass, ", ") + " to " + tool + "." + unknownAgents(team, s.Agent)
}

// unknownAgents marks the agents no member role has (nothing when the team's agents are unknown).
func unknownAgents(team Team, agents ...string) string {
	if team.Agents == nil {
		return ""
	}
	var missing []string
	for _, a := range nonEmpty(agents...) {
		if !team.Agents[a] {
			missing = append(missing, fmt.Sprintf("%q", a))
		}
	}
	if len(missing) == 0 {
		return ""
	}
	return " No member role has " + strings.Join(missing, ", ") + ": use another agent or ask the user."
}

func multiLine(s FlowStep, team Team) string {
	m := s.Multi
	if m == nil {
		return ""
	}
	agents := ""
	if list := copyAgents(m); list != nil {
		agents = ", agents " + strings.Join(list, ", ")
	}
	group, unknown := GroupName(s.ID), unknownAgents(team, m.Agents...)
	review := s.Kind == reviewKind
	switch {
	case team.Subagents && review:
		return fmt.Sprintf("Multi (review): %d read-only review subagents — in one turn, spawn_agent %d times with read_only=true and the same group label (group=%q)%s; each reviews every candidate and scores it.%s",
			m.Count, m.Count, group, agents, unknown)
	case team.Subagents:
		return fmt.Sprintf("Multi: done independently by %d subagents — in one turn, spawn_agent %d times with the same group label (group=%q)%s; each copy is a candidate on its own branch and is not merged by itself.%s",
			m.Count, m.Count, group, agents, unknown)
	case review:
		return fmt.Sprintf("Multi (review): reviewed independently by %d members — %d review tasks with the same group (group=%q)%s, each depending on every candidate.%s",
			m.Count, m.Count, group, agents, unknown)
	}
	return fmt.Sprintf("Multi: done independently by %d members — create %d assign_task calls with the same group (group=%q)%s; each copy is a candidate and is not merged by itself.%s",
		m.Count, m.Count, group, agents, unknown)
}

// crossLine tells the lead how a review step settles the candidates of the Multi work steps that
// lead into it (a #93 meeting step of an old flow is such a review).
func crossLine(w Flow, s FlowStep, byID map[string]FlowStep, team Team) string {
	if s.Kind != reviewKind {
		return ""
	}
	var multi []string
	for _, id := range inputSteps(w, s.ID) {
		if in := byID[id]; in.Kind == "work" && in.Multi != nil {
			multi = append(multi, id)
		}
	}
	if len(multi) == 0 {
		return ""
	}
	names, groups := quotedNames(multi, byID), groupList(multi)
	if team.Subagents {
		return "Cross review of the candidates of " + names + ": once they are back, spawn read-only review subagents (read_only=true; each reviews every candidate and scores it), " +
			"then 1 merge subagent based on the thread branch (it takes the best-scored candidate and adopts the others' strengths), then merge_branch its branch."
	}
	return "Cross review of the candidates of " + names + ": create the review tasks (kind=review, a group of their own, depends_on the candidates), read the candidates and the reviews yourself, " +
		"then assign the landing task with target_branch=\"panel/<thread no>/<group>\" (group " + groups + ") naming the candidate to take and what to adopt from the others, or give them up with drop_group."
}

func groupList(ids []string) string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = fmt.Sprintf("%q", GroupName(id))
	}
	return strings.Join(out, ", ")
}

// joinLine is what a step with several inputs waits for ("" for one input).
func joinLine(joins map[string]Join, id string, byID map[string]FlowStep) string {
	j, ok := joins[id]
	if !ok {
		return ""
	}
	skip := ""
	if j.Optional {
		skip = " (skip optional inputs you did not create)"
	}
	switch j.Kind {
	case JoinParallel:
		return "Join: waits for all of " + quotedNames(j.Inputs, byID) + " (parallel)" + skip + "."
	case JoinConditional:
		return "Join: waits only for the branch actually taken among " + quotedNames(j.Inputs, byID) + " (conditional)."
	case JoinScenario:
		parts := make([]string, len(j.Scenarios))
		for i, sc := range j.Scenarios {
			parts[i] = whenText(sc.When, byID) + ", wait for " + andNames(sc.Wait, byID)
		}
		return "Join: " + strings.Join(parts, "; ") + skip + "."
	}
	return "Join: waits for the inputs on the branches actually taken (several conditions lead here; check which steps you created)."
}

func whenText(when []Choice, byID map[string]FlowStep) string {
	if len(when) == 0 {
		return "otherwise"
	}
	parts := make([]string, len(when))
	for i, c := range when {
		parts[i] = fmt.Sprintf("%q took %q", byID[c.Step].Name, c.Branch)
	}
	return "if " + strings.Join(parts, " and ")
}

// inputSteps are the steps with a "then" or "branch" arrow into id, in arrow order.
func inputSteps(w Flow, id string) []string {
	var out []string
	for _, e := range w.Edges {
		if forward(e) && e.To == id && !slices.Contains(out, e.From) {
			out = append(out, e.From)
		}
	}
	return out
}

func quoted(ids []string, byID map[string]FlowStep) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = fmt.Sprintf("%q", byID[id].Name)
	}
	return out
}

func quotedNames(ids []string, byID map[string]FlowStep) string {
	return strings.Join(quoted(ids, byID), ", ")
}

// andNames is "a", "a" and "b", "a", "b" and "c".
func andNames(ids []string, byID map[string]FlowStep) string {
	q := quoted(ids, byID)
	if len(q) == 1 {
		return q[0]
	}
	return strings.Join(q[:len(q)-1], ", ") + " and " + q[len(q)-1]
}
