package core

import (
	"cmp"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// ThreadPhase is a thread's state as the page shows it (web/src/lib/phase.ts threadPhase, the one
// place the panel, the open thread and the coordinator cards read): the coordinator's
// thread_status and @-references say the same. Label is the state's name, Note what it waits on, both
// in words for the user; NoteText is Note for the page to translate.
type ThreadPhase struct {
	ID    string `json:"id"`
	Group string `json:"group" enum:"waiting,active,paused,done,archived"`
	Label string `json:"label"`
	Note  string `json:"note"`

	NoteText *msg.Text `json:"note_text,omitempty" doc:"note as a translatable message (absent: no note)"`
}

// phaseGroups is the list group of each phase; a phase not named is active.
var phaseGroups = map[string]string{"archived": "archived", "done": "done", "failed": "done", "resolved": "done", "finished": "done",
	"paused": "paused", "reminded": "waiting", "acceptance": "waiting", "asking": "waiting", "lead_down": "waiting", "stalled": "waiting"}

// Text is "label：note" for an agent (the label alone when there is no note).
func (p ThreadPhase) Text() string {
	if p.NoteText == nil {
		return p.Label
	}
	note := *p.NoteText
	note.Key = cmp.Or(agentNotes[note.Key], note.Key)
	return p.Label + "：" + note.String()
}

// agentNotes are the notes that speak to the user as an agent reads them, to whom "you" is not the user.
var agentNotes = map[string]string{
	"提醒时间到了，等你处理":         "提醒时间到了，等用户处理",
	"你已确认问题解决":            "用户确认问题已解决",
	"合并没有完成，等你处理：{error}": "合并没有完成，等用户处理：{error}",
	"等你验收":                "等用户验收",
	"组长发来消息，等你回复":         "组长发来消息，等用户回复",
	"有问题或操作要你决定":          "有给用户的问题或审批卡片，等用户回答",
	"你暂停了它":               "用户暂停了",
	"员工这一轮做完了，等你确认是否解决":   "员工这一轮做完了，等用户确认是否解决",
	"组长的会话出错了，需要你看一下":     "组长的会话出错了，需要用户看一下",
}

// workingStates are the employee states in which someone is actively working (web live.ts WORKING).
var workingStates = map[string]bool{"typing": true, "reading": true, "running": true, "thinking": true, "claiming": true,
	"walking_to_board": true, "returning": true}

var reviewNotes = map[string]msg.Text{
	DeliverPR:     msg.T("等 PR 检查通过（通过后组长收尾，PR 留给人合并）"),
	DeliverAuto:   msg.T("等 PR 检查通过，通过后由组长合并并收尾"),
	DeliverManual: msg.T("等你验收"),
	DeliverReport: msg.T("等组长写最终汇报并收尾"),
}

var pauseNotes = map[string]msg.Text{"user": msg.T("你暂停了它"), "rate_limit": msg.T("Claude 使用限额用完，已暂停")}

// PhaseOf works out a thread's phase in threadPhase's order. A session's thread (Solo) is
// resolved (已解决) when done and finished (已完成) instead of reading / idle. A thread whose PRs
// are merged but that still waits for its tasks, sub-agent runs or merge queue says so; while
// running, open merges (merge_branch waiting on CI) and active lead wake-ups keep it 进行中; an
// idle lead with nothing open reads 等组长收尾 when the plan is done, 进行中 while the plan is open
// (the platform reminds it, stallTx) and 等你处理 once it stayed stalled after the reminder.
func PhaseOf(v ThreadView) ThreadPhase {
	ph := func(id, label string, note msg.Text) ThreadPhase {
		p := ThreadPhase{ID: id, Group: cmp.Or(phaseGroups[id], "active"), Label: label, Note: note.String()}
		if note.Key != "" {
			p.NoteText = &note
		}
		return p
	}
	none := msg.Text{}
	switch v.Status {
	case "archived":
		return ph("archived", "已归档", none)
	}
	if v.RemindedAt != nil {
		return ph("reminded", "等你处理", msg.T("提醒时间到了，等你处理"))
	}
	switch v.Status {
	case "done":
		if v.Solo {
			return ph("resolved", "已解决", msg.T("你已确认问题解决"))
		}
		return ph("done", "已完成", none)
	case "failed":
		if time.Since(v.StatusSince) >= WaitingGrace {
			p := ph("failed", "失败", msg.T("任务失败，统筹未在宽限期内处理"))
			p.Group = "waiting"
			return p
		}
		return ph("failed", "失败", none)
	}
	if v.Status == "review" && (v.Delivery.Value == DeliverManual || v.MergeError != nil) {
		if v.MergeError != nil {
			return ph("acceptance", "待验收", msg.T("合并没有完成，等你处理：{error}", "error", *v.MergeError))
		}
		return ph("acceptance", "待验收", msg.T("等你验收"))
	}
	lead := leadOf(v)
	downNote, downPastGrace := leadDownOf(lead)
	cards := v.Counts.QuestionsOpen + v.Counts.ApprovalsOpen
	hasAsk := v.Status == "waiting" || cards > 0 || v.Counts.AIRequests > 0
	if !hasAsk && !v.Solo && v.FinishReadyAt != nil && v.Active() {
		// Work done, the lead has to wrap up (only the lead, the user or the coordinator end a
		// thread, #103) — unless the lead has been down past WaitingGrace, then the user has to look.
		if downPastGrace {
			return ph("lead_down", "等你处理", downNote)
		}
		if v.Delivery.Value == DeliverAuto && v.PRState == "open" {
			return ph("finishing", "进行中", msg.T("PR 可以合并了，等组长合并并收尾"))
		}
		return ph("finishing", "进行中", msg.T("工作已完成，等组长写最终汇报并收尾"))
	}
	if hasAsk {
		if cards == 0 && v.Counts.AIRequests > 0 && v.Status != "waiting" {
			return ph("asking", "等你处理", msg.T("组长发来消息，等你回复"))
		}
		return ph("asking", "等你处理", msg.T("有问题或操作要你决定"))
	}
	switch v.Status {
	case "queued":
		if v.QueuePosition != nil && *v.QueuePosition > 0 {
			return ph("queued", "排队中", msg.T("前面还有 {n} 个任务", "n", *v.QueuePosition))
		}
		return ph("queued", "排队中", msg.T("等节点空出来"))
	case "paused":
		note, ok := pauseNotes[v.PauseReason]
		if !ok && v.PauseReason != "" {
			note = msg.Text{Key: v.PauseReason}
		}
		return ph("paused", "已暂停", note)
	case "review":
		note := reviewNotes[v.Delivery.Value]
		if v.PRState == "merged" {
			note = msg.T("PR 已合并，等收尾")
		}
		if w, open := openWork(v.Counts); open {
			note = msg.T("{note}；还有 {work}没结束，结束后才会收尾", "note", note, "work", w)
		}
		return ph("checks", "进行中", note)
	}
	if v.PRState == "merged" {
		w, open := openWork(v.Counts)
		switch {
		case open && v.Counts.MergesOpen > 0:
			return ph("merged_waiting", "进行中", msg.T("PR 已合并，等 {work}结束、合并队列清空后收尾", "work", w))
		case open:
			return ph("merged_waiting", "进行中", msg.T("PR 已合并，等 {work}结束后收尾", "work", w))
		case v.Counts.MergesOpen > 0:
			return ph("merged_waiting", "进行中", msg.T("PR 已合并，等合并队列清空后收尾"))
		}
		return ph("merged_waiting", "进行中", msg.T("PR 已合并，等组长收尾"))
	}
	for _, m := range v.Members {
		if !m.BusyElsewhere && m.Status != nil && workingStates[m.Status.State] {
			return ph("working", "进行中", msg.T("有人在干活（{name}）", "name", m.Name))
		}
	}
	if v.Counts.TasksOpen > 0 {
		return ph("tasks", "进行中", msg.T("等成员处理旧任务（{n} 个未完成）", "n", v.Counts.TasksOpen))
	}
	if v.Counts.RunsOpen > 0 {
		return ph("runs", "进行中", msg.T("等子代理完成（{n} 个在跑）", "n", v.Counts.RunsOpen))
	}
	if v.Counts.MergesOpen > 0 {
		return ph("merging", "进行中", msg.T("等 CI / 合并"))
	}
	if v.Counts.SchedulesOpen > 0 {
		return ph("scheduled", "进行中", msg.T("组长在等定时唤醒"))
	}
	stalled := !v.Solo && v.LeadBackgroundTasks == 0 && v.LeadLast != nil && v.Counts.PlanOpen() && v.StalledAt != nil
	if downPastGrace {
		return ph("lead_down", "等你处理", downNote)
	}
	if downNote.Key != "" && !stalled {
		p := ph("lead_down", "进行中", downNote)
		p.Group = "active"
		return p
	}
	if lead != nil && lead.Status != nil {
		switch lead.Status.State {
		case "queued":
			return ph("lead_queued", "进行中", msg.T("等组长上线（节点工位已满，排队中）"))
		case "waiting", "raising_hand":
			return ph("lead_waiting", "进行中", msg.T("组长在等别人回复"))
		}
	}
	if v.Solo {
		// A session's employee is not in a turn and nothing waits for the user's answer: the round
		// is over (replied, stopped by the user, or ended without a reply) — 已完成, the user
		// confirms it solved or goes on (web phase.ts, store sessionStatusCol).
		return ph("finished", "已完成", msg.T("员工这一轮做完了，等你确认是否解决"))
	}
	if v.LeadBackgroundTasks > 0 {
		// The runtime wakes the lead itself when its background task ends: nothing to remind.
		return ph("bg_tasks", "进行中", msg.T("组长在等后台命令，结束后会自动继续"))
	}
	if v.LeadLast == nil {
		return ph("reading", "进行中", msg.T("组长正在阅读任务"))
	}
	switch {
	case !v.Counts.PlanOpen():
		return ph("idle", "等组长收尾", msg.T("组长这一轮做完了，等它收尾"))
	case v.StalledAt != nil:
		return ph("stalled", "等你处理", msg.T("组长停下了，计划还没完成，需要你发条消息推一下"))
	}
	return ph("lead_idle", "进行中", msg.T("组长暂停了一下，平台会提醒它继续"))
}

// Stalls reports the phase of a thread whose lead stopped with the plan open and nothing that
// would wake it (lead_idle, or stalled once the coordinator was told): the platform reminds the
// lead (delivery stallTx).
func (p ThreadPhase) Stalls() bool { return p.ID == "lead_idle" || p.ID == "stalled" }

// PlanOpen reports main tasks not done yet.
func (c ThreadCounts) PlanOpen() bool { return c.MainDone < c.MainTotal }

// openWork names the work still open that holds the thread's end, small tasks and sub-agent runs
// (false when none).
func openWork(c ThreadCounts) (msg.Text, bool) {
	switch {
	case c.TasksOpen > 0 && c.RunsOpen > 0:
		return msg.T("{tasks} 个旧任务、{runs} 个子代理", "tasks", c.TasksOpen, "runs", c.RunsOpen), true
	case c.TasksOpen > 0:
		return msg.T("{n} 个旧任务", "n", c.TasksOpen), true
	case c.RunsOpen > 0:
		return msg.T("{n} 个子代理", "n", c.RunsOpen), true
	}
	return msg.Text{}, false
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

// leadDownText says why a lead in state/substate cannot move until the user looks; no key when it can.
func leadDownText(state, substate, bubble string) msg.Text {
	switch state {
	case "offline":
		return msg.T("组长离线：节点不在线，节点上线后才能继续")
	case "broken":
		return msg.T("组长的会话出错了，需要你看一下")
	case "queued":
		if substate == "no_runtime" {
			return msg.T("组长排队中：{reason}", "reason", msg.Text{Key: bubble})
		}
	}
	return msg.Text{}
}

// leadDownOf returns why the lead is down and whether it has been down for at least WaitingGrace.
func leadDownOf(lead *EmployeeBrief) (msg.Text, bool) {
	if lead == nil || lead.Status == nil {
		return msg.Text{}, false
	}
	note := leadDownText(lead.Status.State, lead.Status.Substate, lead.Status.Bubble)
	return note, note.Key != "" && time.Since(lead.Status.Since) >= WaitingGrace
}
