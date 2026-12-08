package engine_test

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func (tm *team) project(t *testing.T) projectPicks {
	t.Helper()
	var p projectPicks
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID, nil, &p)
	return p
}

// TestSwitchShowsAtOnce (#151): a switch with no session to wait for shows at once in GET /model
// (agent, runtime, model, effort: not the old ones), the next session opens on it, and so does the
// one after a session that ended for good. The coordinator's switch is the project's
// coordinator_pick (project event); it has no reset.
func TestSwitchShowsAtOnce(t *testing.T) {
	tm := switchTeam(t, "session_controls")
	conv := tm.coordinatorConv(t)
	path := "/api/conversations/" + conv + "/model"
	user := tm.b.stream("/api/events", "")
	var res switchResult
	tm.b.must(200, "PUT", path, map[string]any{"scope": "lead", "agent": "codex", "model": "gpt-5.5", "effort": "high"}, &res)
	if res.Switch.How != "next_open" {
		t.Fatalf("switch %+v", res.Switch)
	}
	user.wait(t, "project", `"op":"update"`, tm.projectID)
	var v leadModel
	tm.b.must(200, "GET", path, nil, &v)
	if v.Agent.ID != "codex" || v.Runtime != "codex" || v.Model != "gpt-5.5" || v.Effort != "high" || v.Source != "project" ||
		v.SwitchPending != nil || !v.Pinned {
		t.Fatalf("coordinator view %+v", v)
	}
	if p := tm.project(t); p.CoordinatorPick != (store.AgentPick{Agent: "codex", Model: "gpt-5.5", Effort: "high"}) {
		t.Fatalf("project pick %+v", p.CoordinatorPick)
	}
	tm.b.must(422, "PUT", path, map[string]any{"scope": "lead", "reset": true, "model": ""}, nil)

	for _, text := range []string{"你好", "重新开始"} {
		tm.b.must(202, "POST", "/api/conversations/"+conv+"/messages", map[string]any{"content": text}, nil)
		_, open := expectOpen(t, tm.w, tm.n, "coordinator")
		if open.Codex == nil || open.Codex.Model != "gpt-5.5" { // Codex takes no role effort (agentEffort)
			t.Fatalf("%s: coordinator %+v %+v", text, open.Codex, open.Claude)
		}
		tm.closeLive(t, tm.employee(t, nil, "coordinator"), "context_clear")
	}

	// A lead with no session: the same; a reset puts it back on auto (the project's lead_pick).
	th, _ := tm.openThread(t, "Idle", nil)
	tm.thread = th
	tm.closeLive(t, tm.employee(t, &th.ID, "lead"), "node_closed")
	lpath := "/api/conversations/" + th.ID + "/model"
	tm.b.must(200, "PUT", lpath, map[string]any{"scope": "lead", "agent": "codex", "model": "gpt-5.5"}, nil)
	v = leadModel{}
	tm.b.must(200, "GET", lpath, nil, &v)
	if v.Agent.ID != "codex" || v.Runtime != "codex" || v.Model != "gpt-5.5" || v.Source != "thread" || v.SwitchPending != nil {
		t.Fatalf("lead view %+v", v)
	}
	tm.b.must(200, "PUT", lpath, map[string]any{"scope": "lead", "reset": true, "model": ""}, nil)
	v = leadModel{}
	tm.b.must(200, "GET", lpath, nil, &v)
	if v.Agent.ID != "claude" || v.Pinned || v.Source != "auto" || v.Model != "claude-role" {
		t.Fatalf("lead after reset %+v", v)
	}
}

// TestPatchCoordinatorPick (#151): changing the project's coordinator_pick switches the
// coordinator at once as its menu does: the running session of the same runtime gets set_mode,
// another runtime takes over; conversation_model and project events follow.
func TestPatchCoordinatorPick(t *testing.T) {
	tm := switchTeam(t, "session_controls")
	conv := tm.coordinatorConv(t)
	tm.b.must(202, "POST", "/api/conversations/"+conv+"/messages", map[string]any{"content": "你好"}, nil)
	coord, _ := expectOpen(t, tm.w, tm.n, "coordinator")
	events := tm.modelEvents(t)
	user := tm.b.stream("/api/events", "")
	ppath := "/api/projects/" + tm.projectID
	tm.b.must(200, "PATCH", ppath, map[string]any{"coordinator_pick": map[string]any{"agent": "claude", "model": "claude-sonnet-5-5"}}, nil)
	if set := expectSetModeBody(t, coord); set.Model == nil || *set.Model != "claude-sonnet-5-5" {
		t.Fatalf("set_mode %+v", set)
	}
	user.wait(t, "project", `"op":"update"`, tm.projectID)
	if tm.modelEvents(t) <= events {
		t.Fatal("no conversation_model event")
	}
	var v leadModel
	tm.b.must(200, "GET", "/api/conversations/"+conv+"/model", nil, &v)
	if v.Model != "claude-sonnet-5-5" || v.Override != "claude-sonnet-5-5" || v.Source != "project" {
		t.Fatalf("view %+v", v)
	}
	tm.b.must(200, "PATCH", ppath, map[string]any{"coordinator_pick": map[string]any{"agent": "codex"}}, nil)
	_, open := expectOpen(t, tm.w, tm.n, "coordinator") // no transcript support: the recap at once
	if open.Codex == nil || open.Codex.Model != "gpt-role" {
		t.Fatalf("handoff %+v %+v", open.Codex, open.Claude)
	}
}

// TestLeadPickNewThread (#151): a new thread's lead starts on the project's lead_pick (its agent,
// model and effort); open_thread's own lead_agent still wins.
func TestLeadPickNewThread(t *testing.T) {
	tm := switchTeam(t)
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"lead_pick": map[string]any{"agent": "codex", "model": "gpt-5.5", "effort": "low"}}, nil)
	var th struct{ ID string }
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "Picked", "brief": "x"}, &th)
	_, open := expectOpen(t, tm.w, tm.n, "lead-1")
	if open.Codex == nil || open.Codex.Model != "gpt-5.5" {
		t.Fatalf("lead %+v %+v", open.Codex, open.Claude)
	}
	var v leadModel
	tm.b.must(200, "GET", "/api/conversations/"+th.ID+"/model", nil, &v)
	if v.Source != "thread" || v.Agent.ID != "codex" || v.Effort != "low" {
		t.Fatalf("view %+v", v)
	}
	conv := tm.coordinatorConv(t)
	tm.b.must(202, "POST", "/api/conversations/"+conv+"/messages", map[string]any{"content": "开个讨论串"}, nil)
	coord, _ := expectOpen(t, tm.w, tm.n, "coordinator")
	coord.mustCall("open_thread", map[string]any{"title": "Claude", "brief": "x", "lead_agent": "claude"})
	if _, open = expectOpen(t, tm.w, tm.n, "lead-2"); open.Claude == nil || open.Claude.Effort == nil || *open.Claude.Effort != "low" {
		t.Fatalf("lead_agent wins, the pick's effort stays %+v", open.Claude)
	}
}
