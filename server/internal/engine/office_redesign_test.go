package engine_test

import (
	"encoding/json"
	"math"
	"net/url"
	"slices"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestOfficeRedesignEndpoints covers the redesigned office backend:
//   - AgentRunView thread fields, warned_at and real-time usage aggregation across sessions
//   - OfficeSnapshot open + 24h finished runs, and retired layout/replay routes returning 404
//   - GET /api/projects/{pid}/agents filters, cursor pagination and user isolation
//   - GET /api/projects/{pid}/agents/stats status counts, completion rate, sweep-line peak concurrency, by_def and by_thread
//   - GET /api/threads/{tid}/agents/{handle}/files diff stats, 30s KV caching and read-only fallback
//   - AgentRunDetail timeline merge and Progress historical activity
func TestOfficeRedesignEndpoints(t *testing.T) {
	gh, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	b := w.signUp("office-owner@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	b.must(200, "GET", "/api/roles", nil, nil)
	var conn struct{ ID string }
	b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	b.must(201, "POST", "/api/projects", map[string]any{
		"name":  "office-proj",
		"repos": []map[string]any{{"repo": defaultRepo, "git_connection_id": conn.ID}},
	}, &project)
	n := w.connect(node.Token, nodetest.Options{})
	var thread core.ThreadView
	b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "办公室重构", "brief": "重做办公室"}, &thread)
	_, _ = expectOpen(t, w, n, "lead-1")
	prepares(t, w, n, 1)

	ctx := w.ctx
	pool := w.e.Core.Pool

	var userID string
	if err := store.QueryRow(ctx, pool, `SELECT user_id FROM at_projects WHERE id = $1`, project.ID).Scan(&userID); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	var a1, a2, a3, aOld core.AgentRun
	err := w.e.Core.InTx(ctx, func(tx *core.Tx) error {
		var err error
		// a1: dev role, completed 15m ago (ran [now-30m, now-15m]), merged, has 2 usage turns + deliverable + question + message
		a1, err = core.InsertAgentRun(ctx, tx, core.NewAgentRun{
			ThreadID: thread.ID, ProjectID: project.ID, UserID: userID,
			DefKind: core.RunDefRole, DefName: "dev",
			Spec:         core.RunSpec{Runtime: "claude", Model: "claude-opus-5-5"},
			Title:        "实现办公室接口",
			Instruction:  "请实现办公室接口",
			Repos:        []core.RunRepo{{Repo: defaultRepo, Base: "main"}},
			BranchPrefix: "thread/1/agent/",
		})
		if err != nil {
			return err
		}
		// a2: dev role, running since now-25m (overlaps a1 and a3 -> peak concurrency = 3)
		a2, err = core.InsertAgentRun(ctx, tx, core.NewAgentRun{
			ThreadID: thread.ID, ProjectID: project.ID, UserID: userID,
			DefKind: core.RunDefRole, DefName: "dev",
			Spec:         core.RunSpec{Runtime: "claude", Model: "claude-opus-5-5"},
			Title:        "实现前端页面",
			Instruction:  "请实现前端",
			ReadOnly:     true,
			BranchPrefix: "thread/1/agent/",
			TimeoutMin:   10,
		})
		if err != nil {
			return err
		}
		// a3: qa role, failed at now-18m (ran [now-22m, now-18m], overlapping both a1 and a2)
		a3, err = core.InsertAgentRun(ctx, tx, core.NewAgentRun{
			ThreadID: thread.ID, ProjectID: project.ID, UserID: userID,
			DefKind: core.RunDefRole, DefName: "qa",
			Spec:         core.RunSpec{Runtime: "codex", Model: "gpt-5.2-codex"},
			Title:        "回归测试",
			Instruction:  "跑回归",
			ReadOnly:     true,
			BranchPrefix: "thread/1/agent/",
		})
		if err != nil {
			return err
		}
		// aOld: dev role, completed 30 hours ago -> excluded from OfficeSnapshot.Runs (24h window)
		aOld, err = core.InsertAgentRun(ctx, tx, core.NewAgentRun{
			ThreadID: thread.ID, ProjectID: project.ID, UserID: userID,
			DefKind: core.RunDefRole, DefName: "dev",
			Spec:         core.RunSpec{Runtime: "claude"},
			Title:        "旧任务",
			Instruction:  "旧指令",
			ReadOnly:     true,
			BranchPrefix: "thread/1/agent/",
		})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	// Set precise timestamps, usage rows, timeline artifacts and progress steps.
	resA1, _ := json.Marshal(protocol.AgentResult{Handle: "a1", Status: "completed", Summary: ptr("后端接口已完成并通过测试")})
	dueWarn := now.Add(-2 * time.Minute)
	if _, err := store.Exec(ctx, pool, `
		UPDATE at_agent_runs SET status = 'completed', result = $2,
			created_at = $3, started_at = $4, finished_at = $5 WHERE id = $1`,
		a1.ID, string(resA1), now.Add(-32*time.Minute), now.Add(-30*time.Minute), now.Add(-15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(ctx, pool, `
		UPDATE at_agent_runs SET status = 'running',
			created_at = $2, started_at = $3, timeout_at = $4 WHERE id = $1`,
		a2.ID, now.Add(-26*time.Minute), now.Add(-25*time.Minute), dueWarn); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(ctx, pool, `
		UPDATE at_agent_runs SET status = 'failed', error_kind = 'agent_failed',
			created_at = $2, started_at = $3, finished_at = $4 WHERE id = $1`,
		a3.ID, now.Add(-23*time.Minute), now.Add(-22*time.Minute), now.Add(-18*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(ctx, pool, `
		UPDATE at_agent_runs SET status = 'completed',
			created_at = $2, started_at = $3, finished_at = $4 WHERE id = $1`,
		aOld.ID, now.Add(-31*time.Hour), now.Add(-31*time.Hour), now.Add(-30*time.Hour)); err != nil {
		t.Fatal(err)
	}

	// Insert sessions + real-time usage rows for a1 and a2.
	if _, err := store.Exec(ctx, pool, `
		INSERT INTO at_agent_sessions (id, run_id, runtime, cwd, state) VALUES
			('sess_a1', $1, 'claude', '/tmp/a1', 'closed'),
			('sess_a2', $2, 'claude', '/tmp/a2', 'active')`, a1.ID, a2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(ctx, pool, `
		INSERT INTO at_usage (session_id, project_id, thread_id, turn_id, cost_usd, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens) VALUES
			('sess_a1', $1, $2, 't1', 0.40, 1000, 200, 5000, 300),
			('sess_a1', $1, $2, 't2', 0.60, 1500, 300, 6000, 100),
			('sess_a2', $1, $2, 't1', 0.25, 800, 120, 2000, 50)`, project.ID, thread.ID); err != nil {
		t.Fatal(err)
	}

	// Record two progress updates on running a2 via Engine.Progress + tool/message/question/deliverable/merge on a1.
	err = w.e.Core.InTx(ctx, func(tx *core.Tx) error {
		if err := w.e.Runs.Progress(ctx, tx, a2, "第一步：完成契约"); err != nil {
			return err
		}
		if err := w.e.Runs.Progress(ctx, tx, a2, "第二步：编写单测"); err != nil {
			return err
		}
		tid := thread.ID
		if err := tx.EmitActivity(ctx, project.ID, &tid, a1.Handle, msg.Text{Key: "Bash go test ./..."}); err != nil {
			return err
		}
		if _, err := core.InsertMessage(ctx, tx, core.NewMessage{
			ConversationID: tid, Role: "user", Author: "Alice", Kind: "chat",
			Content: "补充要求：加上缓存", Meta: map[string]any{"to": a1.Handle},
		}); err != nil {
			return err
		}
		if _, err := store.Exec(ctx, tx, `INSERT INTO at_questions (conversation_id, id, asker, audience, kind, text, status)
			VALUES ($1, 'q_a1', $2, 'user', 'question', '确认使用 30s TTL？', 'answered')`, tid, a1.Handle); err != nil {
			return err
		}
		if _, err := core.InsertDeliverable(ctx, tx, core.NewDeliverable{
			ProjectID: project.ID, ThreadID: &tid, Kind: "doc", Title: "接口说明", PublishedBy: a1.Handle,
		}); err != nil {
			return err
		}
		return tx.Gorm(ctx).Table("at_merge_queue").Create(map[string]any{
			"id": "mq_a1", "thread_id": tid, "employee": "lead", "handle": "mg1",
			"head_branch": a1.Branch, "status": "merged",
		}).Error
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. OfficeSnapshot: open runs + finished within 24h (aOld excluded), enriched AgentRunView + retired routes 404.
	var snap orchapi.OfficeSnapshot
	b.must(200, "GET", "/api/projects/"+project.ID+"/office", nil, &snap)
	if len(snap.Runs) != 3 || snap.Runs[0].Handle != "a3" || snap.Runs[1].Handle != "a2" || snap.Runs[2].Handle != "a1" {
		t.Fatalf("office runs = %+v", snap.Runs)
	}
	vA1 := snap.Runs[2]
	if vA1.ThreadID != thread.ID || vA1.ThreadNo != thread.No || vA1.ThreadTitle == "" {
		t.Fatalf("a1 thread fields = %+v", vA1)
	}
	if vA1.Usage.InputTokens != 2500 || vA1.Usage.OutputTokens != 500 || vA1.Usage.CacheReadTokens != 11000 ||
		vA1.Usage.CacheWriteTokens != 400 || vA1.Usage.Turns != 2 || math.Abs(vA1.Usage.CostUSD-1.0) > 1e-6 {
		t.Fatalf("a1 usage = %+v", vA1.Usage)
	}
	if snap.Runs[1].Usage.InputTokens != 800 || snap.Runs[1].Usage.Turns != 1 {
		t.Fatalf("a2 live usage = %+v", snap.Runs[1].Usage)
	}
	for _, retired := range []string{
		"/api/projects/" + project.ID + "/office/replay?from=2026-01-01T00:00:00Z&to=2026-01-01T01:00:00Z",
		"/api/office/layout",
		"/api/office/layouts/default",
		"/api/admin/office/layouts",
	} {
		if code, _ := b.do("GET", retired, nil); code != 403 && code != 404 {
			t.Fatalf("retired route %s answered %d", retired, code)
		}
	}

	// 2. GET /api/projects/{pid}/agents: filters, cursor pagination & user isolation.
	var page1, page2 orchapi.ProjectAgentRunList
	b.must(200, "GET", "/api/projects/"+project.ID+"/agents?limit=2", nil, &page1)
	if len(page1.Runs) != 2 || page1.Runs[0].Handle != "a3" || page1.Runs[1].Handle != "a2" || page1.NextBefore == nil {
		t.Fatalf("page1 = %+v", page1)
	}
	b.must(200, "GET", "/api/projects/"+project.ID+"/agents?limit=2&before="+url.QueryEscape(page1.NextBefore.Format(time.RFC3339Nano)), nil, &page2)
	if len(page2.Runs) != 2 || page2.Runs[0].Handle != "a1" || page2.Runs[1].Handle != "a4" || page2.NextBefore != nil {
		t.Fatalf("page2 = %+v", page2)
	}
	var filtered orchapi.ProjectAgentRunList
	b.must(200, "GET", "/api/projects/"+project.ID+"/agents?def_name=qa&status=failed,running", nil, &filtered)
	if len(filtered.Runs) != 1 || filtered.Runs[0].Handle != "a3" {
		t.Fatalf("filtered = %+v", filtered)
	}
	stranger := w.signUp("office-stranger@example.com")
	if code, _ := stranger.do("GET", "/api/projects/"+project.ID+"/agents", nil); code != 404 {
		t.Fatalf("stranger agents = %d", code)
	}
	if code, _ := stranger.do("GET", "/api/projects/"+project.ID+"/agents/stats", nil); code != 404 {
		t.Fatalf("stranger stats = %d", code)
	}

	// 3. GET /api/projects/{pid}/agents/stats: 1d vs 7d, sweep-line peak concurrency = 3.
	var stats1d orchapi.ProjectAgentStats
	b.must(200, "GET", "/api/projects/"+project.ID+"/agents/stats?days=1", nil, &stats1d)
	if stats1d.Total != 3 || stats1d.PeakConcurrency != 3 {
		t.Fatalf("stats 1d total/peak = %+v", stats1d)
	}
	if stats1d.ByStatus["completed"] != 1 || stats1d.ByStatus["running"] != 1 || stats1d.ByStatus["failed"] != 1 {
		t.Fatalf("stats 1d by_status = %+v", stats1d.ByStatus)
	}
	if math.Abs(stats1d.CompletionRate-0.5) > 1e-6 {
		t.Fatalf("stats 1d completion_rate = %v, want 0.5", stats1d.CompletionRate)
	}
	if len(stats1d.ByDef) != 2 || stats1d.ByDef[0].DefName != "dev" || stats1d.ByDef[0].Total != 2 ||
		math.Abs(stats1d.ByDef[0].AvgDurationS-900) > 1 || math.Abs(stats1d.ByDef[0].CostUSD-1.25) > 1e-6 {
		t.Fatalf("stats 1d by_def = %+v", stats1d.ByDef)
	}
	if len(stats1d.ByThread) != 1 || stats1d.ByThread[0].ThreadNo != thread.No ||
		stats1d.ByThread[0].Active != 1 || stats1d.ByThread[0].Completed != 1 || stats1d.ByThread[0].Failed != 1 {
		t.Fatalf("stats 1d by_thread = %+v", stats1d.ByThread)
	}

	// 4. GET /api/threads/{tid}/agents/{handle}/files: diff stats, 30s cache & read-only empty list.
	gh.mu.Lock()
	if gh.diffFiles == nil {
		gh.diffFiles = map[string][]map[string]any{}
	}
	gh.refs[defaultRepo+":"+thread.Branch] = "sha-thread"
	gh.refs[defaultRepo+":"+a1.Branch] = "sha-a1"
	gh.diffFiles[defaultRepo+":"+a1.Branch] = []map[string]any{
		{"filename": "server/internal/orchapi/office.go", "status": "modified", "additions": 42, "deletions": 18},
		{"filename": "server/internal/orchapi/agents.go", "status": "added", "additions": 120, "deletions": 0},
	}
	gh.mu.Unlock()

	var diff1, diff2, diffRO orchapi.AgentRunFiles
	b.must(200, "GET", "/api/threads/"+thread.ID+"/agents/a1/files", nil, &diff1)
	if diff1.Base != thread.Branch || diff1.Head != a1.Branch || len(diff1.Files) != 2 ||
		diff1.Files[0].Additions != 42 || diff1.Files[0].Deletions != 18 || diff1.Truncated {
		t.Fatalf("a1 files = %+v", diff1)
	}
	gh.mu.Lock()
	gh.diffFiles[defaultRepo+":"+a1.Branch] = []map[string]any{}
	gh.mu.Unlock()
	b.must(200, "GET", "/api/threads/"+thread.ID+"/agents/a1/files", nil, &diff2)
	if len(diff2.Files) != 2 {
		t.Fatalf("expected cached 2 files, got %+v", diff2)
	}
	b.must(200, "GET", "/api/threads/"+thread.ID+"/agents/a2/files", nil, &diffRO)
	if len(diffRO.Files) != 0 || diffRO.Head != "" {
		t.Fatalf("read-only files = %+v", diffRO)
	}

	// 5. AgentRunDetail timeline: progress history on a2, full lifecycle merge on a1.
	var detailA2, detailA1 orchapi.AgentRunDetail
	b.must(200, "GET", "/api/threads/"+thread.ID+"/agents/a2", nil, &detailA2)
	var progressTexts []string
	for _, item := range detailA2.Timeline {
		if item.Kind == "progress" {
			progressTexts = append(progressTexts, item.Text)
		}
	}
	if !slices.Equal(progressTexts, []string{"第一步：完成契约", "第二步：编写单测"}) {
		t.Fatalf("a2 progress history = %v, full timeline = %+v", progressTexts, detailA2.Timeline)
	}

	b.must(200, "GET", "/api/threads/"+thread.ID+"/agents/a1", nil, &detailA1)
	var kinds []string
	for _, item := range detailA1.Timeline {
		kinds = append(kinds, item.Kind)
	}
	for _, want := range []string{"spawned", "started", "tool", "message", "question", "deliverable", "finished", "merged"} {
		if !slices.Contains(kinds, want) {
			t.Fatalf("a1 timeline kinds %v lacks %s", kinds, want)
		}
	}
	for i := 1; i < len(detailA1.Timeline); i++ {
		if detailA1.Timeline[i].At.Before(detailA1.Timeline[i-1].At) {
			t.Fatalf("timeline out of order at %d: %+v", i, detailA1.Timeline)
		}
	}
}

// TestRunTimeoutWarnEmitsAgentRunEvent verifies that stamping warned_at emits EvAgentRun and surfaces warned_at + timeline warned.
func TestRunTimeoutWarnEmitsAgentRunEvent(t *testing.T) {
	rt := startLifeTeam(t, 2, func(e *engine.Engine) { e.Runs.Minute = 150 * time.Millisecond })
	rt.spawn(t, "超时预警测试") // timeout_min 8 -> warn at 1.2s, cancel 0.3s later (1.5s)
	var seqBefore int64
	if err := store.QueryRow(rt.w.ctx, rt.w.e.Core.Pool, `SELECT COALESCE(MAX(seq), 0) FROM at_events WHERE project_id = $1 AND type = 'agent_run'`, rt.projectID).Scan(&seqBefore); err != nil {
		t.Fatal(err)
	}
	rt.lead.expectSend("[Agent a1 · 超时提醒]")
	// Immediately after the warning (before cancel fires), check warned_at and the emitted EvAgentRun event.
	var detail orchapi.AgentRunDetail
	rt.b.must(200, "GET", "/api/threads/"+rt.thread.ID+"/agents/a1", nil, &detail)
	if detail.WarnedAt == nil {
		t.Fatalf("expected warned_at on AgentRunView, got nil")
	}
	hasWarnedTimeline := slices.ContainsFunc(detail.Timeline, func(x orchapi.AgentRunTimelineItem) bool { return x.Kind == "warned" })
	if !hasWarnedTimeline {
		t.Fatalf("expected warned in timeline, got %+v", detail.Timeline)
	}
	var warnEvents int
	if err := store.QueryRow(rt.w.ctx, rt.w.e.Core.Pool, `SELECT COUNT(*) FROM at_events WHERE project_id = $1 AND type = 'agent_run' AND seq > $2 AND payload->>'handle' = 'a1'`, rt.projectID, seqBefore).Scan(&warnEvents); err != nil {
		t.Fatal(err)
	}
	if warnEvents == 0 {
		t.Fatal("expected EvAgentRun event when warned_at was stamped")
	}
}
