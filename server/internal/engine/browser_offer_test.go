package engine_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/browserhub"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/browsers/browserstest"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

func browserTools(open protocol.SessionOpen) int {
	n := 0
	for _, p := range open.PlatformTools {
		if p.Name == "use_browser" || p.Name == "request_browser_help" {
			n++
		}
	}
	return n
}

// TestSessionBrowserOffer: a session gets a browser when the console has the service and its node
// knows browsers; the daemon's key works on the session's routes, and the end of the task closes
// the task's own browser.
func TestSessionBrowserOffer(t *testing.T) {
	svc := &browserstest.Fake{}
	tm := sharedTeamWith(t, func(e *engine.Engine) { e.Browsers.Service = svc })
	eventually(t, "the browser service", func() bool { return tm.w.e.Browsers.Available(tm.w.ctx) })
	tm.openThread(t, "Old daemon", nil) // the team's node lacks the feature
	var node struct{ ID string }
	db := tm.w.e.Core.Pool.Gorm(tm.w.ctx)
	if err := db.Raw(`SELECT id FROM at_nodes LIMIT 1`).Scan(&node).Error; err != nil {
		t.Fatal(err)
	}
	var sent []string
	if err := db.Raw(`SELECT body::text FROM at_node_commands WHERE type = 'session.open'`).Scan(&sent).Error; err != nil {
		t.Fatal(err)
	}
	var open protocol.SessionOpen
	if err := json.Unmarshal([]byte(sent[0]), &open); err != nil {
		t.Fatal(err)
	}
	if open.Browser != nil || browserTools(open) != 0 {
		t.Fatalf("offered to an old daemon: %+v", open.Browser)
	}

	tm.n.Close()
	tm.n = tm.w.connect(tm.token, nodetest.Options{Epoch: "e2", Features: append(slices.Clone(runFeatures), nodegw.FeatureBrowser)})
	var th2 struct {
		ID string
		No int
	}
	tm.b.must(201, "POST", "/api/projects/"+tm.projectID+"/threads", map[string]any{"title": "New", "brief": "do New"}, &th2)
	lead, open := expectOpen(t, tm.w, tm.n, "lead-"+strconv.Itoa(th2.No))
	if open.Browser == nil || !open.Browser.Enabled || open.Browser.HostLabel != browserhub.HostLabel(node.ID) || browserTools(open) != 2 {
		t.Fatalf("offer %+v, %d tools", open.Browser, browserTools(open))
	}

	call := func(method, path, token, session string, gen int) (int, []byte) {
		t.Helper()
		req, _ := http.NewRequest(method, tm.w.srv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-AT-Session", session)
		req.Header.Set("X-AT-Open-Gen", strconv.Itoa(gen))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var raw json.RawMessage
		_ = json.NewDecoder(resp.Body).Decode(&raw)
		return resp.StatusCode, raw
	}
	expect := func(want int, method, path, token, session string, gen int) []byte {
		t.Helper()
		code, raw := call(method, path, token, session, gen)
		if code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, code, want, raw)
		}
		return raw
	}
	expect(401, "POST", "/nodes/browser/keys", "nonsense", lead.session, lead.gen)
	expect(404, "POST", "/nodes/browser/keys", tm.token, lead.session, lead.gen+1)
	expect(400, "POST", "/nodes/browser/keys", tm.token, "", 1)
	var key browsers.Key
	if err := json.Unmarshal(expect(200, "POST", "/nodes/browser/keys", tm.token, lead.session, lead.gen), &key); err != nil {
		t.Fatal(err)
	}
	expect(401, "GET", "/nodes/browser/cdp", tm.token, "", 0) // the node's token is no session key
	expect(404, "GET", "/nodes/browser/streams/bst_x", key.Key, "", 0)
	expect(409, "GET", "/nodes/browser/files/guid", key.Key, "", 0)
	expect(400, "POST", "/nodes/browser/files", key.Key, "", 0)

	own, err := browsers.Create(tm.w.ctx, tm.w.e.Core.Pool, nil, browsers.Browser{UserID: projectOwner(t, tm), ProjectID: tm.projectID,
		ThreadID: &th2.ID, ConversationID: &th2.ID, Kind: browsers.KindTask})
	if err != nil {
		t.Fatal(err)
	}
	tm.b.must(200, "POST", "/api/threads/"+th2.ID+"/archive", nil, nil)
	eventually(t, "the task's browser to close", func() bool { _, err := browsers.ByID(tm.w.ctx, tm.w.e.Core.Pool, own.ID); return err != nil })
	expect(401, "GET", "/nodes/browser/files/guid", key.Key, "", 0)
}

func projectOwner(t *testing.T, tm *team) string {
	t.Helper()
	var id string
	if err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Raw(`SELECT user_id FROM at_projects WHERE id = ?`, tm.projectID).Scan(&id).Error; err != nil {
		t.Fatal(err)
	}
	return id
}
