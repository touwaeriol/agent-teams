package engine_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

// TestWorkflowInLeadPrompt: a saved flow (on by default when not said) is written into the next
// thread lead's prompt with its parallel branches; a step naming a role outside the team is
// refused, one without a role is not; a project turns on a flow off by default (the lead gets
// both and picks per task) and turns off the defaults; an unknown id is refused.
func TestWorkflowInLeadPrompt(t *testing.T) {
	tm := startTeam(t)
	dropTemplates(t, tm)
	flow := map[string]any{"name": "开发流程", "steps": []map[string]any{
		{"id": "a", "name": "写代码", "role": "dev", "instructions": "按任务改代码"},
		{"id": "b", "name": "补测试", "role": "dev"},
		{"id": "c", "name": "写文档", "role": "dev"},
		{"id": "d", "name": "合并开 PR", "role": "lead"},
		{"id": "e", "name": "部署", "optional": true},
	}, "edges": []map[string]any{{"from": "a", "to": "b"}, {"from": "a", "to": "c"}, {"from": "b", "to": "d"}, {"from": "c", "to": "d"}, {"from": "d", "to": "e"}}}
	var created struct {
		ID               string `json:"id"`
		EnabledByDefault bool   `json:"enabled_by_default"`
	}
	tm.b.must(201, "POST", "/api/workflows", flow, &created)
	if !created.EnabledByDefault {
		t.Fatal("a flow is on by default unless said")
	}
	bad := map[string]any{"name": "坏流程", "steps": []map[string]any{{"id": "x y", "name": "X"}}, "edges": []any{}}
	tm.b.must(422, "POST", "/api/workflows", bad, nil)
	// A step's role deleted from the team since does not block saving the flow or switching its default.
	gone := map[string]any{"name": "旧岗位流程", "steps": []map[string]any{{"id": "x", "name": "X", "role": "ghost"}}, "edges": []any{}}
	var ghost struct {
		ID string `json:"id"`
	}
	tm.b.must(201, "POST", "/api/workflows", gone, &ghost)
	gone["enabled_by_default"] = false
	tm.b.must(200, "PUT", "/api/workflows/"+ghost.ID, gone, nil)
	tm.b.must(204, "DELETE", "/api/workflows/"+ghost.ID, nil, nil)

	sys := openLeadPrompt(t, tm, "Flow one")
	for _, want := range []string{"## Workflow: 开发流程", "1. 写代码 (role", "Instructions: 按任务改代码", "then → 补测试, 写文档", "合并开 PR (the lead: you", "部署 (work, optional"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("lead prompt misses %q:\n%s", want, sys)
		}
	}

	small := map[string]any{"name": "小改动", "enabled_by_default": false, "steps": []map[string]any{{"id": "a", "name": "直接改", "role": "dev"}}, "edges": []any{}}
	var second struct {
		ID string `json:"id"`
		On bool   `json:"enabled_by_default"`
	}
	tm.b.must(201, "POST", "/api/workflows", small, &second)
	delete(small, "enabled_by_default")
	tm.b.must(200, "PUT", "/api/workflows/"+second.ID, small, &second)
	if second.On {
		t.Fatal("a PUT without enabled_by_default turned the flow on")
	}
	if sys := openLeadPrompt(t, tm, "Flow off"); strings.Contains(sys, "小改动") {
		t.Fatalf("a flow off by default reached the lead %+v", second)
	}
	tm.b.must(422, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"workflows_enabled": []string{"wf_nope"}}, nil)
	var view struct {
		Enabled  []string `json:"workflows_enabled"`
		Disabled []string `json:"workflows_disabled"`
	}
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"workflows_enabled": []string{second.ID, second.ID}}, &view)
	if strings.Join(view.Enabled, ",") != second.ID || len(view.Disabled) != 0 {
		t.Fatalf("project workflows %+v", view)
	}
	sys = openLeadPrompt(t, tm, "Flow both")
	for _, want := range []string{"## Workflows (2)", "### Flow: 开发流程", "### Flow: 小改动"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("lead prompt misses %q:\n%s", want, sys)
		}
	}
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"workflows_enabled": []string{}, "workflows_disabled": []string{created.ID}}, &view)
	if len(view.Enabled) != 0 || strings.Join(view.Disabled, ",") != created.ID {
		t.Fatalf("project workflows %+v", view)
	}
	if sys := openLeadPrompt(t, tm, "Flow two"); strings.Contains(sys, "## Workflow") {
		t.Fatal("a project with no flow still got one")
	}
	tm.b.must(204, "DELETE", "/api/workflows/"+created.ID, nil, nil)
}

func openLeadPrompt(t *testing.T, tm *team, title string) string {
	t.Helper()
	var th core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": title, "brief": "go"}, &th)
	ctx, cancel := tm.w.waitCtx()
	defer cancel()
	f, err := tm.n.Wait(ctx, protocol.TypeSessionOpen, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), title) })
	if err != nil {
		t.Fatal(err)
	}
	var open protocol.SessionOpen
	if err := f.Decode(&open); err != nil {
		t.Fatal(err)
	}
	return *open.Claude.SystemAppend
}

// TestWorkflowTemplatesAPI: the built-in templates in order, added all at once; a batch with one
// bad flow or past the per-user limit adds none.
func TestWorkflowTemplatesAPI(t *testing.T) {
	tm := startTeam(t)
	if n := dropTemplates(t, tm); n != 4 {
		t.Fatalf("a new user's library has %d flows, want the 4 templates", n)
	}
	var lib struct {
		Templates []map[string]any `json:"templates"`
	}
	tm.b.must(200, "GET", "/api/workflow-templates", nil, &lib)
	var keys []string
	for _, tpl := range lib.Templates {
		keys = append(keys, tpl["key"].(string))
	}
	if strings.Join(keys, ",") != "feature,bugfix,research,security" {
		t.Fatalf("templates %v", keys)
	}
	drafts := make([]map[string]any, len(lib.Templates))
	for i, tpl := range lib.Templates {
		drafts[i] = map[string]any{"name": tpl["name"], "description": tpl["description"], "steps": tpl["steps"], "edges": tpl["edges"], "enabled_by_default": tpl["enabled_by_default"]}
	}
	bad := map[string]any{"name": "坏流程", "steps": []map[string]any{{"id": "x y", "name": "X"}}, "edges": []any{}}
	tm.b.must(422, "POST", "/api/workflows/batch", map[string]any{"workflows": append(slices.Clone(drafts), bad)}, nil)
	var list struct {
		Workflows []struct {
			Name string `json:"name"`
			On   bool   `json:"enabled_by_default"`
		} `json:"workflows"`
	}
	tm.b.must(200, "GET", "/api/workflows", nil, &list)
	if len(list.Workflows) != 0 {
		t.Fatalf("a failed batch added %+v", list.Workflows)
	}
	tm.b.must(201, "POST", "/api/workflows/batch", map[string]any{"workflows": drafts}, &list)
	if len(list.Workflows) != 4 || !list.Workflows[0].On || list.Workflows[3].On {
		t.Fatalf("batch added %+v", list.Workflows)
	}
	more := make([]map[string]any, 17)
	for i := range more {
		more[i] = map[string]any{"name": fmt.Sprintf("流程 %d", i), "steps": []map[string]any{{"id": "a", "name": "A"}}}
	}
	tm.b.must(422, "POST", "/api/workflows/batch", map[string]any{"workflows": more}, nil)
	tm.b.must(200, "GET", "/api/workflows", nil, &list)
	if len(list.Workflows) != 4 {
		t.Fatalf("an over-limit batch left %d flows", len(list.Workflows))
	}
}

// dropTemplates deletes the flows a new user's library starts with (the built-in templates, on the
// first read) and checks they do not come back; returns how many there were.
func dropTemplates(t *testing.T, tm *team) int {
	t.Helper()
	var list struct {
		Workflows []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			On   bool   `json:"enabled_by_default"`
		} `json:"workflows"`
	}
	tm.b.must(200, "GET", "/api/workflows", nil, &list)
	on := map[string]bool{}
	for _, w := range list.Workflows {
		on[w.Name] = w.On
		tm.b.must(204, "DELETE", "/api/workflows/"+w.ID, nil, nil)
	}
	if !on["功能开发"] || !on["Bug 修复"] || !on["调研排查"] || on["安全审计"] {
		t.Fatalf("templates with their defaults %v", on)
	}
	tm.b.must(200, "GET", "/api/workflows", nil, &list)
	if len(list.Workflows) != 0 {
		t.Fatalf("deleted templates came back %+v", list.Workflows)
	}
	return len(on)
}
