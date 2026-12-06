package engine_test

import (
	"context"
	"encoding/json"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/agentrun"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// fakeRuns stands in for the run engine: it records the user's actions.
type fakeRuns struct {
	userID   string
	messages []string
	by       []agentrun.Actor
}

func (f *fakeRuns) Get(_ context.Context, _ core.DB, _ core.Thread, in protocol.GetAgentInput) (protocol.GetAgentResult, error) {
	tail := "tail of " + string(*in.Handle)
	return protocol.GetAgentResult{OutputTail: &tail}, nil
}

func (f *fakeRuns) Message(ctx context.Context, tx *core.Tx, t core.Thread, handle string, by agentrun.Actor, text string, _ []core.AttachmentRef) (core.AgentRun, error) {
	f.messages, f.by = append(f.messages, handle+": "+text), append(f.by, by)
	return core.AgentRunByHandle(ctx, tx, f.userID, t.ID, handle)
}

func (f *fakeRuns) Cancel(ctx context.Context, tx *core.Tx, t core.Thread, handle string, _ agentrun.Actor, _ string) (core.AgentRun, error) {
	r, err := core.AgentRunByHandle(ctx, tx, f.userID, t.ID, handle)
	if err != nil {
		return r, err
	}
	if core.RunFinal(r.Status) {
		return r, agentrun.ErrFinal
	}
	return core.SetAgentRunStatus(ctx, tx, r, core.RunCancelled, core.RunChange{})
}

// TestAgentRunRoutes: the panel lists a thread's runs in handle order with their node and merge
// state, a detail carries the result and output tail, the user's message and cancel go to the
// run engine as the user, a final run cannot be cancelled and a stranger sees nothing.
func TestAgentRunRoutes(t *testing.T) {
	tm := attTeam(t, false) // a lead and no run yet: the test makes its own
	ctx := tm.w.ctx
	var userID string
	if err := store.QueryRow(ctx, tm.w.e.Core.Pool, `SELECT user_id FROM at_projects WHERE id = $1`, tm.projectID).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	fake := &fakeRuns{userID: userID}
	base := "/api/threads/" + tm.thread.ID + "/agents"
	// Without the engine wired the actions are unavailable, reads still work.
	tm.w.api.WithRuns(nil)
	tm.b.must(200, "GET", base, nil, nil)

	var a1 core.AgentRun
	err := tm.w.e.Core.InTx(ctx, func(tx *core.Tx) error {
		n := core.NewAgentRun{ThreadID: tm.thread.ID, ProjectID: tm.projectID, UserID: userID, DefKind: core.RunDefRole,
			DefName: "dev", Spec: core.RunSpec{Runtime: "claude", Model: "claude-opus-5-5"}, Title: "Backend",
			Instruction: "do it", BranchPrefix: "thread/1/agent/"}
		var err error
		if a1, err = core.InsertAgentRun(ctx, tx, n); err != nil {
			return err
		}
		n.Title, n.ReadOnly, n.GroupTag = "Review", true, "rev"
		if _, err = core.InsertAgentRun(ctx, tx, n); err != nil {
			return err
		}
		res, _ := json.Marshal(protocol.AgentResult{Handle: "a1", Status: "completed"})
		for _, to := range []string{core.RunStarting, core.RunRunning, core.RunCompleted} {
			ch := core.RunChange{}
			if to == core.RunCompleted {
				ch.Result = res
			}
			if a1, err = core.SetAgentRunStatus(ctx, tx, a1, to, ch); err != nil {
				return err
			}
		}
		return tx.Gorm(ctx).Table("at_merge_queue").Create(map[string]any{"id": "mq1", "thread_id": tm.thread.ID,
			"employee": "lead", "head_branch": a1.Branch, "status": "merged"}).Error
	})
	if err != nil {
		t.Fatal(err)
	}

	var list orchapi.AgentRunList
	tm.b.must(200, "GET", base, nil, &list)
	if len(list.Items) != 2 || list.Items[0].Handle != "a1" || list.Items[1].Handle != "a2" {
		t.Fatalf("list %+v", list.Items)
	}
	if !list.Items[0].Merged || list.Items[1].Merged || list.Items[1].Branch != "" || list.Items[0].Runtime != "claude" {
		t.Fatalf("facts %+v", list.Items)
	}
	tm.b.must(200, "GET", base+"?status=queued&group=rev", nil, &list)
	if len(list.Items) != 1 || list.Items[0].Handle != "a2" {
		t.Fatalf("filtered %+v", list.Items)
	}
	tm.b.must(503, "POST", base+"/a2/cancel", map[string]any{}, nil)
	if runs := tm.office(t).Runs; len(runs) != 2 || runs[0].Handle != "a2" || runs[1].Handle != "a1" || runs[0].DefName != "dev" || runs[0].ThreadNo != tm.thread.No {
		t.Fatalf("office runs %+v", runs)
	}

	tm.w.api.WithRuns(fake)
	var d orchapi.AgentRunDetail
	tm.b.must(200, "GET", base+"/a1", nil, &d)
	if d.Result == nil || d.Result.Status != "completed" || d.OutputTail != "tail of a1" || d.Instruction != "do it" {
		t.Fatalf("detail %+v", d)
	}
	tm.b.must(404, "GET", base+"/a9", nil, nil)

	var v orchapi.AgentRunView
	tm.b.must(202, "POST", base+"/a1/message", map[string]any{"content": "fix the test"}, &v)
	if v.Handle != "a1" || len(fake.messages) != 1 || fake.messages[0] != "a1: fix the test" || fake.by[0].Kind != "user" {
		t.Fatalf("message %+v %v %+v", v, fake.messages, fake.by)
	}
	tm.b.must(422, "POST", base+"/a1/message", map[string]any{"content": ""}, nil)
	tm.b.must(200, "POST", base+"/a2/cancel", map[string]any{"reason": "not needed"}, &v)
	if v.Status != core.RunCancelled {
		t.Fatalf("cancel %+v", v)
	}
	tm.b.must(409, "POST", base+"/a2/cancel", map[string]any{}, nil)

	var p struct {
		AgentRunsPerThread int `json:"agent_runs_per_thread"`
	}
	tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"agent_runs_per_thread": 3}, &p)
	if p.AgentRunsPerThread != 3 {
		t.Fatalf("agent_runs_per_thread = %d", p.AgentRunsPerThread)
	}
	tm.b.must(422, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"agent_runs_per_thread": 0}, nil)

	other := tm.w.signUp("agents-stranger@example.com")
	if code, _ := other.do("GET", base, nil); code != 404 {
		t.Fatalf("stranger list = %d", code)
	}
}
