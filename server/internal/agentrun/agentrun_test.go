package agentrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
)

func TestLostKind(t *testing.T) {
	for kind, want := range map[string]protocol.AgentErrorKind{
		"quota":   protocol.AgentErrorKindQuota,
		"crashed": protocol.AgentErrorKindNodeLost, "node_lost": protocol.AgentErrorKindNodeLost, "": protocol.AgentErrorKindNodeLost,
	} {
		if got := lostKind(kind); got != want {
			t.Errorf("lostKind(%q) = %s, want %s", kind, got, want)
		}
	}
}

func TestClip(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{{"  短  ", 4, "短"}, {"一二三四五", 5, "一二三四五"}, {"一二三四五", 3, "一二三…"}, {"", 3, ""}} {
		if got := clip(c.in, c.n); got != c.want {
			t.Errorf("clip(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

// TestToQueue: every way back to the queue is a legal walk of the state machine.
func TestToQueue(t *testing.T) {
	for from, path := range toQueue {
		at := from
		for _, to := range path {
			if !core.RunCanMove(at, to) {
				t.Fatalf("%s: %s → %s is not allowed", from, at, to)
			}
			at = to
		}
		if at != core.RunQueued {
			t.Fatalf("%s ends at %s", from, at)
		}
	}
}

func TestPushedCommits(t *testing.T) {
	commits, failed := pushedCommits([]delivery.PushOutcome{
		{Repo: "o/a", Done: true, OK: true, SHA: "aaaa111"},
		{Repo: "o/b", Done: true, OK: true, Unchanged: true, SHA: "bbbb222"}, // nothing new: no commit
		{Repo: "o/c", Done: true, OK: false, Result: protocol.GitResult{Error: ptr("rejected")}},
		{Repo: "o/d", Done: true, OK: true}, // no sha reported
	})
	if len(commits) != 1 || commits["o/a"] != "aaaa111" {
		t.Fatalf("commits %v", commits)
	}
	if len(failed) != 1 || !strings.HasPrefix(failed[0], "o/c（") {
		t.Fatalf("failed %v", failed)
	}
	if commits, failed := pushedCommits(nil); commits != nil || failed != nil {
		t.Fatalf("no push: %v %v", commits, failed)
	}
}

// result is a stored result (handle and status are required, as finish writes them).
func result(res protocol.AgentResult) json.RawMessage {
	res.Handle, res.Status = "a0", protocol.AgentFinalStatusCompleted
	return asJSON(res)
}

func TestResultText(t *testing.T) {
	quota := protocol.AgentErrorKindQuota
	for _, c := range []struct {
		name string
		run  core.AgentRun
		want []string
		not  []string
	}{
		{"completed", core.AgentRun{Handle: "a1", Status: core.RunCompleted, Branch: "thread/1/agent/a1",
			Result: result(protocol.AgentResult{Summary: ptr("做完了"), Commits: protocol.AgentResultCommits{"o/r": "0123456789"},
				Checks: []protocol.AgentCheck{{Command: "go test", Ok: true}, {Command: "lint", Ok: false}}})},
			[]string{"[Agent a1 · completed] 做完了", "分支 thread/1/agent/a1", "o/r 0123456", "检查 1/2 通过", `get_agent("a1")`}, nil},
		{"no checks", core.AgentRun{Handle: "a2", Status: core.RunCompleted, Branch: "b"}, []string{"没有报告检查"}, nil},
		{"read-only", core.AgentRun{Handle: "a3", Status: core.RunCompleted, ReadOnly: true}, nil, []string{"没有报告检查", "分支"}},
		{"failed", core.AgentRun{Handle: "a4", Status: core.RunFailed, Result: result(protocol.AgentResult{ErrorKind: &quota, Summary: ptr("额度")})},
			[]string{"[Agent a4 · failed] quota： 额度"}, nil},
		{"timed out", core.AgentRun{Handle: "a5", Status: core.RunTimedOut, TimeoutMin: 20, Result: result(protocol.AgentResult{Summary: ptr("半截")})},
			[]string{"运行超过 25 分钟，已取消"}, []string{"半截"}},
	} {
		got := resultText(c.run)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q lacks %q", c.name, got, w)
			}
		}
		for _, n := range c.not {
			if strings.Contains(got, n) {
				t.Errorf("%s: %q has %q", c.name, got, n)
			}
		}
	}
}

func TestSchemaError(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","required":["n"],"properties":{"n":{"type":"integer"}}}`)
	for _, c := range []struct {
		name   string
		schema json.RawMessage
		data   any
		bad    bool
	}{
		{"none", nil, map[string]any{}, false},
		{"null", json.RawMessage("null"), 1, false},
		{"valid", schema, map[string]any{"n": 3}, false},
		{"missing", schema, map[string]any{}, true},
		{"wrong type", schema, map[string]any{"n": "x"}, true},
		{"bad schema", json.RawMessage(`{"type":`), 1, true},
	} {
		if got := schemaError(c.schema, c.data); (got != "") != c.bad {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

func TestUnstartable(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{fmt.Errorf("%w: from_agents a9", ErrUnknownAgent), true}, {ErrNoAgent, true}, {fmt.Errorf("thread: %w", core.ErrNotFound), true},
		{errors.New("connection reset"), false}, {context.Canceled, false},
	} {
		if got := unstartable(c.err); got != c.want {
			t.Errorf("unstartable(%v) = %v", c.err, got)
		}
	}
}

func TestLegacyRolePrefix(t *testing.T) {
	for _, c := range []struct {
		in   string
		role string
		ok   bool
	}{
		{"dev-1", "dev", true},
		{"code-reviewer-12", "code-reviewer", true},
		{"dev-0", "", false},
		{"dev-01", "", false},
		{"dev", "", false},
		{"-1", "", false},
		{"dev-", "", false},
		{"dev-x", "", false},
	} {
		role, ok := legacyRolePrefix(c.in)
		if ok != c.ok || (ok && role != c.role) {
			t.Errorf("legacyRolePrefix(%q) = (%q, %v), want (%q, %v)", c.in, role, ok, c.role, c.ok)
		}
	}
}

// TestHandleRe: a base that looks like a handle but is as long as an abbreviated sha is a commit.
func TestHandleRe(t *testing.T) {
	for base, want := range map[string]bool{"a1": true, "a120": true, "a12345": true, "a123456": false, "a1234567": false, "develop": false, "a": false} {
		if got := handleRe.MatchString(base); got != want {
			t.Errorf("handleRe %q = %v", base, got)
		}
	}
}
