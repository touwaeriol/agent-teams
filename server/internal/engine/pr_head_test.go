package engine_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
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

func isChecks(sha string) func(r *http.Request) bool {
	return func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/commits/"+sha+"/check-runs") }
}

func isMerge(repo string) func(r *http.Request) bool {
	return func(r *http.Request) bool {
		return r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/repos/"+repo+"/pulls/")
	}
}

// push puts a new head with these checks on the thread branch of a repository.
func (c *acceptCase) push(repo, sha string, checks ...map[string]any) {
	c.set(func(gh *fakeGitHub) {
		gh.refs[key(repo, c.thread.Branch)] = sha
		gh.checks[sha] = append([]map[string]any{}, checks...)
	})
}

func verify(conclusion string) map[string]any {
	if conclusion == "" {
		return map[string]any{"name": "verify", "status": "in_progress"}
	}
	return map[string]any{"name": "verify", "status": "completed", "conclusion": conclusion}
}

func (c *acceptCase) mergedHead(repo string) string {
	pr, _ := c.gh.prOf(repo, c.thread.Branch)
	return pr.mergedHead
}

func (c *acceptCase) ci(t *testing.T, ci map[string]any) {
	t.Helper()
	c.b.must(200, "PATCH", "/api/projects/"+c.thread.ProjectID, map[string]any{"delivery": map[string]any{"ci": ci}}, nil)
}

// TestMergePRHeadMoved: commits pushed after merge_pr read the checks are not merged with them, whenever
// they arrive and whatever the CI mode; merge_pr says so and merges them once they pass too.
func TestMergePRHeadMoved(t *testing.T) {
	for name, s := range map[string]struct {
		mode string
		when func(r *http.Request) bool
	}{
		"after the checks were read": {"checks", isChecks("sha-thread")},
		"while the merge is sent":    {"checks", isMerge("o/r")},
		"background":                 {"background", isMerge("o/r")},
		"off":                        {"off", isMerge("o/r")},
	} {
		t.Run(name, func(t *testing.T) {
			c, lead := newMergeCase(t)
			recordFlows(t, c.w, c.thread.ID, "auto/"+s.mode)
			c.once(s.when, func() { c.push("o/r", "sha-b", verify("failure")) })
			res := lead.call("merge_pr", map[string]any{})
			if res.Ok || !strings.Contains(text(res), "o/r#"+itoa(c.pr)) || !strings.Contains(text(res), "新提交") || !strings.Contains(text(res), "再次调用 merge_pr") {
				t.Fatalf("ok %v %q", res.Ok, text(res))
			}
			if v := c.view(t); c.mergedHead("o/r") != "" || v.PRState != "open" || v.MergeError != nil {
				t.Fatalf("merged %q, %q %q", c.mergedHead("o/r"), v.PRState, mergeError(v))
			}
			if s.mode == "checks" {
				if res := lead.call("merge_pr", map[string]any{}); res.Ok || !strings.Contains(text(res), "verify：failure") {
					t.Fatalf("ok %v %q", res.Ok, text(res))
				}
				c.push("o/r", "sha-b", verify("success"))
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
	c.once(isMerge("o/r"), func() { c.push("o/web", "sha-b", verify("failure")) })
	res := lead.call("merge_pr", map[string]any{})
	if res.Ok || !strings.Contains(text(res), web+"：") || !strings.Contains(text(res), "已合并：o/r#"+itoa(c.pr)+"；还没合并："+web) {
		t.Fatalf("ok %v %q", res.Ok, text(res))
	}
	if c.mergedHead("o/r") != "sha-thread" || c.mergedHead("o/web") != "" {
		t.Fatalf("merged %q %q", c.mergedHead("o/r"), c.mergedHead("o/web"))
	}
}

// TestAcceptHeadMoved: commits pushed while an accepted PR is merged do not end the acceptance: it waits
// for their checks, in every repository, and merges them once they pass.
func TestAcceptHeadMoved(t *testing.T) {
	for _, delivery := range []string{"manual", "auto"} {
		for name, when := range map[string]func(r *http.Request) bool{"after the checks were read": isChecks("sha-web"), "while the merge is sent": isMerge("o/web")} {
			t.Run(delivery+" "+name, func(t *testing.T) {
				c := newAcceptCase(t, delivery, "running")
				c.secondPR(t)
				c.once(when, func() { c.push("o/web", "sha-b", verify("")) })
				c.update(t, map[string]any{"status": "review"})
				c.accept(t)
				c.waitFor(t, "the other repository merged", func(v core.ThreadView) bool { return prStates(v) == "o/r:merged,o/web:accepting" })
				if v := c.stays(t, "review", time.Second); v.PRState != "accepting" || v.MergeError != nil || c.mergedHead("o/web") != "" {
					t.Fatalf("%q %q merged %q", v.PRState, mergeError(v), c.mergedHead("o/web"))
				}
				c.push("o/web", "sha-b", verify("success"))
				v := c.waitFor(t, "done", func(v core.ThreadView) bool { return v.Status == "done" })
				if v.PRState != "merged" || c.mergedHead("o/web") != "sha-b" {
					t.Fatalf("%q merged %q", v.PRState, c.mergedHead("o/web"))
				}
			})
		}
	}
}

// TestAcceptHeadMovedFails: the new commits' failed checks go to the lead, unmerged.
func TestAcceptHeadMovedFails(t *testing.T) {
	c := newAcceptCase(t, "manual", "running")
	lead, _ := expectOpen(t, c.w, c.n, "lead-1")
	c.checks("success")
	c.once(isMerge("o/r"), func() { c.push("o/r", "sha-b", verify("failure")) })
	c.update(t, map[string]any{"status": "review"})
	c.accept(t)
	lead.expectSend("[Thread #1 · CI 失败]")
	if v := c.view(t); v.Status != "running" || c.mergedHead("o/r") != "" {
		t.Fatalf("%s merged %q", v.Status, c.mergedHead("o/r"))
	}
}

// longAgo backdates a time column of every pull request past the wait for its checks.
func (c *acceptCase) longAgo(t *testing.T, column string) {
	t.Helper()
	if _, err := store.Exec(c.w.ctx, c.w.e.Core.Pool, `UPDATE at_thread_repos SET `+column+` = now() - interval '1 hour' WHERE thread_id = $1`, c.thread.ID); err != nil {
		t.Fatal(err)
	}
}

func (c *acceptCase) headSeen(t *testing.T, repo string) (string, time.Time) {
	t.Helper()
	tr, err := core.ThreadRepoOf(c.w.ctx, c.w.e.Core.Pool, c.thread.ID, repo)
	if err != nil || tr.PRHeadSHA == nil || tr.PRHeadSeenAt == nil {
		t.Fatalf("head not recorded: %+v %v", tr, err)
	}
	return *tr.PRHeadSHA, *tr.PRHeadSeenAt
}

// TestMergePRNewHeadWaitsForChecks: a commit without checks yet passes only appear_timeout_s after it was
// first seen, however long ago the PR was opened; reading it again does not start the wait over.
func TestMergePRNewHeadWaitsForChecks(t *testing.T) {
	c, lead := newMergeCase(t)
	c.secondPR(t) // its checks pass
	refused := func(when string) {
		t.Helper()
		if res := lead.call("merge_pr", map[string]any{}); res.Ok || !strings.Contains(text(res), "仍在运行") || c.mergesSent() != 0 {
			t.Fatalf("%s: ok %v %q merges %d", when, res.Ok, text(res), c.mergesSent())
		}
	}
	c.longAgo(t, "pr_opened_at")
	c.push("o/r", "sha-a")
	refused("first seen now")
	c.longAgo(t, "pr_head_seen_at")
	c.push("o/r", "sha-b")
	refused("pushed after the PR waited long enough")
	_, seen := c.headSeen(t, "o/r")
	refused("read again")
	if sha, again := c.headSeen(t, "o/r"); sha != "sha-b" || !again.Equal(seen) {
		t.Fatalf("%s seen %v, was %v", sha, again, seen)
	}
	c.longAgo(t, "pr_head_seen_at")
	lead.mustCall("merge_pr", map[string]any{})
	if got := c.mergedHead("o/r"); got != "sha-b" {
		t.Fatalf("merged %q", got)
	}
}

// TestAcceptNewHeadWaitsForChecks: the same for a merge the user accepted: it waits and then goes on.
func TestAcceptNewHeadWaitsForChecks(t *testing.T) {
	c := newAcceptCase(t, "manual", "running")
	c.secondPR(t)
	c.longAgo(t, "pr_opened_at")
	c.push("o/web", "sha-b")
	c.update(t, map[string]any{"status": "review"})
	c.accept(t)
	if v := c.stays(t, "review", time.Second); v.PRState != "accepting" || c.mergesSent() != 0 {
		t.Fatalf("%q merges %d", v.PRState, c.mergesSent())
	}
	c.longAgo(t, "pr_head_seen_at")
	c.waitFor(t, "done", func(v core.ThreadView) bool { return v.Status == "done" })
}

// TestHeadSeenByWebhook: a push GitHub reports starts the wait for its checks without a check read (a
// thread waiting for the user has none).
func TestHeadSeenByWebhook(t *testing.T) {
	c := newAcceptCase(t, "manual", "review")
	payload, _ := json.Marshal(map[string]any{"action": "synchronize", "pull_request": map[string]any{
		"html_url": prURL("o/r", c.pr), "head": map[string]string{"sha": "sha-b"}}})
	if err := c.w.e.Delivery.GitHubEvent(c.w.ctx, "pull_request", payload); err != nil {
		t.Fatal(err)
	}
	if sha, seen := c.headSeen(t, "o/r"); sha != "sha-b" || time.Since(seen) > time.Minute {
		t.Fatalf("%s %v", sha, seen)
	}
	if v := c.view(t); v.Status != "review" || v.PRState != "open" {
		t.Fatalf("%s %q", v.Status, v.PRState)
	}
}
