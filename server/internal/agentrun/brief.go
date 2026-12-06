package agentrun

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// resumeNote is what a run gets after its turn was cut (node lost, crash, runtime error): no
// runtime goes on by itself after a resume (subagents.md §4.1). Its last sentence is for runtimes
// without message ids, which may get it twice.
const resumeNote = "（平台）你上一个回合被打断了，会话已经恢复。请逐步核实中断前每一步的实际效果（复合命令可能只执行了一半：先查哪些子步骤已经生效），" +
	"涉及推送、提交、建 PR、发消息、改共享文件的操作先核实现状再决定从哪一步接着做；已生效的步骤不要重做。如果这条消息你已经处理过，请忽略。"

// handoffNote heads a brief that reopens a run whose session could not be resumed.
const handoffNote = "（平台）这是一次重开：之前的会话无法恢复，下面是原指令。先检查分支和工作区里已经做了什么（git log、git status），从没做完的地方接着做，已完成的不要重做。\n\n"

// brief is the run's first message: the instruction, its structured inputs and the platform's
// notes (branch, how to hand in).
func (e *Engine) brief(ctx context.Context, q core.DB, run core.AgentRun) (orchestrator.Delivery, error) {
	var b strings.Builder
	if run.Attempts > 0 || run.SessionID != nil {
		b.WriteString(handoffNote)
	}
	if run.Title != "" {
		fmt.Fprintf(&b, "# %s\n\n", run.Title)
	}
	b.WriteString(run.Instruction)
	if err := e.writeInputs(ctx, q, &b, run); err != nil {
		return orchestrator.Delivery{}, err
	}
	b.WriteString("\n\n---\n（平台）")
	if run.Branch != "" {
		fmt.Fprintf(&b, "你是子代理 %s，分支 %s 已经建好并检出（基于 %s）；每完成一块就提交到这个分支并推送（push_branch），report_result 交付时平台也会替你推送（含未提交改动的保底提交）。", run.Handle, run.Branch, bases(run.Repos))
	} else {
		fmt.Fprintf(&b, "你是只读子代理 %s，工作区检出的是 %s，不要提交。", run.Handle, bases(run.Repos))
	}
	b.WriteString("只有调用 report_result 才会结束这个 run，回合结束本身不算交付。完成前跑相关的本地检查，然后调用 report_result（summary、checks）交付，交付后本回合结束即可。需要等待时用 schedule_create 设唤醒再结束回合，不要空等。")
	return orchestrator.Delivery{Text: b.String(), Kind: "task", Priority: "now", Attachments: run.Attachments}, nil
}

func (e *Engine) writeInputs(ctx context.Context, q core.DB, b *strings.Builder, run core.AgentRun) error {
	in := run.Inputs
	if len(in.Files) > 0 {
		fmt.Fprintf(b, "\n\n相关文件：%s", strings.Join(in.Files, "、"))
	}
	if len(in.Deliverables) > 0 {
		fmt.Fprintf(b, "\n\n相关交付物（用 read_deliverable 取）：%s", strings.Join(in.Deliverables, "、"))
	}
	for _, h := range in.FromAgents {
		src, err := core.AgentRunByHandle(ctx, q, run.UserID, run.ThreadID, h)
		if err != nil {
			return fmt.Errorf("%w: from_agents %s", ErrUnknownAgent, h)
		}
		fmt.Fprintf(b, "\n\n子代理 %s 的结果：%s", h, fromAgent(src))
	}
	return nil
}

// fromAgent sums up another run for a brief: its status, branch and summary.
func fromAgent(src core.AgentRun) string {
	var res protocol.AgentResult
	_ = json.Unmarshal(src.Result, &res)
	parts := []string{src.Status}
	if src.Branch != "" {
		parts = append(parts, "分支 "+src.Branch)
	}
	if s := deref(res.Summary); s != "" {
		parts = append(parts, clip(s, 2000))
	}
	return strings.Join(parts, " · ")
}

func bases(repos []core.RunRepo) string {
	out := make([]string, len(repos))
	for i, r := range repos {
		out[i] = r.Repo + "@" + r.Base
	}
	return strings.Join(out, "、")
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
