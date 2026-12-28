package workflows

import (
	"context"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// devTestReview: dev, then test and docs in parallel, both into review, which sends back to dev.
func devTestReview() FlowDraft {
	return FlowDraft{Name: "开发流程", Description: "常规改动",
		Steps: []FlowStep{
			{ID: "review", Name: "审查", Role: "reviewer", Kind: "review"},
			{ID: "dev", Name: "开发", Role: "dev", Instructions: "改代码\n补测试"},
			{ID: "test", Name: "测试", Role: "qa"},
			{ID: "docs", Name: "文档", Role: "dev"},
			{ID: "ok", Name: "用户确认", Kind: "approval"},
		},
		Edges: []FlowEdge{
			{From: "dev", To: "test"}, {From: "dev", To: "docs"},
			{From: "test", To: "review"}, {From: "docs", To: "review"},
			{From: "review", To: "dev", Kind: "reject", Label: "有问题"},
			{From: "review", To: "ok"},
		}}
}

func TestValidate(t *testing.T) {
	d := devTestReview()
	Normalize(&d)
	if err := Validate(d); err != nil {
		t.Fatalf("valid flow: %v", err)
	}
	if d.Steps[1].Kind != "work" || d.Edges[0].Kind != "next" {
		t.Fatalf("defaults not filled: %+v %+v", d.Steps[1], d.Edges[0])
	}
	cases := map[string]func(*FlowDraft){
		"no name":        func(d *FlowDraft) { d.Name = "" },
		"no steps":       func(d *FlowDraft) { d.Steps, d.Edges = nil, nil },
		"bad id":         func(d *FlowDraft) { d.Steps[0].ID = "a b" },
		"duplicate id":   func(d *FlowDraft) { d.Steps[1].ID = "review" },
		"no step name":   func(d *FlowDraft) { d.Steps[0].Name = "" },
		"bad kind":       func(d *FlowDraft) { d.Steps[0].Kind = "party" },
		"dangling edge":  func(d *FlowDraft) { d.Edges[0].To = "nowhere" },
		"self edge":      func(d *FlowDraft) { d.Edges[0].To = "dev" },
		"bad edge kind":  func(d *FlowDraft) { d.Edges[0].Kind = "maybe" },
		"duplicate edge": func(d *FlowDraft) { d.Edges = append(d.Edges, FlowEdge{From: "dev", To: "test", Kind: "next"}) },
		"off canvas":     func(d *FlowDraft) { d.Steps[0].X = MaxCoord + 1 },
		"long label":     func(d *FlowDraft) { d.Edges[4].Label = strings.Repeat("字", MaxLabelRunes+1) },
	}
	for name, mutate := range cases {
		d := devTestReview()
		Normalize(&d)
		mutate(&d)
		Normalize(&d)
		if err := Validate(d); !IsProblem(err) {
			t.Errorf("%s: want a problem, got %v", name, err)
		}
	}
	gone := devTestReview()
	gone.Steps[0].Role = "ghost" // deleted from the team since: the flow still saves (Render marks it)
	Normalize(&gone)
	if err := Validate(gone); err != nil {
		t.Fatalf("a role no longer on the team blocks saving: %v", err)
	}
	lead := devTestReview()
	lead.Steps[0].Role = "lead"
	Normalize(&lead)
	if err := Validate(lead); err != nil {
		t.Fatalf("lead may own a step: %v", err)
	}
	open := devTestReview()
	open.Steps[0].Role, open.Steps[1].Role = "", ""
	Normalize(&open)
	if err := Validate(open); err != nil || open.Steps[0].Kind != "review" || open.Steps[1].Kind != "work" {
		t.Fatalf("work and review steps may leave the role open: %v", err)
	}
}

// TestRenderOpenRoleAndOptional: a step without a role names no role (not the user either), an
// optional step is marked in the list and the chart, and the guide leaves who does a step to
// the lead and sends a declined approval down its reject arrow.
func TestRenderOpenRoleAndOptional(t *testing.T) {
	w := Flow{Name: "f", Steps: []FlowStep{
		{ID: "a", Name: "调研", Kind: "work"},
		{ID: "b", Name: "部署", Kind: "work", Role: "dev", Optional: true},
		{ID: "c", Name: "确认", Kind: "approval"},
	}, Edges: []FlowEdge{{From: "a", To: "b", Kind: "next"}, {From: "b", To: "c", Kind: "next"}, {From: "c", To: "a", Kind: "reject"}}}
	text := Render(w, map[string]string{"dev": "开发"})
	for _, want := range []string{
		"1. 调研 (work)\n", "2. 部署 (role 开发 (dev), work, optional, do it only when needed)", "3. 确认 (user approval)\n",
		`s1["调研<br/>work"]`, `s2["部署<br/>开发 · work · optional"]`, `s3["确认<br/>user approval"]`,
		"you decide what each step needs", "when they do not approve, follow that step's \"reject\" arrow",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("render lacks %q:\n%s", want, text)
		}
	}
	for _, gone := range []string{"the user,", "<br/>user ·", "make each step a task for its role"} {
		if strings.Contains(text, gone) {
			t.Errorf("render still has %q:\n%s", gone, text)
		}
	}
}

// TestEffective: on-by-default flows apply unless disabled, off-by-default ones only when
// enabled, in list order.
func TestEffective(t *testing.T) {
	flows := []Flow{{ID: "on1", EnabledByDefault: true}, {ID: "off1"}, {ID: "on2", EnabledByDefault: true}, {ID: "off2"}}
	ids := func(fs []Flow) string {
		var out []string
		for _, f := range fs {
			out = append(out, f.ID)
		}
		return strings.Join(out, ",")
	}
	cases := []struct {
		enabled, disabled []string
		want              string
	}{
		{nil, nil, "on1,on2"},
		{nil, []string{"on1"}, "on2"},
		{[]string{"off2"}, nil, "on1,on2,off2"},
		{[]string{"off2", "off1"}, []string{"on1", "on2"}, "off1,off2"},
		{nil, []string{"on1", "on2"}, ""},
		{[]string{"on1"}, []string{"on1"}, "on1,on2"},
		{[]string{"gone"}, []string{"gone"}, "on1,on2"},
	}
	for _, c := range cases {
		if got := ids(Effective(flows, c.enabled, c.disabled)); got != c.want {
			t.Errorf("enabled %v disabled %v: %q, want %q", c.enabled, c.disabled, got, c.want)
		}
	}
	if len(flows) != 4 {
		t.Fatal("Effective changed its input")
	}
}

// TestOrderedAndRender: parallel steps follow their common step, a join comes after both
// branches, reject edges do not order, and the lead text names roles, kinds and both edge kinds.
func TestOrderedAndRender(t *testing.T) {
	d := devTestReview()
	Normalize(&d)
	w := Flow{Name: d.Name, Description: d.Description, Steps: d.Steps, Edges: d.Edges}
	var ids []string
	for _, s := range Ordered(w) {
		ids = append(ids, s.ID)
	}
	if got := strings.Join(ids, ","); got != "dev,test,docs,review,ok" {
		t.Fatalf("order %s", got)
	}
	text := Render(w, map[string]string{"dev": "开发", "qa": "测试", "reviewer": "审查员"})
	for _, want := range []string{
		"## Workflow: 开发流程", "parallel", "Flow description (written by the user):\n常规改动",
		"1. 开发 (role 开发 (dev), work)", "   Instructions: 改代码\n   补测试", "then → 测试, 文档",
		"审查 (role 审查员 (reviewer), review)", "on failure, back to → 开发 (有问题)", "用户确认 (user approval)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("render lacks %q:\n%s", want, text)
		}
	}
	if gone := Render(w, map[string]string{"dev": "开发"}); !strings.Contains(gone, "role qa, no longer on the team") {
		t.Fatalf("a removed role must be flagged:\n%s", gone)
	}
	cycle := Flow{Name: "c", Steps: []FlowStep{{ID: "a", Name: "A"}, {ID: "b", Name: "B"}},
		Edges: []FlowEdge{{From: "a", To: "b", Kind: "next"}, {From: "b", To: "a", Kind: "next"}}}
	if o := Ordered(cycle); len(o) != 2 || o[0].ID != "a" {
		t.Fatalf("cycle order %+v", o)
	}
}

// TestLibrary: flows are on by default unless saved off, listed by name, names are unique per
// user, other users see nothing, a project's adjustments resolve, and deleting a flow takes it
// out of every project's adjustments.
func TestLibrary(t *testing.T) {
	ctx := context.Background()
	pool, err := store.OpenPool(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := store.Exec(ctx, pool, `INSERT INTO at_users (id, email, password_hash, workflows_seeded_at) VALUES ('u1','a@x','h',now()), ('u2','b@x','h',now());
		INSERT INTO at_roles (id, user_id, tier, role, title) VALUES ('r1','u1','member','dev','开发'), ('r2','u1','lead','lead','组长');
		INSERT INTO at_projects (id, user_id, name) VALUES ('p1','u1','P')`); err != nil {
		t.Fatal(err)
	}
	first := devTestReview()
	Normalize(&first)
	a, err := Create(ctx, pool, "u1", first)
	if err != nil || !a.EnabledByDefault || len(a.Steps) != 5 || len(a.Edges) != 6 {
		t.Fatalf("first flow %+v %v", a, err)
	}
	if _, err := Create(ctx, pool, "u1", first); !IsProblem(err) {
		t.Fatalf("duplicate name: %v", err)
	}
	second := FlowDraft{Name: "小改动", Steps: []FlowStep{{ID: "dev", Name: "开发", Role: "dev", Kind: "work"}}, Edges: []FlowEdge{}, EnabledByDefault: new(false)}
	b, err := Create(ctx, pool, "u1", second)
	if err != nil || b.EnabledByDefault {
		t.Fatalf("second flow %+v %v", b, err)
	}
	list, _ := List(ctx, pool, "u1")
	if len(list) != 2 || list[0].ID != b.ID || list[1].ID != a.ID {
		t.Fatalf("list %+v", list)
	}
	if other, _ := List(ctx, pool, "u2"); len(other) != 0 {
		t.Fatalf("u2 sees %+v", other)
	}
	if _, err := Get(ctx, pool, "u2", a.ID); err != ErrNotFound {
		t.Fatalf("u2 get: %v", err)
	}
	if got, _ := ForProject(ctx, pool, "u1", nil, nil); len(got) != 1 || got[0].ID != a.ID {
		t.Fatalf("default flows %+v", got)
	}
	if got, _ := ForProject(ctx, pool, "u1", nil, []string{a.ID}); len(got) != 0 {
		t.Fatal("disabling the only default must give no flow")
	}
	if got, _ := ForProject(ctx, pool, "u1", []string{a.ID, b.ID, "wf_gone"}, nil); len(got) != 2 || got[0].ID != b.ID || got[1].ID != a.ID {
		t.Fatalf("enabled flows keep list order and skip gone ones %+v", got)
	}
	section, err := LeadSection(ctx, pool, "u1", nil, nil)
	if err != nil || !strings.Contains(section, "## Workflow: 开发流程") || !strings.Contains(section, "role 开发 (dev)") || !strings.Contains(section, "role qa, no longer on the team") {
		t.Fatalf("lead section %v:\n%s", err, section)
	}
	both, err := LeadSection(ctx, pool, "u1", []string{b.ID}, nil)
	if err != nil || !strings.Contains(both, "## Workflows (2)") || !strings.Contains(both, "pick the flow that best fits") ||
		!strings.Contains(both, "### Flow: 开发流程") || !strings.Contains(both, "### Flow: 小改动") || strings.Count(both, "```mermaid") != 2 {
		t.Fatalf("two flows %v:\n%s", err, both)
	}
	// A #93 meeting step saved before #119 loads as a review step (its meet is dropped).
	if _, err := store.Exec(ctx, pool, `UPDATE at_workflows SET steps = jsonb_set(steps, '{4}',
		'{"id":"meet","name":"会审","kind":"meeting","meet":{"writer":"rev"}}') WHERE id = $1`, a.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := Get(ctx, pool, "u1", a.ID); err != nil || got.Steps[4].Kind != "review" {
		t.Fatalf("legacy meeting step %+v %v", got.Steps, err)
	}
	// Delivery: pr by default; an older client's follow, or none, keeps what is saved and saves pr on
	// create; what an older image wrote after a rollback reads as manual.
	fast := FlowDraft{Name: "交付", Steps: second.Steps, Delivery: "follow"}
	Normalize(&fast)
	f, err := Create(ctx, pool, "u1", fast)
	if err != nil || f.Delivery != "pr" {
		t.Fatalf("created with follow: %q %v", f.Delivery, err)
	}
	for _, c := range [][2]string{{"auto", "auto"}, {"follow", "auto"}, {"", "auto"}, {"manual", "manual"}} {
		fast.Delivery = c[0]
		Normalize(&fast)
		if f, err = Update(ctx, pool, "u1", f.ID, fast); err != nil || f.Delivery != c[1] {
			t.Fatalf("saved with %q: %q %v, want %q", c[0], f.Delivery, err, c[1])
		}
	}
	if _, err := store.Exec(ctx, pool, `UPDATE at_workflows SET delivery = 'follow' WHERE id = $1`, f.ID); err != nil {
		t.Fatal(err)
	}
	if f, err = Get(ctx, pool, "u1", f.ID); err != nil || f.Delivery != "manual" {
		t.Fatalf("follow in the database: %q %v", f.Delivery, err)
	}
	if err := Delete(ctx, pool, "u1", f.ID); err != nil {
		t.Fatal(err)
	}
	renamed := first
	renamed.Name = "开发流程 v2"
	if u, err := Update(ctx, pool, "u1", a.ID, renamed); err != nil || u.Name != "开发流程 v2" || !u.EnabledByDefault {
		t.Fatalf("update %+v %v", u, err)
	}
	renamed.EnabledByDefault = new(false)
	if u, err := Update(ctx, pool, "u1", a.ID, renamed); err != nil || u.EnabledByDefault {
		t.Fatalf("turn off %+v %v", u, err)
	}
	renamed.EnabledByDefault = nil
	if u, err := Update(ctx, pool, "u1", a.ID, renamed); err != nil || u.EnabledByDefault {
		t.Fatalf("an update without enabled_by_default must keep it off %+v %v", u, err)
	}
	renamed.EnabledByDefault = new(true)
	if u, err := Update(ctx, pool, "u1", a.ID, renamed); err != nil || !u.EnabledByDefault {
		t.Fatalf("turn on %+v %v", u, err)
	}
	if _, err := Update(ctx, pool, "u2", a.ID, renamed); err != ErrNotFound {
		t.Fatalf("u2 update: %v", err)
	}
	if _, err := store.Exec(ctx, pool, `UPDATE at_projects SET workflows_enabled = ARRAY[$2], workflows_disabled = ARRAY[$1, $2] WHERE id = 'p1'`, a.ID, b.ID); err != nil {
		t.Fatal(err)
	}
	if err := Delete(ctx, pool, "u2", a.ID); err != ErrNotFound {
		t.Fatalf("u2 delete: %v", err)
	}
	if err := Delete(ctx, pool, "u1", a.ID); err != nil {
		t.Fatal(err)
	}
	var on, off store.TextArray
	if err := store.QueryRow(ctx, pool, `SELECT workflows_enabled, workflows_disabled FROM at_projects WHERE id = 'p1'`).Scan(&on, &off); err != nil ||
		len(on) != 1 || on[0] != b.ID || len(off) != 1 || off[0] != b.ID {
		t.Fatalf("project adjustments after delete %v %v %v", on, off, err)
	}
}

// TestBranchesAndMermaid: a branch edge needs its condition; branches order like next edges,
// render as "按条件只走一条" and appear in the Mermaid chart with their conditions, next
// edges plain and reject edges dashed; quotes in names cannot break the chart.
func TestBranchesAndMermaid(t *testing.T) {
	d := FlowDraft{Name: "分支", Steps: []FlowStep{
		{ID: "ask", Name: "判断\"要不要\"设计", Role: "lead", Kind: "decision"},
		{ID: "design", Name: "设计", Role: "dev"},
		{ID: "dev", Name: "开发", Role: "dev"},
		{ID: "review", Name: "审查", Role: "reviewer", Kind: "review"},
	}, Edges: []FlowEdge{
		{From: "ask", To: "design", Kind: "branch", Label: "需要设计"},
		{From: "ask", To: "dev", Kind: "branch", Label: "不需要"},
		{From: "design", To: "dev"},
		{From: "dev", To: "review"},
		{From: "review", To: "dev", Kind: "reject"},
	}}
	Normalize(&d)
	if err := Validate(d); err != nil {
		t.Fatalf("valid branches: %v", err)
	}
	unlabeled := d
	unlabeled.Edges = append([]FlowEdge{}, d.Edges...)
	unlabeled.Edges[0].Label = ""
	if err := Validate(unlabeled); !IsProblem(err) {
		t.Fatalf("a branch without its condition: %v", err)
	}
	w := Flow{Name: d.Name, Steps: d.Steps, Edges: d.Edges}
	text := Render(w, map[string]string{"dev": "开发", "reviewer": "审查员"})
	for _, want := range []string{
		"take only one by condition: if 需要设计 → 设计; if 不需要 → 开发", "\"branch\" arrows, take only one",
		"```mermaid\nflowchart LR\n", `s1["判断#quot;要不要#quot;设计<br/>lead · decision"]`, `s1 -->|"需要设计"| s2`,
		"s2 --> s3", `s4 -.->|"reject"| s3`, "Each step in detail",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("render lacks %q:\n%s", want, text)
		}
	}
}

// TestBranchToSeveralSteps: one branch leading to several steps renders as one condition.
func TestBranchToSeveralSteps(t *testing.T) {
	w := Flow{Name: "分叉", Steps: []FlowStep{
		{ID: "pick", Name: "选修法", Kind: "decision"}, {ID: "ask", Name: "问用户"},
		{ID: "fix", Name: "修复"}, {ID: "test", Name: "回归测试"},
	}, Edges: []FlowEdge{
		{From: "pick", To: "ask", Kind: branchEdge, Label: "影响大"},
		{From: "pick", To: "fix", Kind: branchEdge, Label: "修法明确"},
		{From: "pick", To: "test", Kind: branchEdge, Label: "修法明确"},
		{From: "fix", To: "pick", Kind: rejectEdge, Label: "重来"},
	}}
	text := Render(w, nil)
	for _, want := range []string{
		"take only one by condition: if 影响大 → 问用户; if 修法明确 → 修复, 回归测试",
		"on failure, back to → 选修法 (重来)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("render lacks %q:\n%s", want, text)
		}
	}
}
