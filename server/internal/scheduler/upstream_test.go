package scheduler

import (
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

const upSHA = "abcdef0123456789abcdef0123456789abcdef01"

// TestOpenUpstream: only a soft dependency that is submitted but not merged yet is an upstream
// whose commits the task starts from; a hard one (wait_for done) never is.
func TestOpenUpstream(t *testing.T) {
	soft, hard := core.Task{DepWait: core.DepWaitSubmitted}, core.Task{DepWait: core.DepWaitDone}
	cases := []struct {
		task   core.Task
		status string
		want   bool
	}{
		{soft, "review", true}, {soft, "decision", true}, {soft, "merging", true},
		{soft, "done", false}, {soft, "running", false}, {soft, "blocked", false}, {soft, "pending", false},
		{hard, "review", false}, {hard, "merging", false}, {hard, "done", false},
	}
	for _, c := range cases {
		if got := openUpstream(c.task, core.Task{Status: c.status}); got != c.want {
			t.Errorf("%s dependency in %s: open %v, want %v", c.task.DepWait, c.status, got, c.want)
		}
	}
}

// TestUpstreamNote: the brief says per repository whether the sync merged the upstream's commit;
// a conflict names the files, anything else (absent, failed or no sync) gives the manual commands,
// and an upstream without a recorded commit (enqueued before complete_task) falls back to its
// branch head.
func TestUpstreamNote(t *testing.T) {
	up := core.Task{ID: "t1", Status: "review", Branch: "thread/1/dev-1", Pushed: map[string]string{"o/r": upSHA}}
	synced := func(u ...core.UpstreamSync) map[string]core.TaskSync {
		return map[string]core.TaskSync{"o/r": {Action: "reset", Upstreams: u}}
	}
	manual := "还没并入你的分支：开工前先 git fetch，再 git merge " + upSHA + "（在 origin/thread/1/dev-1 上）"
	cases := []struct {
		name string
		up   core.Task
		sync map[string]core.TaskSync
		want []string
	}{
		{"merged", up, synced(core.UpstreamSync{SHA: upSHA, Action: "merged"}), []string{"状态：审查中，还没合进讨论串分支（分支 thread/1/dev-1）", "o/r：提交 abcdef01，已并入你的分支"}},
		{"current", up, synced(core.UpstreamSync{SHA: upSHA, Action: "current"}), []string{"已并入你的分支"}},
		{"conflict", up, synced(core.UpstreamSync{SHA: upSHA, Action: "conflict", Conflicts: []string{"a.go", "b.go"}}),
			[]string{"合进你的分支时冲突，已中止：a.go、b.go。先 git fetch，再 git merge " + upSHA}},
		{"absent", up, synced(core.UpstreamSync{SHA: upSHA, Action: "absent"}), []string{manual}},
		{"sync failed", up, map[string]core.TaskSync{"o/r": {Error: "cannot merge"}}, []string{manual}},
		{"no sync", up, nil, []string{manual}},
		{"single repository head", core.Task{Status: "merging", Branch: "thread/1/dev-1", HeadSHA: upSHA},
			synced(core.UpstreamSync{SHA: upSHA, Action: "merged"}), []string{"状态：合并中", "仓库：提交 abcdef01，已并入你的分支"}},
		{"no commit recorded", core.Task{Status: "merging", Branch: "thread/1/dev-1"}, nil,
			[]string{"平台没有记录它的提交：开工前先 git fetch，再 git merge origin/thread/1/dev-1"}},
	}
	for _, c := range cases {
		var b strings.Builder
		upstreamNote(&b, core.Task{DepWait: core.DepWaitSubmitted, Sync: c.sync}, c.up)
		for _, w := range c.want {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: note misses %q:\n%s", c.name, w, b.String())
			}
		}
	}
}
