package orchestrator

import (
	"fmt"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// TestBatchTextIsBounded: the summary of 200 threads lists 30 with their titles cut and counts the rest.
func TestBatchTextIsBounded(t *testing.T) {
	notes := make([]upNote, 200)
	for i := range notes {
		notes[i] = upNote{thread: core.Thread{No: i + 1, Title: strings.Repeat("长", 200)}, next: "done"}
	}
	merged := func(n upNote) string { return map[int]string{2: "（PR 已合并）"}[n.thread.No] }
	lines := strings.Split(batchText(fmt.Sprintf(batchActions["complete"].summary, len(notes)), notes, merged), "\n")
	title := strings.Repeat("长", batchTitle) + "…"
	if len(lines) != batchListed+2 || lines[0] != "[Threads · 200] 用户在页面上把 200 个任务标记为完成。" || lines[1] != "#1 · "+title+" · done" ||
		lines[2] != "#2 · "+title+" · done（PR 已合并）" || !strings.HasPrefix(lines[batchListed+1], "还有 170 个没有列出") {
		t.Fatalf("%d lines: %q", len(lines), lines)
	}
}
