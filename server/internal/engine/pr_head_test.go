package engine_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// once runs do when the fake GitHub gets the first request matching when, before answering it.
func (c *acceptCase) once(when func(r *http.Request) bool, do func()) {
	var first sync.Once
	c.set(func(gh *fakeGitHub) {
		gh.intercept = func(_ http.ResponseWriter, r *http.Request) bool {
			if when(r) {
				first.Do(do)
			}
			return false
		}
	})
}

func isPRRead(repo string) func(r *http.Request) bool {
	return func(r *http.Request) bool {
		return r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/"+repo+"/pulls/")
	}
}

func isMerge(repo string) func(r *http.Request) bool {
	return func(r *http.Request) bool {
		return r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/repos/"+repo+"/pulls/")
	}
}

// push puts a new head on the thread branch of a repository.
func (c *acceptCase) push(repo, sha string) {
	c.set(func(gh *fakeGitHub) { gh.refs[key(repo, c.thread.Branch)] = sha })
}

func (c *acceptCase) mergedHead(repo string) string {
	pr, _ := c.gh.prOf(repo, c.thread.Branch)
	return pr.mergedHead
}

// TestMergePRHeadMoved: commits pushed while the lead merges are not merged, whatever its workflow asks about CI;
// merge_pr says so and merges them when it is called again.
func TestMergePRHeadMoved(t *testing.T) {
	for _, ci := range []string{"checks", "background", "off"} {
		t.Run(ci, func(t *testing.T) {
			c, lead := newMergeCase(t)
			recordFlows(t, c.w, c.thread.ID, "auto/"+ci)
			c.once(isMerge("o/r"), func() { c.push("o/r", "sha-b") })
			res := lead.call("merge_pr", map[string]any{})
			if res.Ok || !strings.Contains(text(res), "o/r#"+itoa(c.pr)) || !strings.Contains(text(res), "新提交") || !strings.Contains(text(res), "再次调用 merge_pr") {
				t.Fatalf("ok %v %q", res.Ok, text(res))
			}
			if v := c.view(t); c.mergedHead("o/r") != "" || v.PRState != "open" || v.MergeError != nil {
				t.Fatalf("merged %q, %q %q", c.mergedHead("o/r"), v.PRState, mergeError(v))
			}
			lead.mustCall("merge_pr", map[string]any{})
			if got := c.mergedHead("o/r"); got != "sha-b" {
				t.Fatalf("merged %q", got)
			}
		})
	}
}

// TestMergePRHeadMovedInOneRepo: of two repositories only the one with new commits is left unmerged.
func TestMergePRHeadMovedInOneRepo(t *testing.T) {
	c, lead := newMergeCase(t)
	web := "o/web#" + itoa(c.secondPR(t))
	c.once(isMerge("o/r"), func() { c.push("o/web", "sha-b") })
	res := lead.call("merge_pr", map[string]any{})
	if res.Ok || !strings.Contains(text(res), web+"：") || !strings.Contains(text(res), "已合并：o/r#"+itoa(c.pr)+"；还没合并："+web) {
		t.Fatalf("ok %v %q", res.Ok, text(res))
	}
	if c.mergedHead("o/r") != "sha-thread" || c.mergedHead("o/web") != "" {
		t.Fatalf("merged %q %q", c.mergedHead("o/r"), c.mergedHead("o/web"))
	}
}

// TestAcceptHeadMoved: commits pushed while an accepted PR is merged do not end the acceptance: they are
// looked at again and merged.
func TestAcceptHeadMoved(t *testing.T) {
	for _, delivery := range []string{"pr", "manual"} {
		t.Run(delivery, func(t *testing.T) {
			c := newAcceptCase(t, delivery, "running")
			c.secondPR(t)
			c.once(isMerge("o/web"), func() { c.push("o/web", "sha-b") })
			c.update(t, map[string]any{"status": "review"})
			c.accept(t)
			v := c.waitFor(t, "done", func(v core.ThreadView) bool { return v.Status == "done" })
			if v.PRState != "merged" || v.MergeError != nil || c.mergedHead("o/web") != "sha-b" {
				t.Fatalf("%q %q merged %q", v.PRState, mergeError(v), c.mergedHead("o/web"))
			}
		})
	}
}
