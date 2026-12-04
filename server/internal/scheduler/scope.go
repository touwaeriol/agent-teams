package scheduler

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// scopeNote tells a reviewer, when the branch under review carries commits of upstream tasks (soft
// dependencies, core.BranchUpstreams), which commits are the task's own: the range and files the
// platform computed (Task.ReviewScope, delivery.RecordScope), or the range in words while they are
// not there. A read-only reviewer cannot run git, so the note gives the result, not a command.
func scopeNote(ctx context.Context, tx *core.Tx, b *strings.Builder, gate core.Task) error {
	parent, err := core.TaskByID(ctx, tx, gate.ConversationID, gate.Parent)
	if err != nil {
		return ignoreMissing(err)
	}
	ups, err := core.BranchUpstreams(ctx, tx, parent.ConversationID, parent.ClaimedBy, parent.ID)
	if err != nil || len(ups) == 0 {
		return err
	}
	b.WriteString("\n审查范围：这个分支还带着下面这些上游任务的提交，它们由各自的审查关审查，不在本次审查范围：\n")
	for _, u := range ups {
		fmt.Fprintf(b, "- 上游 %s（%s，%s）%s\n", u.ID, u.ClaimedBy, u.Status, pushedShas(u.Task))
	}
	b.WriteString("本任务自己的改动：\n")
	for _, repo := range slices.Sorted(maps.Keys(parent.Pushed)) {
		fmt.Fprintf(b, "- %s：%s\n", orDefault(repo, "仓库"), ownScope(parent, repo))
	}
	return nil
}

// ownScope is one repository's line of scopeNote.
func ownScope(parent core.Task, repo string) string {
	s, ok := parent.ReviewScope[repo]
	head := parent.Pushed[repo]
	if ok && s.Head == head {
		line := fmt.Sprintf("%s..%s，改动的文件：%s", short(s.Base), short(s.Head), strings.Join(clipList(s.Files, 50), "、"))
		if s.Base != parent.Sync[repo].HeadSHA {
			line += "（返工轮：范围从第一轮的起点算，返工期间同步带入的文件可能也在列表里）"
		}
		return line
	}
	if base := cmp.Or(s.Base, parent.Sync[repo].HeadSHA); base != "" {
		return fmt.Sprintf("%s..%s（平台没能列出文件：只审开发者总结里说的改动，上游带入的文件不审）", short(base), short(head))
	}
	return fmt.Sprintf("截至 %s（平台没能列出文件：只审开发者总结里说的改动，上游带入的文件不审）", short(head))
}

// pushedShas names the commits a task pushed ("@sha", per repository when several).
func pushedShas(t core.Task) string {
	var out []string
	for _, repo := range slices.Sorted(maps.Keys(t.Pushed)) {
		if len(t.Pushed) == 1 {
			return "@" + short(t.Pushed[repo])
		}
		out = append(out, repo+"@"+short(t.Pushed[repo]))
	}
	return strings.Join(out, " ")
}
