package core

import (
	"cmp"
	"fmt"
	"strings"
	"time"
)

// ThreadPhase is a thread's state as the page shows it (web/src/lib/phase.ts threadPhase, the one
// place the panel, the open thread and the coordinator cards read): the coordinator's
// thread_status and @-references say the same. Label is the state's name, Note what it waits on.
type ThreadPhase struct {
	ID    string `json:"id"`
	Group string `json:"group" enum:"waiting,active,paused,done,archived"`
	Label string `json:"label"`
	Note  string `json:"note"`
}

// phaseGroups is the list group of each phase; a phase not named is active.
var phaseGroups = map[string]string{"archived": "archived", "done": "done", "failed": "done", "resolved": "done", "finished": "done",
	"paused": "paused", "reminded": "waiting", "acceptance": "waiting", "asking": "waiting", "lead_down": "waiting", "stalled": "waiting"}

// Text is "label：note" (the label alone when there is no note).
func (p ThreadPhase) Text() string {
	if p.Note == "" {
		return p.Label
	}
	return p.Label + "：" + p.Note
}

// workingStates are the employee states in which someone is actively working (web live.ts WORKING).
var workingStates = map[string]bool{"typing": true, "reading": true, "running": true, "thinking": true, "claiming": true,
	"walking_to_board": true, "returning": true}

var reviewNotes = map[string]string{
	DeliverPR:     "等 PR 检查通过（通过后组长收尾，PR 留给人合并）",
	DeliverAuto:   "等 PR 检查通过，通过后平台自动合并",
	DeliverManual: "等用户验收",
	DeliverReport: "等组长写最终汇报并收尾",
}

// viewDelivery is how v is delivered: v.Delivery.Value when filled (ThreadViewsOf), else worked
// out from v.Flows and v.MergePolicy (for ThreadView literals in tests).
func viewDelivery(v ThreadView) string {
	if v.Delivery.Value != "" {
		return v.Delivery.Value
	}
	if len(v.Flows) == 0 && v.MergePolicy == "" {
		return ""
	}
	return DeliveryOfThread(Thread{Flows: v.Flows, PRNumber: v.PRNumber}, v.MergePolicy).Value
}

var pauseNotes = map[string]string{"user": "用户暂停了", "rate_limit": "Claude 使用限额用完，已暂停"}

// PhaseOf works out a thread's phase in threadPhase's order. A session's thread (Solo) is
// resolved (已解决) when done and finished (已完成) instead of reading / idle. A thread whose PRs
// are merged but that still waits for its tasks, sub-agent runs or merge queue says so; while
// running, open merges (merge_branch waiting on CI) and active lead wake-ups keep it 进行中; an
// idle lead with nothing open reads 等组长收尾 when the plan is done, 进行中 while the plan is open
// (the platform reminds it, stallTx) and 等你处理 once it stayed stalled after the reminder.
func PhaseOf(v ThreadView) ThreadPhase {
	ph := func(id, label, note string) ThreadPhase {
		return ThreadPhase{ID: id, Group: cmp.Or(phaseGroups[id], "active"), Label: label, Note: note}
	}
	switch v.Status {
	case "archived":
		return ph("archived", "已归档", "")
	}
	if v.RemindedAt != nil {
		return ph("reminded", "等你处理", "提醒时间到了，等用户处理")
	}
	switch v.Status {
	case "done":
		if v.Solo {
			return ph("resolved", "已解决", "用户确认问题已解决")
		}
		return ph("done", "已完成", "")
	case "failed":
		if !v.StatusSince.IsZero() && time.Since(v.StatusSince) >= WaitingGrace {
			return ThreadPhase{ID: "failed", Group: "waiting", Label: "失败", Note: "任务失败，统筹未在宽限期内处理"}
		}
		return ph("failed", "失败", "")
	}
	delivery := viewDelivery(v)
	if v.Status == "review" && (delivery == DeliverManual || v.MergeError != nil) {
		if v.MergeError != nil {
			return ph("acceptance", "待验收", "合并没有完成，等用户处理："+*v.MergeError)
		}
		return ph("acceptance", "待验收", "等用户验收")
	}
	lead := leadOf(v)
	downNote, downPastGrace := leadDownOf(lead)
	cards := v.Counts.QuestionsOpen + v.Counts.ApprovalsOpen
	inMemCard := cards == 0 && v.Counts.AIRequests == 0 && v.Counts.Waiting > 0 && !downPastGrace &&
		!(v.StalledAt != nil && v.Counts.PlanOpen())
	hasAsk := v.Status == "waiting" || cards > 0 || v.Counts.AIRequests > 0 || inMemCard
	if !hasAsk && !v.Solo && v.FinishReadyAt != nil && v.Active() {
		// Work done, the lead has to wrap up (only the lead, the user or the coordinator end a
		// thread, #103) — unless the lead has been down past WaitingGrace, then the user has to look.
		if downPastGrace {
			return ph("lead_down", "等你处理", downNote)
		}
		return ph("finishing", "进行中", "工作已完成，等组长写最终汇报并收尾")
	}
	if hasAsk {
		if cards == 0 && v.Counts.AIRequests > 0 && v.Status != "waiting" {
			return ph("asking", "等你处理", "组长发来消息，等用户回复")
		}
		return ph("asking", "等你处理", "有给用户的问题或审批卡片，等用户回答")
	}
	switch v.Status {
	case "queued":
		if v.QueuePosition != nil && *v.QueuePosition > 0 {
			return ph("queued", "排队中", fmt.Sprintf("前面还有 %d 个任务", *v.QueuePosition))
		}
		return ph("queued", "排队中", "等节点空出来")
	case "paused":
		note, ok := pauseNotes[v.PauseReason]
		if !ok && v.PauseReason != "" {
			note = v.PauseReason
		}
		return ph("paused", "已暂停", note)
	case "review":
		note, ok := reviewNotes[delivery]
		if !ok {
			note = reviewNotes[DeliverPR]
		}
		if v.PRState == "merged" {
			note = "PR 已合并，等收尾"
		}
		if w := openWork(v.Counts); w != "" {
			note += "；还有 " + w + "没结束，结束后才会收尾"
		}
		return ph("checks", "进行中", note)
	}
	if v.PRState == "merged" {
		w := openWork(v.Counts)
		switch {
		case w != "" && v.Counts.MergesOpen > 0:
			return ph("merged_waiting", "进行中", "PR 已合并，等 "+w+"结束、合并队列清空后收尾")
		case w != "":
			return ph("merged_waiting", "进行中", "PR 已合并，等 "+w+"结束后收尾")
		case v.Counts.MergesOpen > 0:
			return ph("merged_waiting", "进行中", "PR 已合并，等合并队列清空后收尾")
		}
		return ph("merged_waiting", "进行中", "PR 已合并，等组长收尾")
	}
	for _, m := range v.Members {
		if !m.BusyElsewhere && m.Status != nil && workingStates[m.Status.State] {
			return ph("working", "进行中", "有人在干活（"+m.Name+"）")
		}
	}
	if v.Counts.TasksOpen > 0 {
		return ph("tasks", "进行中", fmt.Sprintf("等成员处理旧任务（%d 个未完成）", v.Counts.TasksOpen))
	}
	if v.Counts.RunsOpen > 0 {
		return ph("runs", "进行中", fmt.Sprintf("等子代理完成（%d 个在跑）", v.Counts.RunsOpen))
	}
	if v.Counts.MergesOpen > 0 {
		return ph("merging", "进行中", "等 CI / 合并")
	}
	if v.Counts.SchedulesOpen > 0 {
		return ph("scheduled", "进行中", "组长在等定时唤醒")
	}
	stalled := !v.Solo && v.LeadBackgroundTasks == 0 && v.LeadLast != nil && v.Counts.PlanOpen() && v.StalledAt != nil
	if downPastGrace {
		return ph("lead_down", "等你处理", downNote)
	}
	if downNote != "" && !stalled {
		return ThreadPhase{ID: "lead_down", Group: "active", Label: "进行中", Note: downNote}
	}
	if lead != nil && lead.Status != nil {
		switch lead.Status.State {
		case "queued":
			return ph("lead_queued", "进行中", "等组长上线（节点工位已满，排队中）")
		case "waiting", "raising_hand":
			return ph("lead_waiting", "进行中", "组长在等别人回复")
		}
	}
	if v.Solo {
		// A session's employee is not in a turn and nothing waits for the user's answer: the round
		// is over (replied, stopped by the user, or ended without a reply) — 已完成, the user
		// confirms it solved or goes on (web phase.ts, store sessionStatusCol).
		return ph("finished", "已完成", "员工这一轮做完了，等用户确认是否解决")
	}
	if v.LeadBackgroundTasks > 0 {
		// The runtime wakes the lead itself when its background task ends: nothing to remind.
		return ph("bg_tasks", "进行中", "组长在等后台命令，结束后会自动继续")
	}
	if v.LeadLast == nil {
		return ph("reading", "进行中", "组长正在阅读任务")
	}
	switch {
	case !v.Counts.PlanOpen():
		return ph("idle", "等组长收尾", "组长这一轮做完了，等它收尾")
	case v.StalledAt != nil:
		return ph("stalled", "等你处理", "组长停下了，计划还没完成，需要你发条消息推一下")
	}
	return ph("lead_idle", "进行中", "组长暂停了一下，平台会提醒它继续")
}

// Stalls reports the phase of a thread whose lead stopped with the plan open and nothing that
// would wake it (lead_idle, or stalled once the coordinator was told): the platform reminds the
// lead (delivery stallTx).
func (p ThreadPhase) Stalls() bool { return p.ID == "lead_idle" || p.ID == "stalled" }

// PlanOpen reports main tasks not done yet.
func (c ThreadCounts) PlanOpen() bool { return c.MainDone < c.MainTotal }

// openWork names the work still open that holds the thread's end, small tasks and sub-agent runs
// ("" when none; web phase.ts openWork).
func openWork(c ThreadCounts) string {
	var parts []string
	if c.TasksOpen > 0 {
		parts = append(parts, fmt.Sprintf("%d 个旧任务", c.TasksOpen))
	}
	if c.RunsOpen > 0 {
		parts = append(parts, fmt.Sprintf("%d 个子代理", c.RunsOpen))
	}
	return strings.Join(parts, "、")
}

// Active reports a thread that is going (running, waiting or review).
func (v ThreadView) Active() bool {
	return v.Status == "running" || v.Status == "waiting" || v.Status == "review"
}

// leadOf is the thread's lead among its members (nil when it has none).
func leadOf(v ThreadView) *EmployeeBrief {
	for i, m := range v.Members {
		if m.Tier == "lead" {
			return &v.Members[i]
		}
	}
	return nil
}

// leadDownText says why a lead in state/substate cannot move until the user looks; "" when it can.
func leadDownText(state, substate, bubble string) string {
	switch state {
	case "offline":
		return "组长离线：节点不在线，节点上线后才能继续"
	case "broken":
		return "组长的会话出错了，需要用户看一下"
	case "queued":
		if substate == "no_runtime" {
			return "组长排队中：" + bubble
		}
	}
	return ""
}

// leadDownOf returns why the lead is down and whether it has been down for at least WaitingGrace
// (an unset Since in unit tests counts as past the grace period).
func leadDownOf(lead *EmployeeBrief) (string, bool) {
	if lead == nil || lead.Status == nil {
		return "", false
	}
	note := leadDownText(lead.Status.State, lead.Status.Substate, lead.Status.Bubble)
	if note == "" {
		return "", false
	}
	return note, lead.Status.Since.IsZero() || time.Since(lead.Status.Since) >= WaitingGrace
}
