package engine_test

import (
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// CI in the background (delivery ci.mode = background): nothing waits for GitHub CI; a failure
// is told once per commit — to the lead while the thread goes, to the coordinator after it ended
// or for a merged pull request's merge commit.

var backgroundCI = map[string]any{"ci": map[string]any{"mode": "background"}}

var (
	running = []map[string]any{{"name": "verify", "status": "in_progress"}}
	red     = []map[string]any{{"name": "verify", "status": "completed", "conclusion": "failure", "html_url": "https://ci/9"}}
)

// coordinatorCINotes are the coordinator's "[Thread #n · … · CI 失败]" notes.
func coordinatorCINotes(t *testing.T, w *world) []string {
	t.Helper()
	var notes []string
	if err := w.e.Core.Pool.Gorm(w.ctx).Table("at_messages").Where("author = 'platform' AND content LIKE ?", "[Thread #% · % · CI 失败]%").
		Pluck("content", &notes).Error; err != nil {
		t.Fatal(err)
	}
	return notes
}

func openWatches(t *testing.T, w *world) int64 {
	t.Helper()
	var n int64
	if err := w.e.Core.Pool.Gorm(w.ctx).Table("at_ci_watch").Where("settled_at IS NULL").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// TestBackgroundMergeSkipsCI: with CI still running everywhere the member branch goes straight
// into the thread branch (no trial branch); a later failure on the merged head reaches the lead
// once, and after the thread ended a failure reaches the coordinator once.
func TestBackgroundMergeSkipsCI(t *testing.T) {
	c := newMergeCaseWith(t, backgroundCI, func(gh *fakeGitHub) { gh.anyChecks = running })
	if strings.Contains(strings.Join(c.gh.mergeLog(), ","), "mq/") {
		t.Fatalf("a trial branch in background mode: %v", c.gh.mergeLog())
	}
	for _, o := range []protocol.SessionOpen{c.leadOpen, c.devOpen} {
		if !hasBackgroundSection(o) {
			t.Fatalf("%s prompt lacks the background CI section", o.SessionID)
		}
	}
	head, _ := c.gh.ref("thread/1-login")
	c.gh.mu.Lock()
	c.gh.checks[head] = red
	c.gh.mu.Unlock()
	note := c.lead.expectSend("[Thread #1 · CI 失败]")
	if !strings.Contains(note.Text, "后台 CI") || !strings.Contains(note.Text, "https://ci/9") {
		t.Fatalf("lead note %q", note.Text)
	}
	eventually(t, "watch settled", func() bool { return openWatches(t, c.w) == 0 })

	// A second merge, then the thread ends before its CI concludes: the coordinator is told, once.
	c.task(t, "加记住我")
	c.events.wait(t, "task", `"id":"t2"`, `"status":"done"`)
	head2, _ := c.gh.ref("thread/1-login")
	if head2 == head {
		t.Fatal("thread branch did not move")
	}
	c.b.must(200, "POST", "/api/threads/"+c.thread.ID+"/complete", map[string]any{}, nil)
	c.gh.mu.Lock()
	c.gh.checks[head2] = red
	c.gh.mu.Unlock()
	eventually(t, "coordinator told", func() bool { return len(coordinatorCINotes(t, c.w)) > 0 })
	time.Sleep(time.Second) // more merge loop ticks
	if notes := coordinatorCINotes(t, c.w); len(notes) != 1 || !strings.Contains(notes[0], head2) {
		t.Fatalf("coordinator notes %q", notes)
	}
}

func hasBackgroundSection(o protocol.SessionOpen) bool {
	return o.Claude != nil && o.Claude.SystemAppend != nil && strings.Contains(*o.Claude.SystemAppend, "## GitHub CI runs in the background")
}

// TestBlockingModesKeepTrialMerge: checks and off (with the merge_queue gate on) still merge
// through an mq/ trial branch, and their prompts have no background CI section.
func TestBlockingModesKeepTrialMerge(t *testing.T) {
	for _, mode := range []string{"checks", "off"} {
		t.Run(mode, func(t *testing.T) {
			c := newMergeCase(t, map[string]any{"ci": map[string]any{"mode": mode}})
			if !strings.Contains(strings.Join(c.gh.mergeLog(), ","), "mq/") {
				t.Fatalf("no trial branch in %s mode: %v", mode, c.gh.mergeLog())
			}
			for _, o := range []protocol.SessionOpen{c.leadOpen, c.devOpen} {
				if hasBackgroundSection(o) {
					t.Fatalf("%s prompt has the background CI section in %s mode", o.SessionID, mode)
				}
			}
		})
	}
}

// TestBackgroundPRNotBlocked: under merge_policy auto a pull request whose checks fail is merged
// all the same; the merge commit's failing CI reaches the coordinator once.
func TestBackgroundPRNotBlocked(t *testing.T) {
	c := newAcceptCase(t, "auto", "review")
	c.b.must(200, "PATCH", "/api/projects/"+c.thread.ProjectID, map[string]any{"delivery": backgroundCI}, nil)
	merge := "sha-pr-" + itoa(c.pr) + "-merge"
	c.set(func(gh *fakeGitHub) { gh.checks["sha-thread"], gh.checks[merge] = red, red })
	v := c.waitFor(t, "merged despite red checks", func(v core.ThreadView) bool { return v.PRState == "merged" })
	if mergeError(v) != "" {
		t.Fatalf("merge_error %q", mergeError(v))
	}
	eventually(t, "merge commit failure told", func() bool {
		for _, n := range coordinatorCINotes(t, c.w) {
			if strings.Contains(n, "PR #"+itoa(c.pr)+" 的合并提交 sha-pr-") {
				return true
			}
		}
		return false
	})
	time.Sleep(time.Second)
	count := 0
	for _, n := range coordinatorCINotes(t, c.w) {
		if strings.Contains(n, "的合并提交") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("merge commit told %d times: %q", count, coordinatorCINotes(t, c.w))
	}
}

// TestBackgroundChecksDoNotHoldEnd: under merge_policy pr checks that keep running do not hold
// the wrap-up: the lead is reminded that it can wrap up (saying CI runs in the background), the
// platform ends nothing by itself, and the PR is not merged.
func TestBackgroundChecksDoNotHoldEnd(t *testing.T) {
	c, lead := newEndCase(t, "总结")
	c.b.must(200, "PATCH", "/api/projects/"+c.thread.ProjectID, map[string]any{"delivery": backgroundCI}, nil)
	c.set(func(gh *fakeGitHub) { gh.checks["sha-thread"] = running })
	c.update(t, map[string]any{"status": "review"})
	note := lead.expectSend("可以收尾")
	if !strings.Contains(note.Text, "CI 在后台兜底，不挡合并") || strings.Contains(note.Text, "检查已通过") {
		t.Fatalf("reminder %q", note.Text)
	}
	v := c.stays(t, "review", 600*time.Millisecond)
	if v.PRState != "open" || c.mergeCalls() != 0 {
		t.Fatalf("background CI ended or merged by itself: %q merges %d", v.PRState, c.mergeCalls())
	}
}
