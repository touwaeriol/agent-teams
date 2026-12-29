package delivery

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// MergeByLead merges the open pull requests of a thread delivered as auto for its lead (merge_pr)
// and says what came of it; an error says in words for the lead why it did not merge. It may be
// repeated: what is merged stays merged. The thread does not end: the lead calls finish.
func (e *Engine) MergeByLead(ctx context.Context, threadID string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, e.AcceptTimeout)
	defer cancel()
	t, err := core.ThreadByID(ctx, e.core.Pool, threadID)
	if err != nil {
		return "", err
	}
	if said, err := leadMergeSettled(t); err != nil || said != "" {
		return said, err
	}
	checks, err := e.prCheck(ctx, t)
	if err != nil {
		return "", errors.New(mergeErrorText("读取 PR 状态失败", err))
	}
	if checks.verdict != CIPass {
		return "", errors.New(checksText(checks) + "。" + core.CISays(t))
	}
	err = e.mergePRs(ctx, t, checks, "open")
	switch {
	case errors.Is(err, errStopped):
		return e.leadMergeStopped(ctx, t.ID)
	case errors.Is(err, errAsked):
		return "", errors.New("a question card opened meanwhile still waits for the user, whose answer may change the merge" + e.mergeProgress(ctx, t.ID) + ". Wait for the answer, act on it, then call merge_pr")
	case checkAgain(err):
		if err := e.checksNoLongerPass(ctx, t); err != nil { // reminds again once they pass
			e.log.Warn("merge_pr", "thread_id", t.ID, "err", err)
		}
		return "", errors.New("没有合并：" + err.Error() + "，要重新看检查" + e.mergeProgress(ctx, t.ID) + "。通过后平台会再提醒「可以合并」，也可以稍后再次调用 merge_pr，已合并的不会重复合并。")
	case err != nil:
		return "", errors.New(mergeErrorText("合并失败", err) + e.mergeProgress(ctx, t.ID) + "。解决后再次调用 merge_pr，已合并的不会重复合并。")
	}
	return leadMerged(t), nil
}

func leadMerged(t core.Thread) string { return mergedByLead + " " + core.CISays(t) }

const mergedByLead = "The PR is merged. The thread does not end by itself: wrap up now and call finish with your final report as the summary."

// leadMergeSettled answers merge_pr without calling GitHub: the merge is done or the user's
// acceptance does it, or (an error) it is not the lead's to do now. "" = go on and merge.
func leadMergeSettled(t core.Thread) (string, error) {
	switch {
	case deliveryOf(t) != core.DeliverAuto:
		return "", fmt.Errorf("merge_pr is not for this thread: it is delivered as %s. %s", core.DeliveredAs(t), core.DeliveryHow[deliveryOf(t)]+" "+core.CISays(t))
	case t.PRNumber == nil:
		return "", errors.New("the thread has no PR yet: call open_pr first")
	case t.PRState == "merged":
		return leadMerged(t), nil
	case t.PRState == "accepting":
		return "The user accepted the PR on the page: the platform is merging it, and that ends the thread. There is nothing for you to merge.", nil
	case t.PRState != "open":
		return "", fmt.Errorf("the PR is %s: nothing to merge", t.PRState)
	case t.Status != "review":
		return "", fmt.Errorf("the thread is %s, not in review (failed checks, a rejection or a reopen): when the PR is ready, call open_pr to resubmit it, then merge_pr once the checks pass", t.Status)
	}
	return "", nil
}

// leadMergeStopped answers a merge the thread's row lock stopped: the user accepted or rejected it,
// or its delivery became stricter meanwhile.
func (e *Engine) leadMergeStopped(ctx context.Context, threadID string) (string, error) {
	t, err := core.ThreadByID(ctx, e.core.Pool, threadID)
	if err != nil {
		return "", err
	}
	said, err := leadMergeSettled(t)
	if err != nil {
		return "", errors.New(err.Error() + e.mergeProgress(ctx, threadID))
	}
	if said == "" {
		return "", errors.New("the thread changed while it was being merged: call merge_pr again")
	}
	return said, nil
}

// mergeProgress names which pull requests of a thread with several are merged and which are not.
func (e *Engine) mergeProgress(ctx context.Context, threadID string) string {
	rows, err := core.ThreadRepos(ctx, e.core.Pool, threadID)
	if err != nil {
		return ""
	}
	merged, left := []string{}, []string{}
	for _, r := range rows {
		switch {
		case r.PRNumber == nil:
		case r.PRState == "merged":
			merged = append(merged, fmt.Sprintf("%s#%d", r.Repo, *r.PRNumber))
		default:
			left = append(left, fmt.Sprintf("%s#%d", r.Repo, *r.PRNumber))
		}
	}
	if len(merged) == 0 {
		return ""
	}
	return fmt.Sprintf("。已合并：%s；还没合并：%s", strings.Join(merged, "、"), strings.Join(left, "、"))
}
