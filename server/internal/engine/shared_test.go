package engine_test

import (
	"fmt"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// sharedTeam is a project with one node and the default roles (dev × 2), no thread yet.
func sharedTeam(t *testing.T) *team {
	t.Helper()
	return sharedTeamWith(t, nil)
}

func sharedTeamWith(t *testing.T, tune func(*engine.Engine)) *team {
	t.Helper()
	w := newWorldWith(t, nil, tune)
	tm := &team{w: w, b: w.signUp("shared@example.com")}
	var node nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	tm.token = node.Token
	tm.b.must(200, "GET", "/api/roles", nil, nil)
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "p"}, &project)
	tm.projectID = project.ID
	tm.n = w.connect(node.Token, nodetest.Options{Features: runFeatures})
	return tm
}

// openThread opens a thread through the API and returns it with its lead's session.
func (tm *team) openThread(t *testing.T, title string, body map[string]any) (core.ThreadView, *fakeAgent) {
	t.Helper()
	if body == nil {
		body = map[string]any{}
	}
	body["title"], body["brief"] = title, "do "+title
	var th core.ThreadView
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", body, &th)
	lead, _ := expectOpen(t, tm.w, tm.n, fmt.Sprintf("lead-%d", th.No))
	lead.mustCall("update_plan", map[string]any{"steps": []map[string]string{{"title": "做", "status": "todo"}}})
	return th, lead
}

// startTask waits for the member's session.open carrying a task brief and confirms its delivery.
func startTask(t *testing.T, tm *team, name, needle string) (*fakeAgent, protocol.SessionOpen) {
	t.Helper()
	a, open := expectOpen(t, tm.w, tm.n, name)
	if open.FirstMessage == nil || !strings.Contains(open.FirstMessage.Text, needle) {
		t.Fatalf("%s first message %+v", name, open.FirstMessage)
	}
	a.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(a.session), MsgID: open.FirstMessage.MsgID})
	return a, open
}

// TestNoProjectStaff: members are only definitions: saving the role templates and opening a
// thread create no project member rows.
func TestNoProjectStaff(t *testing.T) {
	tm := sharedTeam(t)
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	qa := roles.Roles[2]
	qa.ID, qa.Role, qa.Title = "", "qa", "测试"
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": append(roles.Roles, qa)}, &roles)
	tm.openThread(t, "Only", nil)
	var n int64
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Raw(`SELECT count(*) FROM at_employees
		WHERE project_id = ? AND thread_id IS NULL AND tier = 'member'`, tm.projectID).Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d project members", n)
	}
}

// TestNodeSessionsRuntime: the Nodes page's session list says which runtime each session runs.
func TestNodeSessionsRuntime(t *testing.T) {
	tm := sharedTeam(t)
	tm.openThread(t, "Runtime", nil)
	var nodeID string
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Raw(`SELECT id FROM at_nodes LIMIT 1`).Scan(&nodeID).Error; err != nil {
		t.Fatal(err)
	}
	var list []store.NodeSession
	tm.b.must(200, "GET", "/api/nodes/"+nodeID+"/sessions", nil, &list)
	if len(list) != 1 || list[0].Employee != "lead-1" || list[0].Runtime != "claude" {
		t.Fatalf("node sessions %+v", list)
	}
}
