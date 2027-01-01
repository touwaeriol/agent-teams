package engine_test

import (
	"context"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestAntigravityNeedsAReadyNode: an Antigravity run's session goes to the node whose hello
// reports agy installed and logged in, never to one that did not report it, even though that one
// comes first and has more free slots (pickNode's fallback would otherwise take it).
func TestAntigravityNeedsAReadyNode(t *testing.T) {
	w := newWorld(t, nil)
	tm := &team{w: w, b: w.signUp("agy@example.com")}
	var bare, ready nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "bare"}, &bare)
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "agy"}, &ready)
	tm.n = w.connect(bare.Token, nodetest.Options{MaxActive: 8, Isolation: "agent_user", Features: runFeatures})
	cli, auth := "1.5.14", protocol.AntigravityRuntimeAuth("oauth")
	n2 := w.connect(ready.Token, nodetest.Options{MaxActive: 2, Isolation: "agent_user", Features: runFeatures, Runtimes: &protocol.Runtimes{Antigravity: &protocol.AntigravityRuntime{CLI: &cli, Auth: &auth}}})
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		r := &roles.Roles[i]
		switch {
		case r.Tier != "member":
			r.NodeIDs = []string{bare.Node.ID}
		case r.Role == "dev":
			r.Runtime, r.Runtimes, r.Model = "antigravity", []string{"antigravity"}, ""
		}
	}
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "p"}, &project)
	tm.projectID = project.ID

	_, lead := tm.openThread(t, "Agy", nil)
	lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "port the parser"})
	_, open := expectOpen(t, w, n2, "a1")
	if open.Runtime != "antigravity" || open.Antigravity == nil {
		t.Fatalf("a1 open: runtime %q antigravity %+v", open.Runtime, open.Antigravity)
	}
	done, cancel := context.WithCancel(w.ctx)
	cancel()
	if f, err := tm.n.Wait(done, protocol.TypeSessionOpen, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), `"name":"a1"`) }); err == nil {
		t.Fatalf("the node without agy got a1's session.open: %s", f.Body)
	}
}

// TestAntigravityRuntimeStatus: on a daemon with runtime_status the node.runtimes report decides
// for Antigravity too, whatever hello says: reported not logged in, the run waits queued with the
// reason naming Antigravity; once the node reports agy logged in, it opens there.
func TestAntigravityRuntimeStatus(t *testing.T) {
	w := newWorld(t, nil)
	tm := &team{w: w, b: w.signUp("agy-status@example.com")}
	var node nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "n1"}, &node)
	// hello says agy is logged in; a daemon with runtime_status is judged by its report instead.
	cli, auth := "1.5.14", protocol.AntigravityRuntimeAuth("oauth")
	tm.n = w.connect(node.Token, nodetest.Options{MaxActive: 8, Isolation: "agent_user", Features: append(statusFeatures, runFeatures...),
		Runtimes: &protocol.Runtimes{Antigravity: &protocol.AntigravityRuntime{CLI: &cli, Auth: &auth}}})
	// Saved before the report: a new agent no node can run would be refused.
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		if r := &roles.Roles[i]; r.Tier == "member" && r.Role == "dev" {
			r.Runtime, r.Runtimes, r.Model = "antigravity", []string{"antigravity"}, ""
		}
	}
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	ctx, cancel := w.waitCtx()
	defer cancel()
	if err := tm.n.SendUnreliable(ctx, protocol.TypeNodeRuntimes, cliReport("hello", map[string]string{"claude": "subscription", "antigravity": "none"})); err != nil {
		t.Fatal(err)
	}
	eventually(t, "report stored", func() bool { return len(tm.b.nodeCLIs(t, node.Node.ID).CLIs) == 2 })
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "p"}, &project)
	tm.projectID = project.ID

	_, lead := tm.openThread(t, "Agy", nil)
	lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "port the parser"})
	eventually(t, "a1 queued: agy not logged in", func() bool {
		var reason string
		_ = store.QueryRow(w.ctx, w.db.Pool, `SELECT queue_reason FROM at_agent_runs WHERE handle = 'a1' AND status = 'queued'`).Scan(&reason)
		return strings.Contains(reason, "n1：未登录 Antigravity")
	})
	expectNone(t, tm.n, protocol.TypeSessionOpen, 300*time.Millisecond, func(f nodetest.Frame) bool { return strings.Contains(string(f.Body), `"name":"a1"`) })

	if err := tm.n.SendUnreliable(ctx, protocol.TypeNodeRuntimes, cliReport("fs_event", map[string]string{"claude": "subscription", "antigravity": "subscription"})); err != nil {
		t.Fatal(err)
	}
	_, open := expectOpen(t, w, tm.n, "a1")
	if open.Runtime != "antigravity" || open.Antigravity == nil {
		t.Fatalf("a1 open: runtime %q antigravity %+v", open.Runtime, open.Antigravity)
	}
	ready := map[string]bool{}
	for _, c := range tm.b.nodeCLIs(t, node.Node.ID).CLIs {
		ready[c.Runtime] = c.Ready
	}
	if len(ready) != 2 || !ready["antigravity"] || !ready["claude"] {
		t.Fatalf("node clis ready %v", ready)
	}
}

// TestQueueReasonNamesEachNode: an Antigravity run no node can take says why for each of them, the
// node ruled out before the pick (not isolated) included; once the quota resets, the run opens on
// the isolated node.
func TestQueueReasonNamesEachNode(t *testing.T) {
	w := newWorld(t, nil)
	tm := &team{w: w, b: w.signUp("agy-reasons@example.com")}
	var open, isolated nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "claude"}, &open)
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "docker-erio"}, &isolated)
	cli, auth := "1.5.14", protocol.AntigravityRuntimeAuth("oauth")
	agy := &protocol.Runtimes{Antigravity: &protocol.AntigravityRuntime{CLI: &cli, Auth: &auth}}
	tm.n = w.connect(open.Token, nodetest.Options{MaxActive: 8, Features: runFeatures, Runtimes: agy})
	n2 := w.connect(isolated.Token, nodetest.Options{MaxActive: 8, Isolation: "agent_user", Features: append([]string{"usage"}, runFeatures...), Runtimes: agy})
	var roles struct{ Roles []store.Role }
	tm.b.must(200, "GET", "/api/roles", nil, &roles)
	for i := range roles.Roles {
		switch r := &roles.Roles[i]; {
		case r.Tier != "member":
			r.NodeIDs = []string{open.Node.ID}
		case r.Role == "dev":
			r.Runtime, r.Runtimes, r.Model = "antigravity", []string{"antigravity"}, ""
		}
	}
	tm.b.must(200, "PUT", "/api/roles", map[string]any{"roles": roles.Roles}, nil)
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "p"}, &project)
	tm.projectID = project.ID
	_, lead := tm.openThread(t, "Agy", nil)

	weekly := func(pct float64) {
		t.Helper()
		now, group := time.Now().UTC(), "Gemini"
		if err := n2.SendUnreliable(w.ctx, protocol.TypeNodeUsage, protocol.NodeUsage{Runtimes: protocol.NodeUsageRuntimes{
			Antigravity: &protocol.RuntimeUsage{Auth: "subscription", Status: "ok", FetchedAt: &now,
				Windows: []protocol.UsageWindow{{Key: "weekly_model", Label: &group, UsedPercent: pct}}}}}); err != nil {
			t.Fatal(err)
		}
		eventually(t, "usage cached", func() bool {
			u := w.e.Gateway.Usage(isolated.Node.ID)
			return u != nil && u.Antigravity != nil && len(u.Antigravity.Windows) == 1 && u.Antigravity.Windows[0].UsedPercent == pct
		})
	}
	weekly(96.4)
	lead.mustCall("spawn_agent", map[string]any{"agent": "dev", "instruction": "port the parser"})
	var status, reason string
	if err := store.QueryRow(w.ctx, w.db.Pool, `SELECT status, queue_reason FROM at_agent_runs WHERE handle = 'a1'`).Scan(&status, &reason); err != nil {
		t.Fatal(err)
	}
	if want := "没有可用的节点：docker-erio：每周 Gemini 额度已用 96.4%；claude：未标记隔离（Antigravity 只派到隔离的节点）"; status != "queued" || reason != want {
		t.Fatalf("a1 %s: %q, want %q", status, reason, want)
	}
	weekly(20)
	expectOpen(t, w, n2, "a1")
}
