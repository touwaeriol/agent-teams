package delivery

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/github"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

func TestIsPermanentMergeErr(t *testing.T) {
	gh := func(status int, msg string) error {
		return fmt.Errorf("wrap: %w", &github.Error{Status: status, Message: msg})
	}
	if isPermanentMergeErr(gh(503, "unavailable")) || isPermanentMergeErr(gh(502, "bad gateway")) ||
		isPermanentMergeErr(gh(429, "rate limit")) || isPermanentMergeErr(errors.New("dial tcp: timeout")) {
		t.Fatal("5xx, 429 and raw network/DB errors must retry")
	}
	if !isPermanentMergeErr(gh(404, "not found")) || !isPermanentMergeErr(gh(401, "bad cred")) ||
		!isPermanentMergeErr(ErrBaseUnknown) || !isPermanentMergeErr(orchestrator.ErrUnknownRepo) {
		t.Fatal("4xx (non-rate-limit) and local repo config errors must be permanent")
	}
}

func TestRetryBackoffGrowsWithAttempts(t *testing.T) {
	e := &Engine{RetryBackoff: 2 * time.Minute}
	if d1, d2, d3 := e.retryBackoff(1), e.retryBackoff(2), e.retryBackoff(3); d1 != 2*time.Minute || d2 != 4*time.Minute || d3 != 6*time.Minute {
		t.Fatalf("backoff = %v, %v, %v", d1, d2, d3)
	}
}

func TestEffectiveCIRulesFallbackTimeout(t *testing.T) {
	e := &Engine{CITimeout: 45 * time.Minute}
	var d core.Delivery
	d.CI.Mode = "checks"
	d.CI.TimeoutS = 0
	if got := e.effectiveCIRules(d); got.Timeout != 45*time.Minute {
		t.Fatalf("fallback CI timeout = %v, want 45m", got.Timeout)
	}
	d.CI.TimeoutS = 120
	if got := e.effectiveCIRules(d); got.Timeout != 2*time.Minute {
		t.Fatalf("explicit CI timeout = %v, want 2m", got.Timeout)
	}
}

func TestStuckStepUsesSavedErrorAndState(t *testing.T) {
	e := &Engine{}
	th := core.Thread{ID: "th1", Branch: "thread/1-demo"}
	if got := e.stuckStep(context.Background(), th, core.MergeEntry{Status: "merging", Error: "试合并失败：503"}); got != "试合并失败：503" {
		t.Fatalf("saved error ignored: %q", got)
	}
	if got := e.stuckStep(context.Background(), th, core.MergeEntry{Status: "ci_running", TrialBranch: "mq/1/mq_1"}); got == "" {
		t.Fatal("empty ci_running stuck step")
	}
	if got := e.stuckStep(context.Background(), th, core.MergeEntry{Status: "queued"}); got == "" {
		t.Fatal("empty queued stuck step")
	}
}

func TestExplainNothingToPR(t *testing.T) {
	errMerging := explainNothingToPR([]core.Task{
		{ID: "t1", Status: "done"},
		{ID: "t2", Status: "merging"},
	})
	if !errors.Is(errMerging, ErrNothingToPR) || !strings.Contains(errMerging.Error(), "t2") ||
		!strings.Contains(errMerging.Error(), "正在合并队列中") {
		t.Fatalf("merging reason = %v", errMerging)
	}

	errReady := explainNothingToPR([]core.Task{
		{ID: "t1", Status: "done"},
		{ID: "t2", Status: "review", Pushed: map[string]string{"o/r": "sha-1"}},
	})
	if !errors.Is(errReady, ErrNothingToPR) || !strings.Contains(errReady.Error(), "t2") ||
		!strings.Contains(errReady.Error(), "已提交但还没有调用 enqueue_merge") {
		t.Fatalf("ready-to-merge reason = %v", errReady)
	}

	errBlockedUnpushed := explainNothingToPR([]core.Task{
		{ID: "t1", Status: "done"},
		{ID: "t2", Status: "blocked"},
	})
	if !errors.Is(errBlockedUnpushed, ErrNothingToPR) || !strings.Contains(errBlockedUnpushed.Error(), "t2") ||
		!strings.Contains(errBlockedUnpushed.Error(), "可直接 enqueue_merge 或重派") {
		t.Fatalf("blocked-without-push reason = %v", errBlockedUnpushed)
	}

	errInReview := explainNothingToPR([]core.Task{
		{ID: "t2", Status: "review", Pushed: map[string]string{"o/r": "sha-1"}},
		{ID: "t3", Kind: "review", Parent: "t2", Status: "running", CreatedBy: "platform"},
	})
	if !errors.Is(errInReview, ErrNothingToPR) || !strings.Contains(errInReview.Error(), "t2") ||
		strings.Contains(errInReview.Error(), "t3") || !strings.Contains(errInReview.Error(), "还在进行或审查中") {
		t.Fatalf("in-review reason = %v", errInReview)
	}

	errRunning := explainNothingToPR([]core.Task{{ID: "t4", Status: "running"}})
	if !errors.Is(errRunning, ErrNothingToPR) || !strings.Contains(errRunning.Error(), "t4") ||
		!strings.Contains(errRunning.Error(), "还在进行或审查中") {
		t.Fatalf("running reason = %v", errRunning)
	}

	errNoCommits := explainNothingToPR([]core.Task{
		{ID: "t1", Status: "done"},
		{ID: "t2", Status: "done"},
	})
	if !errors.Is(errNoCommits, ErrNothingToPR) || !strings.Contains(errNoCommits.Error(), "t1、t2") ||
		!strings.Contains(errNoCommits.Error(), "没有代码提交") || !strings.Contains(errNoCommits.Error(), "finish(summary)") {
		t.Fatalf("done-without-commits reason = %v", errNoCommits)
	}

	errEmpty := explainNothingToPR(nil)
	if !errors.Is(errEmpty, ErrNothingToPR) || !strings.Contains(errEmpty.Error(), "enqueue_merge") {
		t.Fatalf("empty tasks reason = %v", errEmpty)
	}
}
