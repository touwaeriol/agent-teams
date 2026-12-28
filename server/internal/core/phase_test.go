package core

import (
	"strings"
	"testing"
	"time"
)

// TestPhaseOf: the coordinator's state line for every case the page tells apart (web
// src/lib/phase.ts threadPhase), plus a merged thread waiting on its tasks or merge queue.
func TestPhaseOf(t *testing.T) {
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	now := time.Now()
	lead := func(state string) EmployeeBrief {
		return EmployeeBrief{Name: "lead-1", Tier: "lead", Status: &EmployeeStatusView{State: state, Since: now.Add(-WaitingGrace)}}
	}
	member := func(state string, elsewhere bool) EmployeeBrief {
		return EmployeeBrief{Name: "dev-1", Tier: "member", Status: &EmployeeStatusView{State: state}, BusyElsewhere: elsewhere}
	}
	replied := &LeadLast{Text: "做完了"}
	running := func(f func(v *ThreadView)) ThreadView {
		v := ThreadView{Status: "running", Delivery: ThreadDelivery{Value: "pr", Source: "none"}, Members: []EmployeeBrief{lead("idle")}, LeadLast: replied}
		f(&v)
		return v
	}
	cases := []struct {
		name   string
		v      ThreadView
		wantID string
		want   string
	}{
		{"archived", ThreadView{Status: "archived"}, "archived", "已归档"},
		{"reminded", running(func(v *ThreadView) { v.RemindedAt = &now }), "reminded", "等你处理：提醒时间到了，等用户处理"},
		{"done", ThreadView{Status: "done"}, "done", "已完成"},
		{"failed", ThreadView{Status: "failed", StatusSince: now}, "failed", "失败"},
		{"failed past the grace", ThreadView{Status: "failed", StatusSince: now.Add(-WaitingGrace)}, "failed", "失败：任务失败，统筹未在宽限期内处理"},
		{"manual acceptance", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "manual", Source: "none"}}, "acceptance", "待验收：等用户验收"},
		{"manual by a flow", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "manual", Source: "flow"}}, "acceptance", "待验收：等用户验收"},
		{"merge error", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "pr", Source: "none"}, MergeError: str("PR 上没有出现项目要求的 CI 检查，无法合并")}, "acceptance",
			"待验收：合并没有完成，等用户处理：PR 上没有出现项目要求的 CI 检查，无法合并"},
		{"asking", running(func(v *ThreadView) { v.Status = "waiting" }), "asking", "等你处理：有给用户的问题或审批卡片，等用户回答"},
		{"asking card", running(func(v *ThreadView) { v.Counts.Waiting, v.Counts.QuestionsOpen = 1, 1 }), "asking", "等你处理：有给用户的问题或审批卡片，等用户回答"},
		{"queued", ThreadView{Status: "queued", QueuePosition: num(2)}, "queued", "排队中：前面还有 2 个任务"},
		{"paused", ThreadView{Status: "paused", PauseReason: "rate_limit"}, "paused", "已暂停：Claude 使用限额用完，已暂停"},
		{"checks pr", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "pr", Source: "none"}}, "checks", "进行中：等 PR 检查通过（通过后组长收尾，PR 留给人合并）"},
		{"checks auto", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "auto", Source: "none"}}, "checks", "进行中：等 PR 检查通过，通过后由组长合并并收尾"},
		{"auto by a flow", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "auto", Source: "flow"}}, "checks",
			"进行中：等 PR 检查通过，通过后由组长合并并收尾"},
		{"pr by a flow", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "pr", Source: "flow"}}, "checks",
			"进行中：等 PR 检查通过（通过后组长收尾，PR 留给人合并）"},
		{"report delivery in review", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "report", Source: "flow"}}, "checks",
			"进行中：等组长写最终汇报并收尾"},
		{"checks tasks", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "pr", Source: "none"}, Counts: ThreadCounts{TasksOpen: 1}}, "checks",
			"进行中：等 PR 检查通过（通过后组长收尾，PR 留给人合并）；还有 1 个旧任务没结束，结束后才会收尾"},
		{"checks tasks and runs", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "pr", Source: "none"}, Counts: ThreadCounts{TasksOpen: 1, RunsOpen: 2}}, "checks",
			"进行中：等 PR 检查通过（通过后组长收尾，PR 留给人合并）；还有 1 个旧任务、2 个子代理没结束，结束后才会收尾"},
		{"review merged", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "pr", Source: "none"}, PRState: "merged"}, "checks", "进行中：PR 已合并，等收尾"},
		{"merged tasks", running(func(v *ThreadView) { v.PRState, v.Counts.TasksOpen = "merged", 1 }), "merged_waiting", "进行中：PR 已合并，等 1 个旧任务结束后收尾"},
		{"merged runs", running(func(v *ThreadView) { v.PRState, v.Counts.RunsOpen = "merged", 2 }), "merged_waiting", "进行中：PR 已合并，等 2 个子代理结束后收尾"},
		{"merged queue", running(func(v *ThreadView) { v.PRState, v.Counts.MergesOpen = "merged", 1 }), "merged_waiting", "进行中：PR 已合并，等合并队列清空后收尾"},
		{"merged both", running(func(v *ThreadView) { v.PRState, v.Counts.TasksOpen, v.Counts.MergesOpen = "merged", 2, 1 }), "merged_waiting", "进行中：PR 已合并，等 2 个旧任务结束、合并队列清空后收尾"},
		{"finishing", running(func(v *ThreadView) { v.PRState, v.FinishReadyAt = "merged", &now }), "finishing", "进行中：工作已完成，等组长写最终汇报并收尾"},
		{"to be merged by the lead", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "auto", Source: "flow"}, PRState: "open", FinishReadyAt: &now}, "finishing", "进行中：PR 可以合并了，等组长合并并收尾"},
		{"merged by the lead", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "auto", Source: "flow"}, PRState: "merged", FinishReadyAt: &now}, "finishing", "进行中：工作已完成，等组长写最终汇报并收尾"},
		{"finishing in review", ThreadView{Status: "review", Delivery: ThreadDelivery{Value: "pr", Source: "none"}, FinishReadyAt: &now}, "finishing", "进行中：工作已完成，等组长写最终汇报并收尾"},
		{"finishing lead down", running(func(v *ThreadView) { v.FinishReadyAt, v.Members = &now, []EmployeeBrief{lead("offline")} }), "lead_down", "等你处理：组长离线：节点不在线，节点上线后才能继续"},
		{"finishing with a card", running(func(v *ThreadView) { v.FinishReadyAt, v.Counts.Waiting, v.Counts.ApprovalsOpen = &now, 1, 1 }), "asking", "等你处理：有给用户的问题或审批卡片，等用户回答"},
		{"finishing not in a solo", running(func(v *ThreadView) { v.FinishReadyAt, v.Solo = &now, true }), "finished", "已完成：员工这一轮做完了，等用户确认是否解决"},
		{"merged ending", running(func(v *ThreadView) { v.PRState = "merged" }), "merged_waiting", "进行中：PR 已合并，等组长收尾"},
		{"working", running(func(v *ThreadView) { v.Members = append(v.Members, member("typing", false)) }), "working", "进行中：有人在干活（dev-1）"},
		{"lead working", running(func(v *ThreadView) { v.Members = []EmployeeBrief{lead("thinking")} }), "working", "进行中：有人在干活（lead-1）"},
		{"tasks", running(func(v *ThreadView) { v.Counts.TasksOpen = 3; v.Members = append(v.Members, member("typing", true)) }), "tasks",
			"进行中：等成员处理旧任务（3 个未完成）"},
		// Sub-agent runs (#123): the lead spawned and its turn ended — still going, not 等你处理.
		{"runs", running(func(v *ThreadView) { v.Counts.RunsOpen = 2 }), "runs", "进行中：等子代理完成（2 个在跑）"},
		// merge_branch waiting on CI and pending lead wake-ups (#132) keep the thread 进行中.
		{"merging", running(func(v *ThreadView) { v.Counts.MergesOpen = 1 }), "merging", "进行中：等 CI / 合并"},
		{"scheduled", running(func(v *ThreadView) { v.Counts.SchedulesOpen = 1 }), "scheduled", "进行中：组长在等定时唤醒"},
		{"card beats runs and schedules", running(func(v *ThreadView) {
			v.Counts.Waiting, v.Counts.QuestionsOpen, v.Counts.RunsOpen, v.Counts.SchedulesOpen, v.Counts.MergesOpen = 1, 1, 1, 1, 1
		}), "asking", "等你处理：有给用户的问题或审批卡片，等用户回答"},
		{"lead offline", running(func(v *ThreadView) { v.Members = []EmployeeBrief{lead("offline")} }), "lead_down", "等你处理：组长离线：节点不在线，节点上线后才能继续"},
		{"lead broken", running(func(v *ThreadView) { v.Members = []EmployeeBrief{lead("broken")} }), "lead_down", "等你处理：组长的会话出错了，需要用户看一下"},
		{"lead offline within the grace", running(func(v *ThreadView) {
			v.Members = []EmployeeBrief{lead("offline")}
			v.Members[0].Status.Since = now
		}), "lead_down", "进行中：组长离线：节点不在线，节点上线后才能继续"},
		{"lead without a runtime", running(func(v *ThreadView) {
			v.Members = []EmployeeBrief{lead("queued")}
			v.Members[0].Status.Substate, v.Members[0].Status.Bubble = "no_runtime", "没有已登录 Claude Code 的在线节点"
		}), "lead_down", "等你处理：组长排队中：没有已登录 Claude Code 的在线节点"},
		{"lead message", running(func(v *ThreadView) { v.Counts.Waiting, v.Counts.AIRequests = 1, 1 }), "asking", "等你处理：组长发来消息，等用户回复"},
		{"paused by the user", ThreadView{Status: "paused", PauseReason: "user"}, "paused", "已暂停：用户暂停了"},
		{"queued for a node", ThreadView{Status: "queued"}, "queued", "排队中：等节点空出来"},
		{"lead queued", running(func(v *ThreadView) { v.Members = []EmployeeBrief{lead("queued")} }), "lead_queued", "进行中：等组长上线（节点工位已满，排队中）"},
		{"lead waiting", running(func(v *ThreadView) { v.Members = []EmployeeBrief{lead("raising_hand")} }), "lead_waiting", "进行中：组长在等别人回复"},
		{"reading", running(func(v *ThreadView) { v.LeadLast = nil }), "reading", "进行中：组长正在阅读任务"},
		{"idle after lead spoke", running(func(*ThreadView) {}), "idle", "等组长收尾：组长这一轮做完了，等它收尾"},
		{"idle, plan done", running(func(v *ThreadView) { v.Counts.MainTotal, v.Counts.MainDone = 2, 2 }), "idle", "等组长收尾：组长这一轮做完了，等它收尾"},
		{"idle, plan open", running(func(v *ThreadView) { v.Counts.MainTotal, v.Counts.MainDone, v.StallNudgedAt = 3, 1, &now }), "lead_idle",
			"进行中：组长暂停了一下，平台会提醒它继续"},
		{"stalled after the reminder", running(func(v *ThreadView) { v.Counts.MainTotal, v.StalledAt = 3, &now }), "stalled",
			"等你处理：组长停下了，计划还没完成，需要你发条消息推一下"},
		{"stalled mark with a run going", running(func(v *ThreadView) { v.Counts.MainTotal, v.Counts.RunsOpen, v.StalledAt = 3, 1, &now }), "runs",
			"进行中：等子代理完成（1 个在跑）"},
		// A lead waiting in a background task (#155): its runtime wakes it, the platform stays out.
		{"bg tasks, plan open", running(func(v *ThreadView) { v.Counts.MainTotal, v.LeadBackgroundTasks = 3, 1 }), "bg_tasks",
			"进行中：组长在等后台命令，结束后会自动继续"},
		{"bg tasks beat the stalled mark", running(func(v *ThreadView) { v.Counts.MainTotal, v.StalledAt, v.LeadBackgroundTasks = 3, &now, 2 }), "bg_tasks",
			"进行中：组长在等后台命令，结束后会自动继续"},
		{"bg tasks before reading", running(func(v *ThreadView) { v.LeadLast, v.LeadBackgroundTasks = nil, 1 }), "bg_tasks",
			"进行中：组长在等后台命令，结束后会自动继续"},
		{"lead offline beats bg tasks", running(func(v *ThreadView) { v.Members, v.LeadBackgroundTasks = []EmployeeBrief{lead("offline")}, 1 }), "lead_down",
			"等你处理：组长离线：节点不在线，节点上线后才能继续"},
		// Sessions (#53): 已完成 when the employee is not in a turn and nothing waits for the user,
		// replied or not (the user stopped it); 已解决 once done; the rest as threads.
		{"session replied", running(func(v *ThreadView) { v.Solo = true }), "finished", "已完成：员工这一轮做完了，等用户确认是否解决"},
		{"session stopped, no reply", running(func(v *ThreadView) { v.Solo, v.LeadLast = true, nil }), "finished", "已完成：员工这一轮做完了，等用户确认是否解决"},
		{"session done", ThreadView{Status: "done", Solo: true}, "resolved", "已解决：用户确认问题已解决"},
		{"session card", running(func(v *ThreadView) { v.Solo, v.Counts.Waiting, v.Counts.QuestionsOpen = true, 1, 1 }), "asking", "等你处理：有给用户的问题或审批卡片，等用户回答"},
		{"session working", running(func(v *ThreadView) { v.Solo, v.Members = true, []EmployeeBrief{lead("thinking")} }), "working", "进行中：有人在干活（lead-1）"},
		{"session offline", running(func(v *ThreadView) { v.Solo, v.Members = true, []EmployeeBrief{lead("offline")} }), "lead_down", "等你处理：组长离线：节点不在线，节点上线后才能继续"},
	}
	golden := map[string]ThreadPhase{}
	for _, c := range cases {
		if stalls := c.wantID == "lead_idle" || c.wantID == "stalled"; PhaseOf(c.v).Stalls() != stalls {
			t.Errorf("%s: Stalls %v", c.name, !stalls)
		}
		got := PhaseOf(c.v)
		if got.ID != c.wantID || got.Text() != c.want {
			t.Errorf("%s: (%s) %q, want (%s) %q", c.name, got.ID, got.Text(), c.wantID, c.want)
		}
		// The page's words: translatable, and said to the user.
		if (got.NoteText == nil) != (got.Note == "") || got.NoteText != nil && got.NoteText.String() != got.Note || strings.Contains(got.Note, "用户") {
			t.Errorf("%s: note %q text %+v", c.name, got.Note, got.NoteText)
		}
		golden[c.name] = got
	}
	webGolden(t, "phases.json", golden)
}
