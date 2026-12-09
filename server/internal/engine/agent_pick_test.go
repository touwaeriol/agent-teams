package engine_test

import (
	"strings"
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
	tm.b.must(200, "PUT", path, map[string]any{"scope": "lead", "agent": "codex", "model": "gpt-5.5"}, &res)
	if res.Switch.How != "next_open" {
		t.Fatalf("switch %+v", res.Switch)
	}
	if st := res.State; st.Agent.ID != "codex" || st.Runtime != "codex" || st.Model != "gpt-5.5" || st.SwitchPending != nil {
		t.Fatalf("state in the PUT answer %+v", st)
	}
	user.wait(t, "project", `"op":"update"`, tm.projectID)
	var v leadModel
	tm.b.must(200, "GET", path, nil, &v)
	if v.Agent.ID != "codex" || v.Runtime != "codex" || v.Model != "gpt-5.5" || v.Effort != "" || v.Source != "project" ||
		v.SwitchPending != nil || !v.Pinned {
		t.Fatalf("coordinator view %+v", v)
	}
	if p := tm.project(t); p.CoordinatorPick != (store.AgentPick{Agent: "codex", Model: "gpt-5.5"}) {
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
// model; Codex takes no effort); open_thread's own lead_agent still wins.
func TestLeadPickNewThread(t *testing.T) {
	tm := switchTeam(t)
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"lead_pick": map[string]any{"agent": "codex", "model": "gpt-5.5"}}, nil)
	var th struct{ ID string }
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "Picked", "brief": "x"}, &th)
	_, open := expectOpen(t, tm.w, tm.n, "lead-1")
	if open.Codex == nil || open.Codex.Model != "gpt-5.5" {
		t.Fatalf("lead %+v %+v", open.Codex, open.Claude)
	}
	var v leadModel
	tm.b.must(200, "GET", "/api/conversations/"+th.ID+"/model", nil, &v)
	if v.Source != "thread" || v.Agent.ID != "codex" || v.Effort != "" {
		t.Fatalf("view %+v", v)
	}
	conv := tm.coordinatorConv(t)
	tm.b.must(202, "POST", "/api/conversations/"+conv+"/messages", map[string]any{"content": "开个讨论串"}, nil)
	coord, _ := expectOpen(t, tm.w, tm.n, "coordinator")
	coord.mustCall("open_thread", map[string]any{"title": "Claude", "brief": "x", "lead_agent": "claude"})
	if _, open = expectOpen(t, tm.w, tm.n, "lead-2"); open.Claude == nil {
		t.Fatalf("lead_agent wins %+v", open.Codex)
	}
}

func (tm *team) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := store.Exec(tm.w.ctx, tm.w.db.Pool, sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// TestPicksCheckedAlone (#151 review 1): an update checks only the pick it touches: a
// coordinator_pick its role no longer has does not refuse a lead_pick or thread_effort change,
// and a lead_pick its role lost goes auto under an old client's thread_effort.
func TestPicksCheckedAlone(t *testing.T) {
	tm := switchTeam(t)
	path := "/api/projects/" + tm.projectID
	tm.exec(t, `UPDATE at_projects SET coordinator_pick = '{"agent":"gone","model":"","effort":""}', lead_pick = '{"agent":"lost","model":"","effort":""}' WHERE id = $1`, tm.projectID)
	var p projectPicks
	tm.b.must(200, "PATCH", path, map[string]any{"thread_effort": "high"}, &p)
	if p.LeadPick != (store.AgentPick{Effort: "high"}) || p.CoordinatorPick.Agent != "gone" {
		t.Fatalf("thread_effort alone %+v", p)
	}
	tm.b.must(200, "PATCH", path, map[string]any{"lead_pick": map[string]any{"agent": "claude"}}, &p)
	if p.LeadPick != (store.AgentPick{Agent: "claude"}) || p.CoordinatorPick.Agent != "gone" {
		t.Fatalf("lead_pick alone %+v", p)
	}
	// An old client's coordinator_model on a lost pick: the role's default agent.
	tm.b.must(200, "PATCH", path, map[string]any{"coordinator_model": "claude-sonnet-5-5"}, &p)
	if p.CoordinatorPick != (store.AgentPick{Agent: "claude", Model: "claude-sonnet-5-5"}) {
		t.Fatalf("coordinator_model %+v", p)
	}
}

// TestBrokenPicks (#151 review 2, 5): a lead_pick its role copy cannot take leaves the new lead on
// auto; a coordinator_pick its role copy cannot take is not run behind the user's back: the
// coordinator takes its role's first enabled agent and the project's pick says so (project event).
// A coordinator from before #151 (no pin) runs its project's pick, shown by GET /model too.
func TestBrokenPicks(t *testing.T) {
	tm := switchTeam(t)
	tm.exec(t, `UPDATE at_projects SET lead_pick = '{"agent":"lost","model":"","effort":"low"}' WHERE id = $1`, tm.projectID)
	th, _ := tm.openThread(t, "Auto", nil)
	if e := tm.employee(t, &th.ID, "lead"); e.PinAgent != nil {
		t.Fatalf("broken lead_pick pinned %+v", e.PinAgent)
	}

	conv := tm.coordinatorConv(t) // the coordinator, pinned to claude
	user := tm.b.stream("/api/events", "")
	tm.exec(t, `UPDATE at_employees SET pin_agent = NULL WHERE project_id = $1 AND tier = 'coordinator'`, tm.projectID)
	tm.exec(t, `UPDATE at_projects SET coordinator_pick = '{"agent":"codex","model":"gpt-5.5","effort":""}' WHERE id = $1`, tm.projectID)
	var v leadModel
	tm.b.must(200, "GET", "/api/conversations/"+conv+"/model", nil, &v)
	if v.Agent.ID != "codex" || v.Model != "gpt-5.5" || !v.Pinned {
		t.Fatalf("unpinned coordinator view %+v", v)
	}

	tm.exec(t, `UPDATE at_employees SET pin_agent = NULL WHERE project_id = $1 AND tier = 'coordinator'`, tm.projectID)
	tm.exec(t, `UPDATE at_projects SET coordinator_pick = '{"agent":"gone","model":"","effort":"high"}' WHERE id = $1`, tm.projectID)
	v = leadModel{}
	tm.b.must(200, "GET", "/api/conversations/"+conv+"/model", nil, &v)
	if v.Agent.ID != "claude" || !v.Pinned {
		t.Fatalf("broken coordinator_pick view %+v", v)
	}
	if p := tm.project(t); p.CoordinatorPick != (store.AgentPick{Agent: "claude", Effort: "high"}) {
		t.Fatalf("pick not written back %+v", p.CoordinatorPick)
	}
	user.wait(t, "project", `"op":"update"`, tm.projectID)
}

// TestPatchPickAfterUpdate (#151 review 3): the coordinator switches only once the rest of the
// update is stored (a taken name changes nothing), and the switch's errors keep their own codes.
func TestPatchPickAfterUpdate(t *testing.T) {
	tm := switchTeam(t)
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "taken"}, nil)
	conv := tm.coordinatorConv(t)
	path := "/api/projects/" + tm.projectID
	code, raw := tm.b.do("PATCH", path, map[string]any{"name": "taken", "coordinator_pick": map[string]any{"agent": "codex"}})
	if code != 409 || !strings.Contains(string(raw), "project_exists") {
		t.Fatalf("taken name %d %s", code, raw)
	}
	var v leadModel
	tm.b.must(200, "GET", "/api/conversations/"+conv+"/model", nil, &v)
	if v.Agent.ID != "claude" || tm.project(t).CoordinatorPick.Agent != "claude" {
		t.Fatalf("switched before the update was stored %+v", v)
	}
	// The role template has the agent but the coordinator's copy lost it: the switch's own error.
	tm.exec(t, `UPDATE at_employees SET spec = jsonb_set(spec, '{agents}', spec->'agents'->0 || '[]'::jsonb) WHERE project_id = $1 AND tier = 'coordinator'`, tm.projectID)
	code, raw = tm.b.do("PATCH", path, map[string]any{"coordinator_pick": map[string]any{"agent": "codex"}})
	if code != 422 || !strings.Contains(string(raw), "agent_not_in_role") {
		t.Fatalf("switch error %d %s", code, raw)
	}
}

// TestEffortByRuntime (#151 review 4): Codex takes no role effort: a pick or a switch naming one
// is refused, a carried one dropped, and GET /model shows none.
func TestEffortByRuntime(t *testing.T) {
	tm := switchTeam(t)
	path := "/api/projects/" + tm.projectID
	code, raw := tm.b.do("PATCH", path, map[string]any{"lead_pick": map[string]any{"agent": "codex", "effort": "high"}})
	if code != 422 || !strings.Contains(string(raw), "lead_pick.effort") {
		t.Fatalf("codex lead_pick effort %d %s", code, raw)
	}
	conv := tm.coordinatorConv(t)
	mpath := "/api/conversations/" + conv + "/model"
	tm.b.must(200, "PUT", mpath, map[string]any{"scope": "lead", "agent": "claude", "model": "", "effort": "high"}, nil)
	tm.b.must(422, "PUT", mpath, map[string]any{"scope": "lead", "agent": "codex", "model": "", "effort": "high"}, nil)
	tm.b.must(200, "PUT", mpath, map[string]any{"scope": "lead", "agent": "codex", "model": ""}, nil) // high is dropped
	tm.exec(t, `UPDATE at_employees SET spec = jsonb_set(spec, '{effort}', '"medium"') WHERE project_id = $1 AND tier = 'coordinator'`, tm.projectID)
	var v leadModel
	tm.b.must(200, "GET", mpath, nil, &v)
	if v.Agent.ID != "codex" || v.Effort != "" {
		t.Fatalf("codex view %+v", v)
	}
	if p := tm.project(t); p.CoordinatorPick != (store.AgentPick{Agent: "codex"}) {
		t.Fatalf("pick %+v", p.CoordinatorPick)
	}
}
