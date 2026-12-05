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

func memberNames(v core.ThreadView) string {
	names := make([]string, len(v.Members))
	for i, m := range v.Members {
		names[i] = m.Name
	}
	return strings.Join(names, ",")
}

// TestRolesSavedRestaffs: saving the role templates re-staffs the project (a third dev appears).
func TestRolesSavedRestaffs(t *testing.T) {
	tm := sharedTeam(t)
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	qa := roles.Roles[2]
	qa.ID, qa.Role, qa.Title, qa.Count = "", "qa", "测试", 1
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": append(roles.Roles, qa)}, &roles)
	tm.openThread(t, "Only", nil) // a thread staffs the project
	roles.Roles[2].Count = 3
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	var staff string
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Raw(`SELECT string_agg(name || ':' || active, ' ' ORDER BY name) FROM at_employees
		WHERE project_id = ? AND thread_id IS NULL AND tier = 'member'`, tm.projectID).Scan(&staff).Error; err != nil {
		t.Fatal(err)
	}
	if staff != "dev-1:true dev-2:true dev-3:true qa-1:true" {
		t.Fatalf("staff after save %s", staff)
	}
}
