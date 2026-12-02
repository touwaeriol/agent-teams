package workflows

import (
	"slices"
	"strings"
)

// What a step with several inputs waits for (#93 design §7.4). Reject arrows are loops back and
// never count; an input is a step with a "then" or "branch" arrow into the join.
const (
	JoinParallel    = "parallel"    // one scenario: wait for every input
	JoinConditional = "conditional" // each scenario has one input: wait for the branch taken
	JoinScenario    = "scenarios"   // per scenario: which branches lead to which inputs
	JoinGeneric     = "generic"     // too many scenarios to list (MaxJoinScenarios)
)

// MaxJoinScenarios is how many scenarios a Join line lists before it falls back to generic text;
// maxJoinCombos bounds the branch combinations enumerated (more: generic as well).
const (
	MaxJoinScenarios = 8
	maxJoinCombos    = 256
	maxJoinTerms     = 64
)

// Choice is one fork taking one of its branches (the label of its branch arrows).
type Choice struct {
	Step   string `json:"step"`
	Branch string `json:"branch"`
}

// Scenario is one way through the forks before a join and the inputs active then; When lists the
// choices every combination of the scenario shares (empty: no single choice tells it apart).
type Scenario struct {
	When []Choice `json:"when"`
	Wait []string `json:"wait"`
}

// Join is what a step with two or more inputs waits for. Inputs are its input steps in flow
// order; Optional is set when an input step is optional.
type Join struct {
	Step      string     `json:"step"`
	Kind      string     `json:"kind"`
	Inputs    []string   `json:"inputs"`
	Scenarios []Scenario `json:"scenarios,omitempty"`
	Optional  bool       `json:"optional,omitempty"`
}

// term is a conjunction of choices (fork step → branch): a way to reach a step.
type term map[string]string

// cond is a disjunction of terms; nil means not reached (no way in), {{}} always reached.
type cond []term

// JoinScenarios lists the joins of the flow (steps with two or more inputs) in flow order.
func JoinScenarios(w Flow) []Join {
	reach, cut := reachConds(w)
	var out []Join
	for _, s := range Ordered(w) {
		if j, ok := joinOf(w, s.ID, reach, cut); ok {
			out = append(out, j)
		}
	}
	return out
}

// joinOf is the join at step id (ok=false: fewer than two inputs); an input whose condition was
// cut short (cut) makes it generic, as the scenarios would be wrong.
func joinOf(w Flow, id string, reach map[string]cond, cut map[string]bool) (Join, bool) {
	inputs, conds := joinInputs(w, id, reach)
	if len(inputs) < 2 {
		return Join{}, false
	}
	j := Join{Step: id, Inputs: inputs, Optional: slices.ContainsFunc(w.Steps, func(s FlowStep) bool {
		return s.Optional && slices.Contains(inputs, s.ID)
	})}
	scenarios, ok := scenariosOf(w, inputs, conds)
	ok = ok && !slices.ContainsFunc(inputs, func(in string) bool { return cut[in] })
	j.Kind = joinKind(scenarios, ok)
	if j.Kind == JoinScenario {
		j.Scenarios = scenarios
	}
	return j, true
}

func joinKind(scenarios []Scenario, ok bool) string {
	switch {
	case !ok || len(scenarios) > MaxJoinScenarios:
		return JoinGeneric
	case len(scenarios) <= 1:
		return JoinParallel
	case !slices.ContainsFunc(scenarios, func(s Scenario) bool { return len(s.Wait) != 1 }):
		return JoinConditional
	}
	return JoinScenario
}

// joinInputs are the steps with a forward arrow into id, in flow order, each with the condition
// under which one of its arrows into id is taken.
func joinInputs(w Flow, id string, reach map[string]cond) ([]string, map[string]cond) {
	conds := map[string]cond{}
	for _, e := range w.Edges {
		if forward(e) && e.To == id {
			conds[e.From] = append(conds[e.From], edgeCond(e, reach)...)
		}
	}
	var inputs []string
	for _, s := range Ordered(w) {
		if _, ok := conds[s.ID]; ok {
			inputs = append(inputs, s.ID)
		}
	}
	return inputs, conds
}

// reachConds is, for every step, the condition under which the flow gets there, built in flow
// order (a step on a cycle counts an arrow from a later step as always taken). cut marks the
// steps whose condition exceeded maxJoinTerms, or comes from such a step, and so is incomplete.
func reachConds(w Flow) (reach map[string]cond, cut map[string]bool) {
	reach, cut = map[string]cond{}, map[string]bool{}
	for _, s := range Ordered(w) {
		var c cond
		ins := 0
		for _, e := range w.Edges {
			if forward(e) && e.To == s.ID {
				ins++
				c = append(c, edgeCond(e, reach)...)
				cut[s.ID] = cut[s.ID] || cut[e.From]
			}
		}
		if ins == 0 {
			c = cond{term{}}
		}
		var over bool
		reach[s.ID], over = dedupe(c)
		cut[s.ID] = cut[s.ID] || over
	}
	return reach, cut
}

// edgeCond is when arrow e is taken: its source is reached and, for a branch, takes its label.
func edgeCond(e FlowEdge, reach map[string]cond) cond {
	from, ok := reach[e.From]
	if !ok {
		from = cond{term{}}
	}
	if e.Kind != branchEdge {
		return from
	}
	var out cond
	for _, t := range from {
		if got, has := t[e.From]; has && got != e.Label {
			continue // the source took another branch on the way here (a loop)
		}
		n := term{e.From: e.Label}
		for k, v := range t {
			n[k] = v
		}
		out = append(out, n)
	}
	return out
}

// dedupe drops repeated terms and caps the condition's size; over reports a cut (a join that
// depends on it is generic).
func dedupe(c cond) (_ cond, over bool) {
	seen := map[string]bool{}
	var out cond
	for _, t := range c {
		k := termKey(t)
		if !seen[k] {
			seen[k] = true
			out = append(out, t)
		}
	}
	if len(out) > maxJoinTerms {
		return out[:maxJoinTerms], true
	}
	return out, false
}

func termKey(t term) string {
	keys := make([]string, 0, len(t))
	for k, v := range t {
		keys = append(keys, k+"\x00"+v)
	}
	slices.Sort(keys)
	return strings.Join(keys, "\x01")
}

// scenariosOf enumerates the branches of every fork the inputs' conditions name and groups the
// combinations by the inputs active in them (none active: dropped); ok=false when there are too
// many combinations to enumerate.
func scenariosOf(w Flow, inputs []string, conds map[string]cond) ([]Scenario, bool) {
	forks := forksOf(w, inputs, conds)
	combos, ok := combinations(forks)
	if !ok {
		return nil, false
	}
	var out []Scenario
	var groups [][]term
	for _, combo := range combos {
		wait := activeInputs(inputs, conds, combo)
		if len(wait) == 0 {
			continue
		}
		i := slices.IndexFunc(out, func(s Scenario) bool { return slices.Equal(s.Wait, wait) })
		if i < 0 {
			out, groups = append(out, Scenario{Wait: wait}), append(groups, nil)
			i = len(out) - 1
		}
		groups[i] = append(groups[i], combo)
	}
	for i := range out {
		out[i].When = commonChoices(forks, groups[i])
	}
	return out, true
}

// fork is a step whose branch arrows a condition names, with its branches in arrow order.
type fork struct {
	step     string
	branches []string
}

func forksOf(w Flow, inputs []string, conds map[string]cond) []fork {
	named := map[string]bool{}
	for _, id := range inputs {
		for _, t := range conds[id] {
			for k := range t {
				named[k] = true
			}
		}
	}
	var out []fork
	for _, s := range Ordered(w) {
		if !named[s.ID] {
			continue
		}
		f := fork{step: s.ID}
		for _, e := range w.Edges {
			if e.Kind == branchEdge && e.From == s.ID && !slices.Contains(f.branches, e.Label) {
				f.branches = append(f.branches, e.Label)
			}
		}
		out = append(out, f)
	}
	return out
}

// combinations are every choice of one branch per fork (ok=false past maxJoinCombos).
func combinations(forks []fork) ([]term, bool) {
	out := []term{{}}
	for _, f := range forks {
		if len(out)*len(f.branches) > maxJoinCombos {
			return nil, false
		}
		var next []term
		for _, t := range out {
			for _, b := range f.branches {
				n := term{f.step: b}
				for k, v := range t {
					n[k] = v
				}
				next = append(next, n)
			}
		}
		out = next
	}
	return out, true
}

func activeInputs(inputs []string, conds map[string]cond, combo term) []string {
	var out []string
	for _, id := range inputs {
		if slices.ContainsFunc(conds[id], func(t term) bool { return holds(t, combo) }) {
			out = append(out, id)
		}
	}
	return out
}

func holds(t, combo term) bool {
	for k, v := range t {
		if combo[k] != v {
			return false
		}
	}
	return true
}

// commonChoices are the forks' choices shared by every combination of a scenario.
func commonChoices(forks []fork, combos []term) []Choice {
	out := []Choice{}
	for _, f := range forks {
		b := combos[0][f.step]
		if !slices.ContainsFunc(combos, func(t term) bool { return t[f.step] != b }) {
			out = append(out, Choice{Step: f.step, Branch: b})
		}
	}
	return out
}
