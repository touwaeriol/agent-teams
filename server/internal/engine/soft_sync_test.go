package engine_test

import (
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

var mergeFeatures = append([]string{"git_sync_merge"}, reviewFeatures...)

// softDownstream: t1 (dev-1, reviewedSHA on thread/1/dev-1) is in review; the lead assigns t3 to
// dev-2 with a soft dependency on it, so dev-2 claims it at once.
func softDownstream(t *testing.T, features []string) *reviewWorld {
	t.Helper()
	rw := newReviewWorld(t, features, nil)
	rw.lead.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "接登录接口", "main": "页面", "depends_on": []string{"t1"}})
	return rw
}

// memberSync waits for dev-2's pre-task sync.
func (rw *reviewWorld) memberSync(t *testing.T) protocol.GitPrepare {
	t.Helper()
	ctx, cancel := rw.w.waitCtx()
	defer cancel()
	f, err := rw.n.Wait(ctx, protocol.TypeGitPrepare, func(f nodetest.Frame) bool {
		b := string(f.Body)
		return strings.Contains(b, `"sync"`) && strings.Contains(b, "dev-2")
	})
	if err != nil {
		t.Fatalf("no sync before dev-2's brief: %v", err)
	}
	var p protocol.GitPrepare
	_ = f.Decode(&p)
	return p
}

// TestSoftUpstreamMergedBeforeBrief (p9 §2): a daemon with git_sync_merge gets the submitted
// upstream's commit to merge with the claim's sync, also on the member's first task in the
// thread; the brief reports what the sync did with it, and gives the manual commands when it did
// not merge it (commit not fetched yet, job failed).
func TestSoftUpstreamMergedBeforeBrief(t *testing.T) {
	failed := func(p protocol.GitPrepare) protocol.GitResult {
		code, msg := protocol.GitResultErrorCodeDirtyConflict, "cannot merge"
		return protocol.GitResult{JobID: p.JobID, Ok: false, ErrorCode: &code, Error: &msg}
	}
	created := func(action protocol.GitMergedUpstreamAction, conflicts ...string) func(protocol.GitPrepare) protocol.GitResult {
		return func(p protocol.GitPrepare) protocol.GitResult {
			head := otherSHA
			return protocol.GitResult{JobID: p.JobID, Ok: true, HeadSHA: &head,
				MergedUpstreams: []protocol.GitMergedUpstream{{SHA: reviewedSHA, Action: action, Conflicts: conflicts}}}
		}
	}
	manual := "还没并入你的分支：开工前先 git fetch，再 git merge " + reviewedSHA + "（在 origin/thread/1/dev-1 上）"
	cases := []struct {
		name   string
		result func(protocol.GitPrepare) protocol.GitResult
		want   string
	}{
		{"merged", created(protocol.GitMergedUpstreamActionMerged), "o/r：提交 11111111，已并入你的分支"},
		{"conflict", created(protocol.GitMergedUpstreamActionConflict, "api.go"), "合进你的分支时冲突，已中止：api.go。先 git fetch，再 git merge " + reviewedSHA},
		{"absent", created(protocol.GitMergedUpstreamActionAbsent), manual},
		{"job failed", failed, manual},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rw := softDownstream(t, mergeFeatures)
			p := rw.memberSync(t)
			if p.Sync.Mode != protocol.GitPrepareSyncModeMember || len(p.Sync.Merge) != 1 ||
				p.Sync.Merge[0] != (protocol.GitMergeUpstream{Ref: "thread/1/dev-1", SHA: reviewedSHA}) {
				t.Fatalf("member sync %+v", p.Sync)
			}
			ctx, cancel := rw.w.waitCtx()
			defer cancel()
			if _, err := rw.n.Send(ctx, protocol.TypeGitResult, c.result(p)); err != nil {
				t.Fatal(err)
			}
			_, open := expectOpen(t, rw.w, rw.n, "dev-2")
			brief := open.FirstMessage.Text
			for _, want := range []string{"t1（dev-1）", "状态：审查中，还没合进讨论串分支（分支 thread/1/dev-1）", c.want} {
				if !strings.Contains(brief, want) {
					t.Errorf("brief misses %q:\n%s", want, brief)
				}
			}
			if errs := rw.n.Errors(); len(errs) > 0 {
				t.Fatalf("protocol errors: %+v", errs)
			}
		})
	}
}

// TestSoftUpstreamWithoutMergeFeature: an older daemon (no git_sync_merge) is never sent merge
// items; the brief tells the member how to merge the upstream's commit by hand.
func TestSoftUpstreamWithoutMergeFeature(t *testing.T) {
	rw := softDownstream(t, reviewFeatures)
	_, open := expectOpen(t, rw.w, rw.n, "dev-2")
	if strings.Contains(open.FirstMessage.Text, "已并入你的分支") ||
		!strings.Contains(open.FirstMessage.Text, "o/r：提交 11111111，还没并入你的分支：开工前先 git fetch，再 git merge "+reviewedSHA) {
		t.Fatalf("brief without merge feature:\n%s", open.FirstMessage.Text)
	}
	noMergeItems(t, rw.n)
}

// noMergeItems drains the git.prepare frames sent so far and fails on any with merge items.
func noMergeItems(t *testing.T, n *nodetest.Node) {
	t.Helper()
	for {
		f, ok := takeNow(n, protocol.TypeGitPrepare)
		if !ok {
			return
		}
		if strings.Contains(string(f.Body), `"merge"`) {
			t.Fatalf("unexpected merge items: %s", f.Body)
		}
	}
}

// TestSoftUpstreamWithoutCommit: an upstream that went to the merge queue without complete_task
// (enqueue_merge on a running task) has no recorded commit: nothing is merged and the brief falls
// back to its branch head.
func TestSoftUpstreamWithoutCommit(t *testing.T) {
	rw := newReviewWorld(t, mergeFeatures, nil)
	rw.sql(t, `UPDATE at_tasks SET pushed = '{}', head_sha = '' WHERE thread_id = $1 AND id = 't1'`, rw.thread.ID)
	rw.lead.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "接登录接口", "main": "页面", "depends_on": []string{"t1"}})
	_, open := expectOpen(t, rw.w, rw.n, "dev-2")
	if !strings.Contains(open.FirstMessage.Text, "平台没有记录它的提交：开工前先 git fetch，再 git merge origin/thread/1/dev-1") {
		t.Fatalf("brief for an upstream without a commit:\n%s", open.FirstMessage.Text)
	}
	noMergeItems(t, rw.n)
}
