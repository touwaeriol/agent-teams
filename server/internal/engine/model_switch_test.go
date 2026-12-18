package engine_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// leadModel is GET /api/conversations/{cid}/model (the parts a switch shows).
type leadModel struct {
	Runtime, Model, Override string
	Effort, Source           string
	Pinned                   bool
	Agent                    struct{ ID, Runtime, Model string }
	SwitchPending            *struct{ Agent, Runtime, Model, Stage string } `json:"switch_pending"`
	Choices                  []struct {
		ID, Runtime    string
		Enabled, Ready bool
	}
}

type switchResult struct {
	Switch struct {
		FromRuntime string `json:"from_runtime"`
		ToRuntime   string `json:"to_runtime"`
		How         string
	}
	State leadModel // GET /model right after the change
}

// switchTeam is a team on one isolated node whose lead and coordinator roles have an enabled
// Claude agent first and a disabled Codex agent.
func switchTeam(t *testing.T, features ...string) *team {
	t.Helper()
	w := newWorld(t, nil)
	tm := &team{w: w, b: w.signUp("switch@example.com")}
	var node nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "n"}, &node)
	tm.token = node.Token
	tm.n = w.connect(node.Token, nodetest.Options{Isolation: "agent_user", Features: append(append([]string{}, runFeatures...), features...)})
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		if r := &roles.Roles[i]; r.Tier != "member" {
			r.Agents = []store.RoleAgent{{ID: "claude", Runtime: "claude", Model: "claude-role", Enabled: true},
				{ID: "codex", Runtime: "codex", Model: "gpt-role", Enabled: false}}
		}
	}
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "p"}, &project)
	tm.projectID = project.ID
	return tm
}

func (tm *team) employee(t *testing.T, threadID *string, tier string) core.Employee {
	t.Helper()
	var ids []string
	q := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Table("at_employees").Where("project_id = ? AND tier = ?", tm.projectID, tier)
	if threadID != nil {
		q = q.Where("thread_id = ?", *threadID)
	}
	if err := q.Order("created_at").Limit(1).Pluck("id", &ids).Error; err != nil || len(ids) == 0 {
		t.Fatalf("no %s: %v", tier, err)
	}
	e, err := core.EmployeeByID(tm.w.ctx, tm.w.e.Core.Pool, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (tm *team) cards(t *testing.T, conv, kind string) []core.MessageView {
	t.Helper()
	var page struct {
		Items []core.MessageView `json:"items"`
	}
	tm.b.must(200, "GET", "/api/conversations/"+conv+"/messages", nil, &page)
	return ofKind(page.Items, kind)
}

func (tm *team) modelEvents(t *testing.T) int {
	t.Helper()
	return tm.count(t, `SELECT count(*) FROM at_events WHERE project_id = ? AND type = 'conversation_model'`, tm.projectID)
}

// expectTranscript waits for the old session's close and the session.transcript asking its node for it.
func expectTranscript(t *testing.T, tm *team, sessionID string) protocol.SessionTranscript {
	t.Helper()
	ctx, cancel := tm.w.waitCtx()
	defer cancel()
	if _, err := tm.n.Wait(ctx, protocol.TypeSessionClose, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), sessionID) }); err != nil {
		t.Fatal(err)
	}
	f, err := tm.n.Wait(ctx, protocol.TypeSessionTranscript, nil)
	if err != nil {
		t.Fatal(err)
	}
	var tr protocol.SessionTranscript
	if err := f.Decode(&tr); err != nil {
		t.Fatal(err)
	}
	return tr
}

func uploadTranscript(t *testing.T, tm *team, id string, body []byte) int {
	t.Helper()
	req, _ := http.NewRequest("PUT", tm.w.srv.URL+"/nodes/transcripts/"+id, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tm.token)
	sum := sha256.Sum256(body)
	req.Header.Set("X-Content-SHA256", hex.EncodeToString(sum[:]))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	_, _ = io.ReadAll(res.Body)
	return res.StatusCode
}

func transcribed(a *fakeAgent, tr protocol.SessionTranscript, body []byte, ok bool) {
	m := protocol.SessionTranscribed{TranscriptID: tr.TranscriptID, SessionID: tr.SessionID, Ok: ok}
	if ok {
		sum := sha256.Sum256(body)
		digest, size, n := hex.EncodeToString(sum[:]), len(body), bytes.Count(body, []byte("\n"))
		m.SHA256, m.Size, m.Entries = &digest, &size, &n
	} else {
		why := "transcript not found"
		m.Error = &why
	}
	a.send(protocol.TypeSessionTranscribed, m)
}

func jsonl(entries ...map[string]any) []byte {
	var b bytes.Buffer
	for _, e := range entries {
		raw, _ := json.Marshal(e)
		b.Write(raw)
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// TestLeadSwitchSameRuntime (#143): the lead switches its model on the same runtime: the running
// session gets session.set_mode with a request_id, the answer puts the model_switched card in the
// chat; a role save keeps the switch; a later fresh session still runs it (#151: kept until the next switch).
func TestLeadSwitchSameRuntime(t *testing.T) {
	tm := switchTeam(t, "session_controls")
	th, lead := tm.openThread(t, "Same", nil)
	path := "/api/conversations/" + th.ID + "/model"
	events := tm.modelEvents(t)
	var res switchResult
	tm.b.must(200, "PUT", path, map[string]any{"scope": "lead", "model": "claude-sonnet-5-5"}, &res)
	if res.Switch.How != "live" || res.Switch.FromRuntime != "claude" || res.Switch.ToRuntime != "claude" {
		t.Fatalf("switch %+v", res.Switch)
	}
	set := expectSetModeBody(t, lead)
	if set.RequestID == nil || set.Model == nil || *set.Model != "claude-sonnet-5-5" {
		t.Fatalf("set_mode %+v", set)
	}
	var opts struct{ Runtime, Model string }
	tm.b.must(200, "GET", "/api/session-options?role=lead&runtime=codex", nil, &opts) // a disabled agent of the lead role
	if opts.Runtime != "codex" {
		t.Fatalf("lead session options %+v", opts)
	}
	tm.b.must(200, "GET", "/api/session-options?role=coordinator&runtime=claude", nil, &opts)
	tm.b.must(422, "GET", "/api/session-options?role=lead&runtime=antigravity", nil, nil)
	var v leadModel
	tm.b.must(200, "GET", path, nil, &v)
	if !v.Pinned || v.Override != "claude-sonnet-5-5" || v.Agent.ID != "claude" || v.SwitchPending != nil || len(v.Choices) != 2 ||
		!v.Choices[0].Ready || v.Choices[1].Enabled || !v.Choices[1].Ready {
		t.Fatalf("view %+v", v)
	}
	modeSet(lead, *set.RequestID, true, "default", "claude-sonnet-5-5", "", "")
	eventually(t, "model_switched card", func() bool { return len(tm.cards(t, th.ID, "model_switched")) == 1 })
	card := tm.cards(t, th.ID, "model_switched")[0]
	if sw, _ := card.Meta["model_switch"].(map[string]any); sw["how"] != "live" || sw["to"].(map[string]any)["model"] != "claude-sonnet-5-5" {
		t.Fatalf("card %+v", card.Meta)
	}
	if tm.modelEvents(t) < events+2 {
		t.Fatalf("conversation_model events %d → %d", events, tm.modelEvents(t))
	}

	// Saving the roles (syncRoleModels) leaves the switch alone.
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		if roles.Roles[i].Tier == "lead" {
			roles.Roles[i].Agents[0].Model = "claude-new"
		}
	}
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	v = leadModel{}
	tm.b.must(200, "GET", path, nil, &v)
	if !v.Pinned || v.Model != "claude-sonnet-5-5" {
		t.Fatalf("after a role save %+v", v)
	}

	// The session ends for good (not resumable): the next one keeps the switch.
	emp := tm.employee(t, &th.ID, "lead")
	tm.inTx(t, func(tx *core.Tx) error {
		s, err := core.LiveSession(tm.w.ctx, tx, emp.ID)
		if err != nil {
			return err
		}
		return tm.w.e.Orch.CloseSession(tm.w.ctx, tx, s, "context_clear")
	})
	tm.thread = th
	tm.say("继续")
	_, open := expectOpen(t, tm.w, tm.n, emp.Name)
	if open.Claude == nil || open.Claude.Model != "claude-sonnet-5-5" {
		t.Fatalf("fresh session %+v", open.Claude)
	}
	v = leadModel{}
	tm.b.must(200, "GET", path, nil, &v)
	if !v.Pinned || v.Override != "claude-sonnet-5-5" {
		t.Fatalf("switch lost with its session %+v", v)
	}
}

// TestLeadSwitchCrossRuntime: an idle lead switches to the role's disabled Codex agent: the old
// session closes, its node reads the transcript and uploads it, messages sent meanwhile wait, and
// the Codex session opens with those messages after the intro, then the transcript; the card follows.
func TestLeadSwitchCrossRuntime(t *testing.T) {
	tm := switchTeam(t, "session_controls", "transcript")
	th, lead := tm.openThread(t, "Cross", nil)
	tm.thread = th
	path := "/api/conversations/" + th.ID + "/model"
	var res switchResult
	tm.b.must(200, "PUT", path, map[string]any{"scope": "lead", "agent": "codex", "model": "gpt-5.5"}, &res)
	if res.Switch.How != "handoff" || res.Switch.ToRuntime != "codex" {
		t.Fatalf("switch %+v", res.Switch)
	}
	// The answer already shows the handoff (GET's view), not the new agent as if it had taken.
	if p := res.State.SwitchPending; p == nil || p.Agent != "codex" || p.Stage != "transcript" || res.State.Runtime != "claude" {
		t.Fatalf("state in the PUT answer %+v", res.State)
	}
	tr := expectTranscript(t, tm, lead.session)
	if string(tr.SessionID) != lead.session || tr.Runtime != "claude" || tr.Resume.SDKSessionID == nil {
		t.Fatalf("transcript request %+v", tr)
	}
	tm.b.must(409, "PUT", path, map[string]any{"scope": "lead", "model": "gpt-5.4"}, nil) // still reading
	var v leadModel
	tm.b.must(200, "GET", path, nil, &v)
	if v.SwitchPending == nil || v.SwitchPending.Runtime != "codex" || v.SwitchPending.Model != "gpt-5.5" || v.SwitchPending.Stage != "transcript" || v.Model != "claude-role" {
		t.Fatalf("pending while reading %+v", v)
	}
	tm.say("切换期间的消息")
	expectNone(t, tm.n, protocol.TypeSessionOpen, 300*time.Millisecond, nil)

	body := jsonl(map[string]any{"role": "user", "text": "先看一下登录页"},
		map[string]any{"role": "thinking", "text": "要先读代码"},
		map[string]any{"role": "tool", "tool": "Bash", "input": "ls web", "output": "src", "ok": true},
		map[string]any{"role": "assistant", "text": "看完了"})
	if code := uploadTranscript(t, tm, "tr_unknown", body); code != 404 {
		t.Fatalf("upload of an unknown transcript = %d", code)
	}
	if code := uploadTranscript(t, tm, string(tr.TranscriptID), body); code != 204 {
		t.Fatalf("upload = %d", code)
	}
	transcribed(lead, tr, body, true)
	codex, open := expectOpen(t, tm.w, tm.n, lead.name(t, tm))
	if open.Codex == nil || open.Codex.Model != "gpt-5.5" || open.Resume != nil {
		t.Fatalf("codex session %+v %+v", open.Codex, open.Resume)
	}
	first := open.FirstMessage.Text
	for _, want := range []string{"[切换模型] 用户把你从 claude-role（Claude Code）切换到 gpt-5.5（Codex）", "【用户】先看一下登录页",
		"〔思考摘要〕要先读代码", "〔工具 Bash〕ls web\n〔结果 ✓〕src", "【你】看完了", "切换期间的消息"} {
		if !strings.Contains(first, want) {
			t.Errorf("first message lacks %q:\n%s", want, first)
		}
	}
	if strings.Index(first, "切换期间的消息") > strings.Index(first, "【用户】先看一下登录页") {
		t.Errorf("held messages go before the transcript:\n%s", first)
	}
	eventually(t, "card", func() bool { return len(tm.cards(t, th.ID, "model_switched")) == 1 })
	if c := tm.cards(t, th.ID, "model_switched")[0]; c.Meta["model_switch"].(map[string]any)["how"] != "handoff" {
		t.Fatalf("card %+v", c.Meta)
	}
	v = leadModel{}
	tm.b.must(200, "GET", path, nil, &v)
	if !v.Pinned || v.Agent.ID != "codex" || v.Runtime != "codex" || v.SwitchPending != nil || v.Override != "gpt-5.5" {
		t.Fatalf("after the switch %+v", v)
	}
	var view core.ThreadView
	tm.b.must(200, "GET", "/api/threads/"+th.ID, nil, &view)
	if len(view.Members) == 0 || view.Members[0].AgentID != "codex" || view.Members[0].Model != "gpt-5.5" {
		t.Fatalf("member list shows the switch: %+v", view.Members)
	}
	_ = codex
}

// turnStarted reports a turn start.
func (a *fakeAgent) turnStarted() {
	a.event("turn_started", func(ev *protocol.SessionEvent) {
		ev.TriggerMsgIds, ev.Tools = []protocol.MsgID{"m_turn"}, []string{"mcp__platform__update_plan"}
	})
}

// name is the lead's employee name (lead-<no>).
func (a *fakeAgent) name(t *testing.T, tm *team) string {
	t.Helper()
	s, err := core.SessionByID(tm.w.ctx, tm.w.e.Core.Pool, a.session)
	if err != nil {
		t.Fatal(err)
	}
	e, err := core.EmployeeByID(tm.w.ctx, tm.w.e.Core.Pool, s.EmployeeID)
	if err != nil {
		t.Fatal(err)
	}
	return e.Name
}

// TestLeadSwitchAfterTurn: a switch to another runtime while a turn runs waits for its end (no
// close meanwhile); a transcript the node could not read falls back to the recap in the switch's words.
func TestLeadSwitchAfterTurn(t *testing.T) {
	tm := switchTeam(t, "session_controls", "transcript")
	th, lead := tm.openThread(t, "After", nil)
	path := "/api/conversations/" + th.ID + "/model"
	lead.turnStarted()
	var res switchResult
	tm.b.must(200, "PUT", path, map[string]any{"scope": "lead", "agent": "codex", "model": ""}, &res)
	if res.Switch.How != "after_turn" {
		t.Fatalf("switch %+v", res.Switch)
	}
	var v leadModel
	tm.b.must(200, "GET", path, nil, &v)
	if v.SwitchPending == nil || v.SwitchPending.Agent != "codex" || v.SwitchPending.Stage != "turn" || v.Agent.ID != "claude" || v.Runtime != "claude" || v.Model != "claude-role" {
		t.Fatalf("pending %+v", v)
	}
	expectNone(t, tm.n, protocol.TypeSessionTranscript, 300*time.Millisecond, nil)
	name := lead.name(t, tm)
	lead.turnEnded(10, 100)
	tr := expectTranscript(t, tm, lead.session)
	transcribed(lead, tr, nil, false)
	_, open := expectOpen(t, tm.w, tm.n, name)
	if open.Codex == nil || open.Codex.Model != "gpt-role" || !strings.Contains(open.FirstMessage.Text, "原会话的完整记录没能读到") ||
		!strings.Contains(open.FirstMessage.Text, "切换到 gpt-role（Codex）") {
		t.Fatalf("fallback session %+v %q", open.Codex, open.FirstMessage.Text)
	}
}

// TestLeadSwitchNowTimesOut: when=now switches at once in the middle of a turn; a transcript that
// never comes is given up after the timeout and the recap goes instead.
func TestLeadSwitchNowTimesOut(t *testing.T) {
	tm := switchTeam(t, "session_controls", "transcript")
	th, lead := tm.openThread(t, "Now", nil)
	name := lead.name(t, tm)
	lead.turnStarted()
	var res switchResult
	tm.b.must(200, "PUT", "/api/conversations/"+th.ID+"/model", map[string]any{"scope": "lead", "agent": "codex", "model": "gpt-5.5", "when": "now"}, &res)
	if res.Switch.How != "handoff" {
		t.Fatalf("switch %+v", res.Switch)
	}
	tr := expectTranscript(t, tm, lead.session)
	if err := tm.w.e.Orch.SweepTranscripts(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	expectNone(t, tm.n, protocol.TypeSessionOpen, 200*time.Millisecond, nil) // not timed out yet
	if err := tm.w.e.Orch.SweepTranscripts(context.Background(), time.Now().Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	_, open := expectOpen(t, tm.w, tm.n, name)
	if open.Codex == nil || !strings.Contains(open.FirstMessage.Text, "原会话的完整记录没能读到") {
		t.Fatalf("after the timeout %+v", open.FirstMessage)
	}
	transcribed(lead, tr, nil, false) // too late: dropped quietly
}

// TestCoordinatorSwitch: the coordinator switches too: without a session the next one opens on
// the Codex agent (beating the project's coordinator_model); back to Claude on a node without
// transcript support goes at once with the recap. Its conversation has no thread scope.
func TestCoordinatorSwitch(t *testing.T) {
	tm := switchTeam(t, "session_controls")
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"coordinator_model": "claude-coord"}, nil)
	conv := tm.coordinatorConv(t)
	path := "/api/conversations/" + conv + "/model"
	tm.b.must(422, "PUT", path, map[string]any{"scope": "thread", "model": "x"}, nil)
	tm.b.must(422, "PUT", path, map[string]any{"scope": "lead", "agent": "antigravity", "model": ""}, nil)
	var res switchResult
	tm.b.must(200, "PUT", path, map[string]any{"scope": "lead", "agent": "codex", "model": ""}, &res)
	if res.Switch.How != "next_open" {
		t.Fatalf("switch %+v", res.Switch)
	}
	tm.b.must(202, "POST", "/api/conversations/"+conv+"/messages", map[string]any{"content": "你好"}, nil)
	coord, open := expectOpen(t, tm.w, tm.n, "coordinator")
	if open.Codex == nil || open.Codex.Model != "gpt-role" {
		t.Fatalf("coordinator on codex %+v %+v", open.Codex, open.Claude)
	}
	eventually(t, "card", func() bool { return len(tm.cards(t, conv, "model_switched")) == 1 })

	tm.b.must(200, "PUT", path, map[string]any{"scope": "lead", "agent": "claude", "model": "claude-sonnet-5-5"}, &res)
	if res.Switch.How != "handoff" {
		t.Fatalf("back %+v", res.Switch)
	}
	_, open = expectOpen(t, tm.w, tm.n, "coordinator")
	if open.Claude == nil || open.Claude.Model != "claude-sonnet-5-5" || !strings.Contains(open.FirstMessage.Text, "原会话的完整记录没能读到") {
		t.Fatalf("back on claude %+v", open.FirstMessage)
	}
	_ = coord
	var v leadModel
	tm.b.must(200, "GET", path, nil, &v)
	if !v.Pinned || v.Agent.ID != "claude" || v.Override != "claude-sonnet-5-5" {
		t.Fatalf("coordinator view %+v", v)
	}
}

// TestNewLeadAgent: open_thread lead_agent / lead_model start the lead on that agent (the role's
// disabled Codex one); an agent the role lacks is an isError result, a 422 for a forwarded new
// thread, and a new project's coordinator_agent must be in the coordinator role too.
func TestNewLeadAgent(t *testing.T) {
	tm := switchTeam(t)
	conv := tm.coordinatorConv(t)
	tm.b.must(202, "POST", "/api/conversations/"+conv+"/messages", map[string]any{"content": "开个讨论串"}, nil)
	coord, _ := expectOpen(t, tm.w, tm.n, "coordinator")
	if res := coord.call("open_thread", map[string]any{"title": "Bad", "brief": "x", "lead_agent": "antigravity"}); res.Ok {
		t.Fatalf("unknown agent %+v", res)
	}
	coord.mustCall("open_thread", map[string]any{"title": "Codex", "brief": "x", "lead_agent": "codex", "lead_model": "gpt-5.5"})
	_, open := expectOpen(t, tm.w, tm.n, "lead-1")
	if open.Codex == nil || open.Codex.Model != "gpt-5.5" {
		t.Fatalf("lead on codex %+v %+v", open.Codex, open.Claude)
	}
	var msgs struct {
		Items []core.MessageView `json:"items"`
	}
	tm.b.must(200, "GET", "/api/conversations/"+conv+"/messages", nil, &msgs)
	var mine []int64
	for _, m := range msgs.Items {
		if m.Role == "user" {
			mine = append(mine, m.ID)
		}
	}
	tm.b.must(422, "POST", "/api/conversations/"+conv+"/forward", map[string]any{"message_ids": mine,
		"new_thread": map[string]any{"title": "F", "lead_agent": "antigravity"}}, nil)

	tm.b.must(422, "POST", "/api/projects", map[string]any{"name": "q", "coordinator_agent": "antigravity"}, nil)
	var p struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "q2", "coordinator_agent": "codex"}, &p)
	tm.projectID = p.ID
	tm.coordinatorConv(t) // the coordinator starts on the project's coordinator_pick
	if e := tm.employee(t, nil, "coordinator"); e.PinAgent == nil || e.PinAgent.ID != "codex" || e.PinAgent.Session != "" {
		t.Fatalf("new coordinator pin %+v", e.PinAgent)
	}
}

// TestSwitchWaitsForItsAgent: a switch to an agent no node can run holds the session instead of
// falling back to the old runtime.
func TestSwitchWaitsForItsAgent(t *testing.T) {
	tm := switchTeam(t)
	var other nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "plain"}, &other) // not isolated: no Codex there
	// Written directly: PUT /api/roles refuses a changed agent no node can run (a saved agent's node
	// may still lose its isolation later).
	if _, err := store.Exec(tm.w.ctx, tm.w.db.Pool, `UPDATE at_roles SET agents = jsonb_set(agents, '{1,node_ids}', jsonb_build_array($1::text))
		WHERE tier = 'coordinator'`, other.Node.ID); err != nil {
		t.Fatal(err)
	}
	conv := tm.coordinatorConv(t)
	tm.b.must(200, "PUT", "/api/conversations/"+conv+"/model", map[string]any{"scope": "lead", "agent": "codex", "model": ""}, nil)
	tm.b.must(202, "POST", "/api/conversations/"+conv+"/messages", map[string]any{"content": "你好"}, nil)
	expectNone(t, tm.n, protocol.TypeSessionOpen, 300*time.Millisecond, nil)
	if n := tm.count(t, `SELECT count(*) FROM at_session_holds h JOIN at_employees e ON e.id = h.employee_id
		WHERE e.project_id = ? AND e.tier = 'coordinator' AND h.reason LIKE '%Codex%'`, tm.projectID); n != 1 {
		t.Fatalf("held sessions %d", n)
	}
}

func (tm *team) closeLive(t *testing.T, e core.Employee, reason string) {
	t.Helper()
	tm.inTx(t, func(tx *core.Tx) error {
		s, err := core.LiveSession(tm.w.ctx, tx, e.ID)
		if err != nil {
			return err
		}
		return tm.w.e.Orch.CloseSession(tm.w.ctx, tx, s, reason)
	})
}

// TestSwitchSurvivesRecovery: a switch outlasts its session, rebuilt (resume_failed, its node
// removed) or ended for good (#151); after a reset (the project's lead_pick: auto) the lead goes
// back to its role's enabled agent and a resume across runtimes becomes a recap.
func TestSwitchSurvivesRecovery(t *testing.T) {
	tm := switchTeam(t, "session_controls")
	th, lead := tm.openThread(t, "Recover", nil)
	tm.thread = th
	name := lead.name(t, tm)
	path := "/api/conversations/" + th.ID + "/model"
	tm.b.must(200, "PUT", path, map[string]any{"scope": "lead", "agent": "codex", "model": "gpt-5.5"}, nil)
	codex, open := expectOpen(t, tm.w, tm.n, name) // no transcript support: the recap at once
	if open.Codex == nil {
		t.Fatalf("switched %+v", open.Claude)
	}
	failed, why := true, "transcript gone"
	codex.send(protocol.TypeSessionOpened, protocol.SessionOpened{SessionID: protocol.SessionID(codex.session), OpenGen: protocol.OpenGen(codex.gen),
		ResumeFailed: &failed, Error: &why})
	_, open = expectOpen(t, tm.w, tm.n, name)
	if open.Codex == nil || open.Codex.Model != "gpt-5.5" {
		t.Fatalf("rebuilt after resume_failed %+v %+v", open.Codex, open.Claude)
	}
	emp := tm.employee(t, &th.ID, "lead")
	tm.closeLive(t, emp, "node_removed")
	tm.say("节点没了以后")
	_, open = expectOpen(t, tm.w, tm.n, name)
	if open.Codex == nil || open.Codex.Model != "gpt-5.5" {
		t.Fatalf("rebuilt after node removal %+v", open.Claude)
	}
	var v leadModel
	tm.b.must(200, "GET", path, nil, &v)
	if !v.Pinned || v.Agent.ID != "codex" {
		t.Fatalf("switch lost in a recovery %+v", v)
	}

	// Ended for good: still Codex.
	tm.closeLive(t, emp, "context_clear")
	tm.say("重新开始")
	_, open = expectOpen(t, tm.w, tm.n, name)
	if open.Codex == nil || open.Codex.Model != "gpt-5.5" || open.Resume != nil {
		t.Fatalf("after the session ended %+v %+v", open.Claude, open.Resume)
	}
	v = leadModel{}
	tm.b.must(200, "GET", path, nil, &v)
	if !v.Pinned || v.Agent.ID != "codex" {
		t.Fatalf("view after the end %+v", v)
	}

	// A reset without a session: the next one goes back to Claude, its Codex resume a recap.
	tm.closeLive(t, emp, "node_closed")
	tm.b.must(200, "PUT", path, map[string]any{"scope": "lead", "reset": true, "model": ""}, nil)
	tm.say("回到默认")
	_, open = expectOpen(t, tm.w, tm.n, name)
	if open.Claude == nil || open.Resume != nil || !strings.Contains(open.FirstMessage.Text, "[会话恢复]") {
		t.Fatalf("after a reset %+v %+v", open.Claude, open.FirstMessage)
	}
}

// TestSwitchNextOpenTranscript: a switch to another runtime saved while no session runs still
// reads the old session's transcript before the new session opens.
func TestSwitchNextOpenTranscript(t *testing.T) {
	tm := switchTeam(t, "session_controls", "transcript")
	conv := tm.coordinatorConv(t)
	tm.b.must(202, "POST", "/api/conversations/"+conv+"/messages", map[string]any{"content": "你好"}, nil)
	coord, _ := expectOpen(t, tm.w, tm.n, "coordinator")
	emp := tm.employee(t, nil, "coordinator")
	tm.closeLive(t, emp, "node_closed")
	var res switchResult
	tm.b.must(200, "PUT", "/api/conversations/"+conv+"/model", map[string]any{"scope": "lead", "agent": "codex", "model": "gpt-5.5"}, &res)
	if res.Switch.How != "next_open" {
		t.Fatalf("switch %+v", res.Switch)
	}
	tm.b.must(202, "POST", "/api/conversations/"+conv+"/messages", map[string]any{"content": "接着做"}, nil)
	ctx, cancel := tm.w.waitCtx()
	f, err := tm.n.Wait(ctx, protocol.TypeSessionTranscript, nil)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	var tr protocol.SessionTranscript
	_ = f.Decode(&tr)
	if string(tr.SessionID) != coord.session {
		t.Fatalf("transcript of %s, want %s", tr.SessionID, coord.session)
	}
	body := jsonl(map[string]any{"role": "user", "text": "你好"}, map[string]any{"role": "assistant", "text": "在的"})
	if code := uploadTranscript(t, tm, string(tr.TranscriptID), body); code != 204 {
		t.Fatalf("upload %d", code)
	}
	transcribed(coord, tr, body, true)
	_, open := expectOpen(t, tm.w, tm.n, "coordinator")
	if open.Codex == nil || !strings.Contains(open.FirstMessage.Text, "【你】在的") || !strings.Contains(open.FirstMessage.Text, "接着做") ||
		strings.Count(open.FirstMessage.Text, "[切换模型]") != 1 {
		t.Fatalf("next open with the transcript %+v %q", open.Codex, open.FirstMessage.Text)
	}
}

// TestSwitchChecks: a model the target runtime cannot run is refused (422, isError for
// open_thread); a reset while a switch waits for the turn's end cancels it (the turn's end
// re-reads the employee, no transcript is asked for).
func TestSwitchChecks(t *testing.T) {
	tm := switchTeam(t, "session_controls", "transcript")
	th, lead := tm.openThread(t, "Checks", nil)
	path := "/api/conversations/" + th.ID + "/model"
	tm.b.must(422, "PUT", path, map[string]any{"scope": "lead", "agent": "codex", "model": "claude-sonnet-5-5"}, nil)

	lead.turnStarted()
	var res switchResult
	tm.b.must(200, "PUT", path, map[string]any{"scope": "lead", "agent": "codex", "model": ""}, &res)
	if res.Switch.How != "after_turn" {
		t.Fatalf("switch %+v", res.Switch)
	}
	tm.b.must(200, "PUT", path, map[string]any{"scope": "lead", "reset": true, "model": ""}, &res)
	lead.turnEnded(10, 100)
	expectNone(t, tm.n, protocol.TypeSessionTranscript, 300*time.Millisecond, nil)

	conv := tm.coordinatorConv(t)
	tm.b.must(202, "POST", "/api/conversations/"+conv+"/messages", map[string]any{"content": "开串"}, nil)
	coord, _ := expectOpen(t, tm.w, tm.n, "coordinator")
	for _, args := range []map[string]any{{"lead_agent": "codex", "lead_model": "claude-x"}, {"lead_model": "bad model"}} {
		args["title"], args["brief"] = "Bad", "x"
		if r := coord.call("open_thread", args); r.Ok {
			t.Fatalf("open_thread %v accepted", args)
		}
	}
}
