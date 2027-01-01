package workflows

import (
	"fmt"
	"slices"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

var kindText = map[string]string{
	"work":       "work",
	"review":     "review",
	"decision":   "decision",
	approvalKind: "user approval",
}

const renderGuide = `The flow chart is a reference for running the work with subagents: you decide what each step needs (a step that names a role suggests the role for its subagent; steps whose role is the lead, decision steps with no role or the lead's, and summary or wrap-up steps are yours to do). Spawn a subagent (spawn_agent) for each work step; when a step has several "then" arrows, those steps run in parallel: spawn them in the same turn. A "then" arrow is an order, not always a dependency: wait for a step's result before spawning only the steps that need its output (its code or conclusion). The platform does not review the work: for a review step, spawn a read-only subagent (read_only=true) to check what the steps before it produced; check it yourself only when the step does not ask for an independent review. When several arrows point into a step, read the step's Join line: it says which of them to wait for. When a step has several "branch" arrows, take only one: choose by the condition on the line, spawn nothing for the steps of the branches not taken, and at the join wait only for the branch actually taken. When a review or decision step fails, follow its "reject" arrow: have the step it points to redone (message_agent its subagent when it is still running, else spawn a new one with the findings), then run the later steps again. For a "user approval" step, ask the user with ask_user and continue only after they approve; when they do not approve, follow that step's "reject" arrow the same way (redo the step it points to, then ask the user again). Optional steps are done only when the task needs them. Independent subproblems of one thread may each follow a flow of their own and start at the same time. You may adjust the flow or add subagents for cases it does not cover, but say why in your reply. Steps may name an agent and model (pass them to spawn_agent), or be marked "Multi" (several copies of the same work done independently by subagents; candidates are not merged by themselves: the step's Multi line and the review after it say how). The chart is a reference: you may run a Multi step with one subagent when the agents are unavailable or the user does not want the cost, and say so.`

// recordGuide is how the lead tells the platform which flows, and so which delivery and CI mode, apply.
const recordGuide = ` When you start, record the flow you work by with update_plan (flows: its name; several when you combine them): the last step of the recorded flows, Delivery, decides how the thread ends (the strictest of several: manual, then pr, then auto; report only when all say so) and what you do about GitHub CI (by itself the strictest of several: checks, then background, then off). A flow may have no Delivery step: working by it alone, you end the thread with finish when the work is done; recorded with others, it leaves the delivery to them. Record none when you work by none: the thread is then delivered as pr (the PR is left for a person to merge), and nothing is asked of you about GitHub CI (off). Whatever the delivery, a thread that changed no code needs no PR: end it with finish. Once recorded, other flows cannot make the delivery looser.`

const multiGuide = `This project has %d workflows, each for a different kind of work. Before starting each piece of work, pick the flow that best fits it (combine several if needed), say in your reply which flow you are following, then run the work by it. Rules inside every flow:`

// Team is what rendering knows of the user's team: Titles maps member role keys to their titles
// (a key missing there is a role no longer in the team); Agents are the enabled agent ids and
// runtimes of the member roles (nil: unknown, a step's agent is not checked).
type Team struct {
	Titles map[string]string
	Agents map[string]bool
}

// RenderAll is the lead's system prompt section for the project's flows: one flow as Render, several
// under one heading with a note to pick the flow that fits each task.
func RenderAll(flows []Flow, titles map[string]string) string {
	return RenderTeam(flows, Team{Titles: titles})
}

// RenderTeam is RenderAll with the team's agents.
func RenderTeam(flows []Flow, team Team) string {
	if len(flows) == 1 {
		return renderOne(flows[0], team)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Workflows (%d)\n"+multiGuide+" %s\n", len(flows), len(flows), renderGuide+recordGuide)
	for _, w := range flows {
		b.WriteString("\n### Flow: " + w.Name + "\n")
		writeFlow(&b, w, team)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// Render is the flow as the lead's system prompt section; titles maps member role keys to
// their titles (a key missing there is a role no longer in the team).
func Render(w Flow, titles map[string]string) string { return renderOne(w, Team{Titles: titles}) }

func renderOne(w Flow, team Team) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Workflow: %s\n%s\n", w.Name, renderGuide+recordGuide)
	writeFlow(&b, w, team)
	return strings.TrimRight(b.String(), "\n")
}

func writeFlow(b *strings.Builder, w Flow, team Team) {
	titles := team.Titles
	if w.Description != "" {
		b.WriteString("Flow description (written by the user):\n" + w.Description + "\n")
	}
	byID := map[string]FlowStep{}
	for _, s := range w.Steps {
		byID[s.ID] = s
	}
	b.WriteString("\nFlow chart (Mermaid; solid = then, solid with a condition = branch, dashed = reject):\n")
	b.WriteString(Mermaid(w, titles))
	b.WriteString("\n\nEach step in detail (in flow order):\n")
	joins := map[string]Join{}
	for _, j := range JoinScenarios(w) {
		joins[j.Step] = j
	}
	for i, s := range Ordered(w) {
		fmt.Fprintf(b, "%d. %s (%s)\n", i+1, s.Name, strings.Join(nonEmpty(roleText(s, titles), kindText[s.Kind], optionalText(s, "optional, do it only when needed")), ", "))
		lines := nonEmpty(instructionsLine(s), agentLine(s, team), multiLine(s, team), crossLine(w, s, byID, team),
			joinLine(joins, s.ID, byID), outgoing(w, s.ID, byID))
		for _, l := range lines {
			b.WriteString("   " + l + "\n")
		}
	}
	if w.NoDelivery {
		fmt.Fprintf(b, "%d. No delivery step: when the work is done, end the thread with finish; your final report is the result. This flow asks for no PR, no merge and no look at GitHub CI. When code changed, name the branch and what is on it in the report.\n", len(w.Steps)+1)
		return
	}
	fmt.Fprintf(b, "%d. Delivery (交付, the last step, set by the user: you can neither change nor skip it)\n   %s: %s\n   GitHub CI %s: %s\n",
		len(w.Steps)+1, w.Delivery, core.DeliveryHow[w.Delivery], w.CI, core.CIHow[w.CI])
}

func instructionsLine(s FlowStep) string {
	if s.Instructions == "" {
		return ""
	}
	return "Instructions: " + indent(s.Instructions)
}

// Mermaid is the flow as a Mermaid flowchart (left to right), the same chart the user drew.
func Mermaid(w Flow, titles map[string]string) string {
	ids := map[string]string{}
	var b strings.Builder
	b.WriteString("```mermaid\nflowchart LR\n")
	for i, s := range Ordered(w) {
		ids[s.ID] = fmt.Sprintf("s%d", i+1)
		meta := strings.Join(nonEmpty(mermaidText(shortRole(s, titles)), kindText[s.Kind], mermaidText(agentTag(s)), optionalText(s, "optional")), " · ")
		fmt.Fprintf(&b, "  %s[\"%s<br/>%s\"]\n", ids[s.ID], mermaidText(s.Name), meta)
	}
	for _, e := range w.Edges {
		from, to := ids[e.From], ids[e.To]
		switch {
		case e.Kind == rejectEdge:
			fmt.Fprintf(&b, "  %s -.->|\"%s\"| %s\n", from, mermaidText(firstNonEmpty(e.Label, "reject")), to)
		case e.Label != "":
			fmt.Fprintf(&b, "  %s -->|\"%s\"| %s\n", from, mermaidText(e.Label), to)
		default:
			fmt.Fprintf(&b, "  %s --> %s\n", from, to)
		}
	}
	b.WriteString("```")
	return b.String()
}

func shortRole(s FlowStep, titles map[string]string) string {
	if s.Role == "" || s.Role == leadRole {
		return s.Role
	}
	if t := titles[s.Role]; t != "" {
		return t
	}
	return s.Role
}

// mermaidText keeps a label inside its quotes and on one line.
func mermaidText(v string) string {
	return strings.NewReplacer(`"`, "#quot;", "\n", " ", "\r", " ", "`", "'").Replace(v)
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// optionalText is text for an optional step, else "".
func optionalText(s FlowStep, text string) string {
	if s.Optional {
		return text
	}
	return ""
}

// nonEmpty is the values without the empty ones (values itself is left alone).
func nonEmpty(values ...string) []string {
	return slices.DeleteFunc(slices.Clone(values), func(v string) bool { return v == "" })
}

func roleText(s FlowStep, titles map[string]string) string {
	switch {
	case s.Role == "":
		return ""
	case s.Role == leadRole:
		return "the lead: you"
	}
	if t, ok := titles[s.Role]; ok && t != "" && t != s.Role {
		return "role " + t + " (" + s.Role + ")"
	}
	if _, ok := titles[s.Role]; ok {
		return "role " + s.Role
	}
	return "role " + s.Role + ", no longer on the team: use a suitable role instead"
}

func outgoing(w Flow, from string, byID map[string]FlowStep) string {
	var next, labels, back []string
	branch := map[string][]string{} // a label's targets: one branch may lead to several steps
	for _, e := range w.Edges {
		if e.From != from {
			continue
		}
		name := byID[e.To].Name
		switch e.Kind {
		case branchEdge:
			if branch[e.Label] == nil {
				labels = append(labels, e.Label)
			}
			branch[e.Label] = append(branch[e.Label], name)
		case rejectEdge:
			back = append(back, labelled(name, e.Label))
		case nextEdge:
			next = append(next, labelled(name, e.Label))
		}
	}
	var parts []string
	if len(next) > 0 {
		parts = append(parts, "then → "+strings.Join(next, ", "))
	}
	if len(labels) > 0 {
		conds := make([]string, len(labels))
		for i, l := range labels {
			conds[i] = "if " + l + " → " + strings.Join(branch[l], ", ")
		}
		parts = append(parts, "take only one by condition: "+strings.Join(conds, "; "))
	}
	if len(back) > 0 {
		parts = append(parts, "on failure, back to → "+strings.Join(back, ", "))
	}
	return strings.Join(parts, "; ")
}

func labelled(name, label string) string {
	if label == "" {
		return name
	}
	return name + " (" + label + ")"
}

func indent(text string) string { return strings.ReplaceAll(text, "\n", "\n   ") }

// Ordered lists the steps in flow order: Kahn's algorithm over the next and branch edges, ties (and steps
// on a cycle) in the order they were saved.
func Ordered(w Flow) []FlowStep {
	in := map[string]int{}
	for _, e := range w.Edges {
		if forward(e) {
			in[e.To]++
		}
	}
	done := map[string]bool{}
	out := make([]FlowStep, 0, len(w.Steps))
	for len(out) < len(w.Steps) {
		s, ok := nextReady(w.Steps, in, done)
		if !ok {
			s = firstLeft(w.Steps, done) // a cycle: take the earliest saved step left
		}
		done[s.ID] = true
		out = append(out, s)
		for _, e := range w.Edges {
			if forward(e) && e.From == s.ID {
				in[e.To]--
			}
		}
	}
	return out
}

func nextReady(steps []FlowStep, in map[string]int, done map[string]bool) (FlowStep, bool) {
	for _, s := range steps {
		if !done[s.ID] && in[s.ID] <= 0 {
			return s, true
		}
	}
	return FlowStep{}, false
}

func firstLeft(steps []FlowStep, done map[string]bool) FlowStep {
	for _, s := range steps {
		if !done[s.ID] {
			return s
		}
	}
	return FlowStep{}
}

func forward(e FlowEdge) bool { return e.Kind == nextEdge || e.Kind == branchEdge }
