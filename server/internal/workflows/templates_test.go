package workflows

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// TestTemplates: the built-in flows are valid with no team, match the design's step counts,
// name no member role (only the lead), send every user approval back or branch around it, and
// render with no member role.
func TestTemplates(t *testing.T) {
	want := []struct {
		key   string
		steps int
		on    bool
		ends  string
	}{{"feature", 9, true, "pr"}, {"bugfix", 11, true, "pr"}, {"research", 7, true, "report"}, {"security", 11, false, "pr"}}
	list := Templates()
	if len(list) != len(want) {
		t.Fatalf("%d templates", len(list))
	}
	for i, tpl := range list {
		w := want[i]
		if tpl.Key != w.key || len(tpl.Steps) != w.steps || tpl.EnabledByDefault != w.on || tpl.Delivery != w.ends {
			t.Fatalf("template %d = %s, %d steps, on %v; want %+v", i, tpl.Key, len(tpl.Steps), tpl.EnabledByDefault, w)
		}
		d := tpl.Draft()
		Normalize(&d)
		if err := Validate(d); err != nil {
			t.Fatalf("%s: %v", tpl.Key, err)
		}
		checkTemplateShape(t, tpl)
		text := strings.Replace(Render(Flow{Name: tpl.Name, Description: tpl.Description, Steps: d.Steps, Edges: d.Edges}, nil), renderGuide, "", 1)
		if strings.Contains(text, "role ") {
			t.Fatalf("%s renders a member role:\n%s", tpl.Key, text)
		}
	}
}

// TestTemplatesTranslated: the web app saves a template in the user's language, so every
// locale's texts must still fit the flow limits (a long edge label is a 422 on 从模板新建).
func TestTemplatesTranslated(t *testing.T) {
	files, err := filepath.Glob("../../../web/src/i18n/locales/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("locales %v %v", files, err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		tr := func(k string) string {
			if v, ok := m[k]; ok {
				return v
			}
			return k
		}
		for _, tpl := range Templates() {
			d := tpl.Draft()
			d.Name, d.Description = tr(d.Name), tr(d.Description)
			d.Steps, d.Edges = slices.Clone(d.Steps), slices.Clone(d.Edges)
			for i := range d.Steps {
				d.Steps[i].Name, d.Steps[i].Instructions = tr(d.Steps[i].Name), tr(d.Steps[i].Instructions)
			}
			for i := range d.Edges {
				d.Edges[i].Label = tr(d.Edges[i].Label)
			}
			Normalize(&d)
			if err := Validate(d); err != nil {
				t.Errorf("%s %s: %v", filepath.Base(f), tpl.Key, err)
			}
		}
	}
}

// TestTemplateParallel: the development flows fork work in parallel, hand merging to the lead and
// ask the user nothing in 功能开发 (#104).
func TestTemplateParallel(t *testing.T) {
	byKey := map[string]Template{}
	for _, tpl := range Templates() {
		byKey[tpl.Key] = tpl
	}
	parallel := func(tpl Template, step string) []string {
		for _, j := range JoinScenarios(Flow{Steps: tpl.Steps, Edges: tpl.Edges}) {
			if j.Step == step && j.Kind == JoinParallel {
				return j.Inputs
			}
		}
		return nil
	}
	for _, c := range []struct{ key, join, inputs string }{
		{"bugfix", "decide", "reproduce,root_cause"},
		{"feature", "contract", "design,survey"},
		{"research", "report", "code,logs,external"},
	} {
		if got := strings.Join(parallel(byKey[c.key], c.join), ","); got != c.inputs {
			t.Errorf("%s: %s joins %q in parallel, want %q", c.key, c.join, got, c.inputs)
		}
	}
	for _, key := range []string{"feature", "bugfix"} {
		i := slices.IndexFunc(byKey[key].Steps, func(s FlowStep) bool { return s.ID == "pr_ci" })
		if i < 0 || byKey[key].Steps[i].Role != leadRole {
			t.Errorf("%s: merging is not the lead's", key)
		}
	}
	// 开发 N is a placeholder for more parts: optional, so the review skips it when not created.
	joins := JoinScenarios(Flow{Steps: byKey["feature"].Steps, Edges: byKey["feature"].Edges})
	if !slices.ContainsFunc(joins, func(j Join) bool { return j.Step == "code_review" && j.Optional }) {
		t.Error("feature: 开发 N is not optional at the code review")
	}
	if slices.ContainsFunc(byKey["feature"].Steps, func(s FlowStep) bool { return s.Kind == approvalKind }) {
		t.Error("feature asks the user to approve a step")
	}
}

// TestTemplateCodeReview: in both development flows every step that changes code joins in the code
// review, the only way to the merge; a failed review goes back to each, and the lead does not do it.
func TestTemplateCodeReview(t *testing.T) {
	impls := map[string][]string{"feature": {"dev_a", "dev_b", "dev_n"}, "bugfix": {"fix", "test"}}
	for _, tpl := range Templates() {
		want, ok := impls[tpl.Key]
		if !ok {
			continue
		}
		i := slices.IndexFunc(tpl.Steps, func(s FlowStep) bool { return s.ID == "code_review" })
		if i < 0 {
			t.Fatalf("%s has no code review", tpl.Key)
		}
		review := tpl.Steps[i]
		if review.Kind != reviewKind || review.Role != "" || review.Optional {
			t.Errorf("%s: code review is %+v", tpl.Key, review)
		}
		for _, rule := range []string{"抽象", "复用", "解耦", "低嵌套", "简洁", "低侵入"} {
			if !strings.Contains(review.Instructions, rule) {
				t.Errorf("%s: code review does not check %s", tpl.Key, rule)
			}
		}
		if !slices.ContainsFunc(JoinScenarios(Flow{Steps: tpl.Steps, Edges: tpl.Edges}), func(j Join) bool {
			return j.Step == review.ID && j.Kind == JoinParallel && slices.Equal(j.Inputs, want)
		}) {
			t.Errorf("%s: %v do not join in parallel at the code review", tpl.Key, want)
		}
		var back, beforeMerge []string
		for _, e := range tpl.Edges {
			if e.Kind == rejectEdge && e.From == review.ID {
				back = append(back, e.To)
			}
			if e.Kind != rejectEdge && e.To == "pr_ci" {
				beforeMerge = append(beforeMerge, e.From)
			}
		}
		if !slices.Equal(back, want) {
			t.Errorf("%s: a failed review goes back to %v, want %v", tpl.Key, back, want)
		}
		if !slices.Equal(beforeMerge, []string{review.ID}) {
			t.Errorf("%s: the merge follows %v, want only the code review", tpl.Key, beforeMerge)
		}
	}
}

func checkTemplateShape(t *testing.T, tpl Template) {
	t.Helper()
	has := func(kind, from, to string) bool {
		return slices.ContainsFunc(tpl.Edges, func(e FlowEdge) bool {
			return e.Kind == kind && (from == "" || e.From == from) && (to == "" || e.To == to)
		})
	}
	if !has(rejectEdge, "", "") {
		t.Fatalf("%s has no reject edge", tpl.Key)
	}
	at := map[[2]float64]string{}
	for _, s := range tpl.Steps {
		pos := [2]float64{s.X, s.Y}
		if other, taken := at[pos]; taken {
			t.Fatalf("%s steps %s and %s overlap on the canvas", tpl.Key, other, s.ID)
		}
		at[pos] = s.ID
		if s.Role != "" && s.Role != leadRole {
			t.Fatalf("%s step %s names role %q", tpl.Key, s.ID, s.Role)
		}
		// Decisions are the lead's.
		if s.Kind == "decision" && s.Role != leadRole {
			t.Fatalf("%s decision %s is not the lead's", tpl.Key, s.ID)
		}
		// A step that branches only branches, so the lead takes exactly one way out.
		if has(branchEdge, s.ID, "") && has(nextEdge, s.ID, "") {
			t.Fatalf("%s step %s mixes branch and then edges", tpl.Key, s.ID)
		}
		// A user approval needs a way out when the user says no: its reject edge, a branch
		// out of it, or a branch into it (the other branch is the "no" path).
		if s.Kind == approvalKind && !has(rejectEdge, s.ID, "") && !has(branchEdge, s.ID, "") && !has(branchEdge, "", s.ID) {
			t.Fatalf("%s approval %s has no reject or branch", tpl.Key, s.ID)
		}
	}
}

// TestCreateAll: all drafts or none; the per-user limit counts the drafts of the batch.
func TestCreateAll(t *testing.T) {
	ctx := context.Background()
	pool, err := store.OpenPool(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash, workflows_seeded_at) VALUES ('u1','a@x','h',now())`); err != nil {
		t.Fatal(err)
	}
	var drafts []FlowDraft
	for _, tpl := range Templates() {
		d := tpl.Draft()
		Normalize(&d)
		drafts = append(drafts, d)
	}
	if _, err := CreateAll(ctx, pool, "u1", append(slices.Clone(drafts), drafts[0])); !IsProblem(err) {
		t.Fatalf("duplicate in batch: %v", err)
	}
	if list, _ := List(ctx, pool, "u1"); len(list) != 0 {
		t.Fatalf("failed batch left %d flows", len(list))
	}
	got, err := CreateAll(ctx, pool, "u1", drafts)
	if err != nil || len(got) != 4 || !got[2].EnabledByDefault || got[3].EnabledByDefault {
		t.Fatalf("batch %+v %v", got, err)
	}
	more := make([]FlowDraft, MaxPerUser-3)
	for i := range more {
		more[i] = FlowDraft{Name: "F" + string(rune('a'+i)), Steps: []FlowStep{{ID: "a", Name: "A", Kind: "work"}}, Edges: []FlowEdge{}}
	}
	if _, err := CreateAll(ctx, pool, "u1", more); !IsProblem(err) {
		t.Fatalf("over the limit: %v", err)
	}
	if list, _ := List(ctx, pool, "u1"); len(list) != 4 {
		t.Fatalf("over-limit batch left %d flows", len(list))
	}
}

// TestSeed: a user's library gets the built-in templates once, with their defaults: a new user on
// the first read, an existing one too; a template added already (same name, or the same steps in
// another language) is not added again; one deleted does not come back; concurrent first reads add
// one set.
func TestSeed(t *testing.T) {
	ctx := context.Background()
	pool, err := store.OpenPool(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash) VALUES ('new','a@x','h'), ('old','b@x','h'), ('race','c@x','h')`); err != nil {
		t.Fatal(err)
	}
	ts := Templates()
	names := func(fs []Flow) map[string]bool {
		m := map[string]bool{}
		for _, f := range fs {
			m[f.Name] = f.EnabledByDefault
		}
		return m
	}

	list, err := List(ctx, pool, "new")
	if err != nil || len(list) != len(ts) {
		t.Fatalf("new user %d flows %v", len(list), err)
	}
	for _, tpl := range ts {
		if on, ok := names(list)[tpl.Name]; !ok || on != tpl.EnabledByDefault {
			t.Fatalf("template %s: present %v, on %v", tpl.Key, ok, on)
		}
	}
	if err := Delete(ctx, pool, "new", list[0].ID); err != nil {
		t.Fatal(err)
	}
	if again, _ := List(ctx, pool, "new"); len(again) != len(ts)-1 || names(again)[list[0].Name] {
		t.Fatalf("a deleted template came back: %d flows", len(again))
	}

	// Added by hand before the upgrade: 功能开发 under its name, Bug 修复 translated (same steps).
	byHand := []FlowDraft{ts[0].Draft(), ts[1].Draft()}
	byHand[1].Name = "Bug fix"
	for i := range byHand {
		Normalize(&byHand[i])
		if _, err := Create(ctx, pool, "old", byHand[i]); err != nil {
			t.Fatal(err)
		}
	}
	old, _ := List(ctx, pool, "old")
	got := names(old)
	_, dup := got[ts[1].Name]
	_, research := got[ts[2].Name]
	if len(old) != len(ts) || dup || !research {
		t.Fatalf("existing user %v", got)
	}

	errs := make(chan error, 8)
	for range cap(errs) {
		go func() {
			_, err := List(ctx, pool, "race")
			errs <- err
		}()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if race, _ := List(ctx, pool, "race"); len(race) != len(ts) {
		t.Fatalf("concurrent first reads added %d flows", len(race))
	}
}
