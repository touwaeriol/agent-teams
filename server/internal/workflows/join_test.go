package workflows

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden renders of testdata")

// joinCases is testdata/join_scenarios.json, shared with the web editor's flow.ts: flows with the
// joins JoinScenarios gives them, and GroupName examples.
type joinCases struct {
	Joins []struct {
		Name  string `json:"name"`
		Flow  Flow   `json:"flow"`
		Joins []Join `json:"joins"`
	} `json:"joins"`
	GroupNames []struct{ ID, Group string } `json:"group_names"`
}

func loadJoinCases(t *testing.T) joinCases {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "join_scenarios.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c joinCases
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// TestJoinScenarios (#93 §7.4): parallel, conditional, a condition then parallel, nested forks,
// reject loops left out, more than MaxJoinScenarios scenarios as generic text, optional inputs.
func TestJoinScenarios(t *testing.T) {
	for _, c := range loadJoinCases(t).Joins {
		got, _ := json.Marshal(nilIfEmpty(JoinScenarios(c.Flow)))
		want, _ := json.Marshal(nilIfEmpty(c.Joins))
		if string(got) != string(want) {
			t.Errorf("%s:\n got %s\nwant %s", c.Name, got, want)
		}
	}
}

func nilIfEmpty(j []Join) []Join {
	if len(j) == 0 {
		return nil
	}
	return j
}

func TestGroupName(t *testing.T) {
	for _, c := range loadJoinCases(t).GroupNames {
		if got := GroupName(c.ID); got != c.Group {
			t.Errorf("GroupName(%q) = %q, want %q", c.ID, got, c.Group)
		}
	}
}

// TestTemplateJoins: the joins of the built-in templates are parallel or conditional, as the
// design checked them, and the renders of the templates are the golden files (go test -update).
func TestTemplateJoins(t *testing.T) {
	want := map[string]string{
		"feature":  "contract parallel design,survey; pr_ci parallel dev_a,dev_b,dev_n",
		"bugfix":   "decide parallel reproduce,root_cause; fix conditional decide,fix_ok; test conditional decide,fix_ok; pr_ci parallel fix,test; verify conditional pr_ci,deploy",
		"research": "report parallel code,logs,external",
		"security": "findings parallel code_audit,config_check,net_test; report conditional any_fix,fix_ok,retest",
	}
	for _, tpl := range Templates() {
		d := tpl.Draft()
		Normalize(&d)
		w := Flow{Name: tpl.Name, Description: tpl.Description, Steps: d.Steps, Edges: d.Edges}
		var parts []string
		for _, j := range JoinScenarios(w) {
			parts = append(parts, j.Step+" "+j.Kind+" "+strings.Join(j.Inputs, ","))
		}
		if got := strings.Join(parts, "; "); got != want[tpl.Key] {
			t.Errorf("%s joins: %s, want %s", tpl.Key, got, want[tpl.Key])
		}
		golden(t, "template_"+tpl.Key+".golden", Render(w, nil))
	}
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update)", err)
	}
	if string(want) != got {
		t.Errorf("%s changed; run go test -update and check the diff:\n%s", name, got)
	}
}

// panelFlow is the design's example: A on Claude and B on Codex, each reviewed on another agent,
// then a merge review; plus a Multi step whose id looks like a meeting id, cross reviewed.
func panelFlow() Flow {
	return Flow{Name: "Panel", Steps: []FlowStep{
		{ID: "impl_a", Name: "Impl A", Kind: "work", Role: "dev", Agent: "claude"},
		{ID: "impl_b", Name: "Impl B", Kind: "work", Role: "dev", Agent: "codex", Model: "gpt-5.5"},
		{ID: "rev_a", Name: "Review A", Kind: "review", Agent: "antigravity"},
		{ID: "rev_b", Name: "Review B", Kind: "review", Agent: "claude"},
		{ID: "meet", Name: "Merge review", Kind: "review"},
		{ID: "m2", Name: "Docs", Kind: "work", Multi: &StepMulti{Count: 3, Agents: []string{"claude", "codex"}}},
		{ID: "cross", Name: "Cross review", Kind: "review", Multi: &StepMulti{Count: 2, Agents: []string{"", "gemini"}}},
	}, Edges: []FlowEdge{
		{From: "impl_a", To: "rev_a", Kind: "next"}, {From: "impl_b", To: "rev_b", Kind: "next"},
		{From: "rev_a", To: "meet", Kind: "next"}, {From: "rev_b", To: "meet", Kind: "next"},
		{From: "meet", To: "m2", Kind: "next"}, {From: "m2", To: "cross", Kind: "next"},
	}}
}

// TestRenderMulti: the Agent, Multi, cross review and Join lines with group tasks, the Mermaid
// tags, group names from step ids, and agents no member role has.
func TestRenderMulti(t *testing.T) {
	w := panelFlow()
	text := renderOne(w, Team{Titles: map[string]string{"dev": "开发"}, Agents: map[string]bool{"claude": true, "codex": true}})
	for _, want := range []string{
		`Agent: codex (model gpt-5.5) — pass agent="codex", model="gpt-5.5" to assign_task.`,
		`Agent: antigravity — pass agent="antigravity" to assign_task. No member role has "antigravity": use another agent or ask the user.`,
		`Multi: done independently by 3 members — create 3 assign_task calls with the same group (group="g-m2"), agents claude, codex, any; each copy is a candidate and is not merged by itself.`,
		`Cross review of the candidates of "Docs": create the review tasks (kind=review, a group of their own, depends_on the candidates), read the candidates and the reviews yourself, then assign the landing task with target_branch="panel/<thread no>/<group>" (group "g-m2") naming the candidate to take and what to adopt from the others, or give them up with drop_group.`,
		`Join: waits for all of "Review A", "Review B" (parallel).`,
		`Multi (review): reviewed independently by 2 members — 2 review tasks with the same group (group="cross"), agents any, gemini, each depending on every candidate. No member role has "gemini": use another agent or ask the user.`,
		`s5["Merge review<br/>review"]`,
		`["Docs<br/>work · claude/codex/any ×3"]`,
		`["Cross review<br/>review · any/gemini ×2"]`,
		`["Impl B<br/>开发 · work · codex"]`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("render lacks %s\n%s", want, text)
		}
	}
	golden(t, "panel.golden", text)
}

// TestRenderSubagents (#119): with the project's subagent switch on, Multi steps become subagents
// spawned in one turn and the cross review read-only review subagents, a merge subagent and
// merge_branch; no group task advice is left.
func TestRenderSubagents(t *testing.T) {
	text := renderOne(panelFlow(), Team{Titles: map[string]string{"dev": "开发"}, Subagents: true})
	for _, want := range []string{
		`Multi: done independently by 3 subagents — in one turn, spawn_agent 3 times with the same group label (group="g-m2"), agents claude, codex, any; each copy is a candidate on its own branch and is not merged by itself.`,
		`Multi (review): 2 read-only review subagents — in one turn, spawn_agent 2 times with read_only=true and the same group label (group="cross"), agents any, gemini; each reviews every candidate and scores it.`,
		`Cross review of the candidates of "Docs": once they are back, spawn read-only review subagents (read_only=true; each reviews every candidate and scores it), then 1 merge subagent based on the thread branch (it takes the best-scored candidate and adopts the others' strengths), then merge_branch its branch.`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("render lacks %s\n%s", want, text)
		}
	}
	for _, not := range []string{"assign_task calls with the same group", "panel/<thread no>"} {
		if strings.Contains(text, not) {
			t.Errorf("render with subagents still says %q", not)
		}
	}
	golden(t, "panel_subagents.golden", text)
}

// TestValidateMulti: copies 2–6 with no more agents than copies, agent names and model ids by
// format; Multi on other kinds is dropped by Normalize.
func TestValidateMulti(t *testing.T) {
	ok := FlowDraft{Name: "P", Steps: panelFlow().Steps, Edges: panelFlow().Edges}
	Normalize(&ok)
	if err := Validate(ok); err != nil {
		t.Fatalf("panel flow: %v", err)
	}
	bad := map[string]func(d *FlowDraft){
		"one copy":           func(d *FlowDraft) { d.Steps[5].Multi = &StepMulti{Count: 1} },
		"seven copies":       func(d *FlowDraft) { d.Steps[5].Multi = &StepMulti{Count: 7} },
		"more agents":        func(d *FlowDraft) { d.Steps[5].Multi = &StepMulti{Count: 2, Agents: []string{"a", "b", "c"}} },
		"bad agent":          func(d *FlowDraft) { d.Steps[0].Agent = "co dex" },
		"bad model":          func(d *FlowDraft) { d.Steps[0].Model = "gpt 5" },
	}
	for name, change := range bad {
		d := FlowDraft{Name: "P", Steps: panelFlow().Steps, Edges: panelFlow().Edges}
		change(&d)
		Normalize(&d)
		if err := Validate(d); !IsProblem(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	d := FlowDraft{Name: "P", Steps: panelFlow().Steps, Edges: panelFlow().Edges}
	d.Steps[2].Kind = "decision"
	d.Steps[2].Multi = &StepMulti{Count: 1}
	Normalize(&d)
	if err := Validate(d); err != nil || d.Steps[2].Multi != nil {
		t.Fatalf("Multi on a decision dropped: %v", err)
	}
}
