package engine_test

import (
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
	bad := map[string]any{"name": "坏流程", "steps": []map[string]any{{"id": "x", "name": "X", "role": "ghost"}}, "edges": []any{}}
	tm.b.must(422, "POST", "/api/workflows", bad, nil)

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
