package delivery

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/github"
)

func TestTransientMergeErr(t *testing.T) {
	gh := func(status int, msg string) error {
		return fmt.Errorf("wrap: %w", &github.Error{Status: status, Message: msg})
	}
	if !transientMergeErr(gh(503, "unavailable")) || !transientMergeErr(gh(502, "bad gateway")) || !transientMergeErr(gh(429, "rate limit")) {
		t.Fatal("5xx and 429 must be transient")
	}
	if transientMergeErr(gh(404, "not found")) || transientMergeErr(gh(401, "bad cred")) || transientMergeErr(ErrBaseUnknown) {
		t.Fatal("4xx and local config errors must not be transient")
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
