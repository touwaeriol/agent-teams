package engine_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/browserhub"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/browsers/browserstest"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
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

// TestBrowserCard: an employee's first tab in a conversation puts one card there, which only the web sees.
func TestBrowserCard(t *testing.T) {
	tm := sharedTeam(t)
	tm.thread, _ = tm.openThread(t, "Look", nil)
	db := tm.w.e.Core.Pool.Gorm(tm.w.ctx)
	counts := func() (out [4]int) {
		t.Helper()
		if err := db.Raw(`SELECT (SELECT count(*) FROM at_notification_items), (SELECT count(*) FROM at_node_commands),
			(SELECT count(*) FROM at_feed), (SELECT count(*) FROM at_questions)`).Row().Scan(&out[0], &out[1], &out[2], &out[3]); err != nil {
			t.Fatal(err)
		}
		return out
	}
	before := counts()
	session := "s"
	open := func(conv, employee, target string) {
		t.Helper()
		if err := tm.w.e.Browsers.EmployeeTab(tm.w.ctx, browsers.Tab{BrowserID: "b1", TargetID: target, SessionID: &session,
			ConversationID: conv, OwnerLabel: employee}); err != nil {
			t.Error(err)
		}
	}
	var both sync.WaitGroup
	for _, target := range []string{"t1", "t1"} {
		both.Go(func() { open(tm.thread.ID, "a1", target) })
	}
	both.Wait()
	open(tm.thread.ID, "a1", "t2")
	open(tm.thread.ID, "a2", "t3")
	cards := ofKind(tm.threadMessages(t), orchestrator.CardBrowser)
	if len(cards) != 2 || cards[0].Author != "a1" || cards[0].Role != "system" || cards[1].Author != "a2" {
		t.Fatalf("cards %+v", cards)
	}
	if got, _ := cards[0].Meta["browser"].(map[string]any); got["browser_id"] != "b1" || got["target_id"] != "t1" {
		t.Fatalf("meta %+v", cards[0].Meta)
	}
	if after := counts(); after != before {
		t.Fatalf("notifications, commands, feed, questions: %v, before %v", after, before)
	}
}
