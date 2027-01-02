package delivery

import (
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
)

// TestPrepareError: a missing start branch tells the user where to fix it; other failures keep
// git's output.
func TestPrepareError(t *testing.T) {
	code := func(c protocol.GitResultErrorCode) *protocol.GitResult {
		msg := "git said no"
		return &protocol.GitResult{ErrorCode: &c, Error: &msg}
	}
	got := prepareError("dev-1", map[string]any{"repo": "o/r", "base": "main"}, code("base_missing")).String()
	if !strings.Contains(got, "起点分支 main 在仓库 o/r 里不存在") || !strings.Contains(got, "项目设置") || !strings.Contains(got, "发条消息重试") {
		t.Fatalf("missing base: %s", got)
	}
	if got := prepareError("dev-1", map[string]any{"repo": "o/r", "base": ""}, code("base_missing")).String(); !strings.Contains(got, "没有配置起点分支") || !strings.Contains(got, "发条消息重试") {
		t.Fatalf("no base: %s", got)
	}
	got = prepareError("a2", map[string]any{"run_id": "ar_1", "repo": "o/r", "base": "0123abc"}, code("base_missing")).String()
	if !strings.Contains(got, "起点 0123abc 在仓库 o/r 的远端找不到") || !strings.Contains(got, "spawn_agent") || strings.Contains(got, "项目设置") {
		t.Fatalf("missing base of a run: %s", got)
	}
	empty := code("base_missing")
	*empty.Error = "remote repository is empty: o/r has no branches"
	for _, base := range []string{"main", ""} {
		got = prepareError("lead-1", map[string]any{"repo": "o/r", "base": base}, empty).String()
		if !strings.Contains(got, "仓库 o/r 的远端还是空的") || !strings.Contains(got, "项目设置") || strings.Contains(got, "spawn_agent") {
			t.Fatalf("empty repository: %s", got)
		}
	}
	got = prepareError("a2", map[string]any{"run_id": "ar_1", "repo": "o/r", "base": "main"}, empty).String()
	if !strings.Contains(got, "仓库 o/r 的远端还是空的") || !strings.Contains(got, "spawn_agent") || strings.Contains(got, "项目设置") {
		t.Fatalf("empty repository of a run: %s", got)
	}
	if got := prepareError("dev-1", nil, code("dirty_conflict")).String(); !strings.Contains(got, "dirty_conflict") || !strings.Contains(got, "git said no") {
		t.Fatalf("other: %s", got)
	}
}
