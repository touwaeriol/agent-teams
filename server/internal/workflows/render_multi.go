package workflows

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// The step detail lines of #93: the agent and model a step binds, its independent copies (Multi),
// its meeting and what it waits for when several arrows point into it (Join).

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
	return head + " — pass " + strings.Join(pass, ", ") + " to assign_task." + unknownAgents(team, s.Agent)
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
	if s.Kind == reviewKind {
		return fmt.Sprintf("Multi (review): reviewed independently by %d members — %d review tasks with the same group (group=%q)%s, each depending on every candidate.%s",
			m.Count, m.Count, group, agents, unknown)
	}
	return fmt.Sprintf("Multi: done independently by %d members — create %d assign_task calls with the same group (group=%q)%s; each copy is a candidate and is not merged by itself.%s",
		m.Count, m.Count, group, agents, unknown)
}

// meetingLine tells the lead how to call start_meeting for a meeting step: the attendees are the
// review steps with an arrow into it.
func meetingLine(w Flow, s FlowStep, byID map[string]FlowStep) string {
	if s.Kind != meetingKind {
		return ""
	}
	var reviews []string
	for _, id := range inputSteps(w, s.ID) {
		if byID[id].Kind == reviewKind {
			reviews = append(reviews, id)
		}
	}
	m := s.Meet
	if m == nil {
		m = &StepMeet{}
	}
	parts := []string{"participants = the reviewers (no review step leads here)", "wait_for = their review tasks"}
	if len(reviews) > 0 {
		parts = []string{"participants = {\"task\": <id>} of each review task of " + quotedNames(reviews, byID), "wait_for = those review tasks"}
	}
	parts = append(parts, "refs = the candidates and the reviews")
	writer := firstNonEmpty(m.Writer, first(reviews))
	if writer != "" {
		parts = append(parts, fmt.Sprintf("writer = {\"task\": <id of %q>}", byID[writer].Name))
	}
	parts = append(parts, hostText(m.Host, byID), landerText(m.Lander, byID))
	if m.MaxMinutes > 0 {
		parts = append(parts, "max_minutes = "+strconv.Itoa(m.MaxMinutes))
	}
	if m.MaxTurns > 0 {
		parts = append(parts, "max_turns = "+strconv.Itoa(m.MaxTurns))
	}
	return "Meeting: call start_meeting with " + strings.Join(parts, ", ") +
		". The writer gives the result in the meeting, the host confirms it and ends the meeting; the landing task then works on the panel branch."
}

func hostText(host string, byID map[string]FlowStep) string {
	switch host {
	case "":
		return "host = the writer"
	case leadRole:
		return `host = "lead"`
	}
	return fmt.Sprintf("host = {\"task\": <id of %q>}", byID[host].Name)
}

func landerText(lander string, byID map[string]FlowStep) string {
	if lander == "" {
		return "no lander (assign the landing task yourself with target_branch)"
	}
	if s, ok := byID[lander]; ok {
		return fmt.Sprintf("lander = the member name of whoever did %q (not claimed yet: leave lander out and assign the landing task yourself with target_branch after the meeting)", s.Name)
	}
	return fmt.Sprintf("lander = %q", lander)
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

func first(list []string) string {
	if len(list) == 0 {
		return ""
	}
	return list[0]
}
