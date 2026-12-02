package engine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

// meetingTeam is a project with one node (room for every session) and devs dev members.
func meetingTeam(t *testing.T, devs int) *team {
	t.Helper()
	w := newWorldWith(t, nil, func(e *engine.Engine) { e.Sched.Interval = 150 * time.Millisecond })
	tm := &team{w: w, b: w.signUp("meeting@example.com")}
	var node nodeCreated
	tm.b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	tm.token = node.Token
	var project struct{ ID string }
	tm.b.must(201, "POST", "/api/projects", map[string]any{"name": "p"}, &project)
	tm.projectID = project.ID
	tm.setRoleCount(t, "dev", devs)
	tm.n = w.connect(node.Token, nodetest.Options{MaxActive: 12})
	return tm
}

func (tm *team) meeting(t *testing.T, threadID, id string) core.Meeting {
	t.Helper()
	m, err := core.MeetingByID(tm.w.ctx, tm.w.e.Core.Pool, threadID, id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (tm *team) sweepMeetings(t *testing.T) {
	t.Helper()
	if _, err := tm.w.e.Tools.SweepMeetings(tm.w.ctx); err != nil {
		t.Fatal(err)
	}
}

func startMeetingCall(t *testing.T, lead *fakeAgent, args map[string]any) protocol.StartMeetingResult {
	t.Helper()
	args["main"] = "做"
	if args["topic"] == nil {
		args["topic"] = "两份实现的会审"
	}
	res := lead.mustCall("start_meeting", args)
	var out protocol.StartMeetingResult
	if err := json.Unmarshal(*res.Structured, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func endArgs(id string) map[string]any {
	return map[string]any{"meeting_id": id, "conclusion": "以 B 为底，采纳 A 的窗口实现", "synth": "merge", "base": "t2",
		"disputes":   []string{"dev-1 认为不该引入 Redis，未采纳"},
		"candidates": []map[string]any{{"ref": "t1", "label": "A", "pros": "简单", "cons": "慢", "score": 6}, {"ref": "t2", "label": "B", "score": 8}}}
}

// recordBody is the review record's Markdown.
func (tm *team) recordBody(t *testing.T, id string) string {
	t.Helper()
	files, err := tm.w.e.Core.Artifacts().LoadVersion(tm.w.ctx, tm.w.e.Core.Pool, id, 1)
	if err != nil || len(files) != 1 {
		t.Fatalf("record %s: %v %d files", id, err, len(files))
	}
	return string(files[0].Data)
}

// TestMeetingWaitsAndDrops (§10 test 4): a meeting called early waits for its reviews. One review
// done; the lead cancels candidate t1 but forgets its review t3, which blockDependents marks
// blocked: the meeting still becomes ready, drops t1 and t3 (and t3's reviewer), and calls the one
// attendee left to close it alone, with a meeting task named to it and no dependencies. A meeting
// task is completed by the meeting, not complete_task; the host's end_meeting publishes the record.
func TestMeetingWaitsAndDrops(t *testing.T) {
	tm := meetingTeam(t, 4)
	th, lead := tm.openThread(t, "Panel", nil)
	for _, a := range []map[string]any{
		{"assignee": "dev-1", "instruction": "candidate A"},
		{"assignee": "dev-2", "instruction": "candidate B"},
		{"assignee": "dev-3", "instruction": "review A", "kind": "review", "depends_on": []string{"t1"}},
		{"assignee": "dev-4", "instruction": "review B", "kind": "review", "depends_on": []string{"t2"}},
	} {
		a["main"] = "做"
		lead.mustCall("assign_task", a)
	}
	m := startMeetingCall(t, lead, map[string]any{"participants": []any{map[string]string{"task": "t3"}, map[string]string{"task": "t4"}},
		"wait_for": []string{"t3", "t4"}, "refs": []any{map[string]string{"task": "t1"}, map[string]string{"task": "t2"},
			map[string]string{"task": "t3"}, map[string]string{"task": "t4"}}, "writer": map[string]string{"task": "t3"}})
	if m.MeetingID != "m1" || m.State != "waiting" {
		t.Fatalf("start_meeting %+v", m)
	}
	// {"task"} must be waited for; the host must attend.
	for _, bad := range []map[string]any{
		{"participants": []any{map[string]string{"task": "t3"}, "dev-1"}},
		{"participants": []any{"dev-1", "dev-2"}, "host": "dev-3"},
		{"participants": []any{"dev-1", "nobody"}},
	} {
		bad["main"], bad["topic"] = "做", "x"
		if res := lead.call("start_meeting", bad); res.Ok {
			t.Fatalf("start_meeting %v accepted", bad)
		}
	}

	dev1, _ := startTask(t, tm, "dev-1", "candidate A")
	dev2, _ := startTask(t, tm, "dev-2", "candidate B")
	dev2.mustCall("complete_task", map[string]any{"task_id": "t2", "summary": "B done", "handoff": "无"})
	dev4, _ := startTask(t, tm, "dev-4", "review B")
	dev4.mustCall("complete_task", map[string]any{"task_id": "t4", "summary": "结论：通过\nB 很好"})
	if st := tm.meeting(t, th.ID, "m1").State; st != core.MeetingWaiting {
		t.Fatalf("meeting %s before t3 ended", st)
	}

	lead.mustCall("cancel_task", map[string]any{"task_id": "t1", "reason": "too late"})
	if got := tm.taskRow(t, th.ID, "t3").Status; got != "blocked" {
		t.Fatalf("t3 after t1 cancelled: %s", got)
	}
	note := lead.expectSend("[Meeting m1 · 就绪]")
	if !strings.Contains(note.Text, "参会：dev-4") || !strings.Contains(note.Text, "单人收尾") || !strings.Contains(note.Text, "t1") || !strings.Contains(note.Text, "t3") {
		t.Fatalf("ready note %s", note.Text)
	}
	mt := tm.meeting(t, th.ID, "m1")
	if mt.State != core.MeetingGathering || len(mt.Participants) != 1 || mt.Writer.Name != "dev-4" || mt.Host.Name != "dev-4" || len(mt.Refs) != 2 {
		t.Fatalf("ready meeting %+v", mt)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_tasks WHERE thread_id = ? AND kind = 'meeting'`, th.ID); n != 1 {
		t.Fatalf("%d meeting tasks, want 1", n)
	}
	seat := tm.taskRow(t, th.ID, mt.Participants[0].TaskID)
	if seat.Assignee != "dev-4" || len(seat.DependsOn) != 0 || seat.MeetingID != "m1" {
		t.Fatalf("meeting task %+v", seat)
	}

	brief := dev4.expectSend("会议 m1")
	if !strings.Contains(brief.Text, "单人收尾") || !strings.Contains(brief.Text, "候选 A · t2：") || strings.Contains(brief.Text, "complete_task(task_id") {
		t.Fatalf("meeting brief:\n%s", brief.Text)
	}
	dev4.expectSend("[Meeting m1 · 开会] 单人收尾")
	if st := tm.meeting(t, th.ID, "m1").State; st != core.MeetingOpen {
		t.Fatalf("solo meeting %s after its attendee came", st)
	}
	if res := dev4.call("complete_task", map[string]any{"task_id": seat.ID, "summary": "x"}); res.Ok {
		t.Fatal("complete_task on a meeting task accepted")
	}
	dev4.mustCall("end_meeting", endArgs("m1"))
	done := lead.expectSend("[Meeting m1 done]")
	if !strings.Contains(done.Text, "disputes 1") || !strings.Contains(done.Text, "base t2") {
		t.Fatalf("done note %s", done.Text)
	}
	mt = tm.meeting(t, th.ID, "m1")
	if mt.State != core.MeetingDone || mt.RecordID == "" || tm.taskRow(t, th.ID, seat.ID).Status != "done" {
		t.Fatalf("ended meeting %+v", mt)
	}
	if got := tm.taskRow(t, th.ID, seat.ID).Summary; !strings.HasPrefix(got, "以 B 为底") {
		t.Fatalf("host's meeting task summary %q", got)
	}
	record := tm.recordBody(t, mt.RecordID)
	for _, want := range []string{"单人收尾", "## 分歧点", "不该引入 Redis", "## 附录", "t1（cancelled）", "| A | t2 | dev-2", "| B | t1 | dev-1", "| 成员 | agent | 模型 |", "### B t1", "### A t2"} {
		if !strings.Contains(record, want) {
			t.Fatalf("record lacks %q:\n%s", want, record)
		}
	}
	_ = dev1
	// A done candidate cannot be cancelled (Cancel unchanged).
	if res := lead.call("cancel_task", map[string]any{"task_id": "t2"}); res.Ok {
		t.Fatal("cancelled a done task")
	}
}

// TestMeetingTalk (§10 tests 5–7): both attendees come, the meeting opens; messages go at once to
// the other attendee (not to the lead, who does not host); a member's message count is capped,
// the writer's is not; ended turns are no stalled task; only the host ends it, once everybody
// spoke; the meeting tasks are done and the record has the talk.
func TestMeetingTalk(t *testing.T) {
	tm := meetingTeam(t, 2)
	th, lead := tm.openThread(t, "Talk", nil)
	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-1", "dev-2"}, "max_turns": 1})
	dev1, _ := startTask(t, tm, "dev-1", "会议 m1")
	dev2, _ := startTask(t, tm, "dev-2", "会议 m1")
	lead.expectSend("[Meeting m1 · 开会]")
	dev1.expectSend("[Meeting m1 · 开会]")
	if mt := tm.meeting(t, th.ID, "m1"); mt.State != core.MeetingOpen || mt.Writer.Name != "dev-1" || mt.Host.Name != "dev-1" {
		t.Fatalf("open meeting %+v", mt)
	}

	if res := dev1.call("end_meeting", endArgs("m1")); res.Ok || !strings.Contains(text(res), "dev-2") {
		t.Fatalf("end before dev-2 spoke: %s", text(res))
	}
	dev2.mustCall("send_message", map[string]any{"to": "meeting", "text": "我支持 B"})
	got := dev1.expectSend("[Meeting m1 · dev-2]")
	if got.Priority != "next" || !strings.Contains(got.Text, "我支持 B") {
		t.Fatalf("fan-out %+v", got)
	}
	noSendWith(t, tm, "我支持 B")
	if res := dev2.call("send_message", map[string]any{"to": "meeting", "text": "再说一句"}); res.Ok || !strings.Contains(text(res), "1 messages") {
		t.Fatalf("second message over max_turns: ok=%v %s", res.Ok, text(res))
	}
	for range 3 {
		dev1.mustCall("send_message", map[string]any{"to": "meeting:m1", "text": "执笔人不限次数"})
		dev2.expectSend("执笔人不限次数")
	}
	for range 3 {
		endMemberTurn(dev2)
	}
	time.Sleep(300 * time.Millisecond)
	if seat := tm.taskRow(t, th.ID, "t2"); seat.Status != "running" || seat.Nudges != 0 {
		t.Fatalf("meeting task after ended turns %+v", seat)
	}
	if res := dev1.call("end_meeting", map[string]any{"meeting_id": "m1", "conclusion": "x", "synth": "merge"}); res.Ok || !strings.Contains(text(res), "disputes") {
		t.Fatalf("end_meeting without disputes: ok=%v %s", res.Ok, text(res))
	}
	if res := dev2.call("end_meeting", endArgs("m1")); res.Ok || !strings.Contains(text(res), "only the host") {
		t.Fatalf("non-host end_meeting: %s", text(res))
	}
	dev1.mustCall("end_meeting", endArgs("m1"))
	lead.expectSend("[Meeting m1 done]")
	dev2.expectSend("会议已结束")
	for _, id := range []string{"t1", "t2"} {
		if st := tm.taskRow(t, th.ID, id).Status; st != "done" {
			t.Fatalf("%s %s after the meeting", id, st)
		}
	}
	mt := tm.meeting(t, th.ID, "m1")
	if a, _ := mt.Attendee("dev-2"); a.Said != 1 {
		t.Fatalf("dev-2 said %d", a.Said)
	}
	if record := tm.recordBody(t, mt.RecordID); !strings.Contains(record, "我支持 B") || !strings.Contains(record, "正常结束") {
		t.Fatalf("record:\n%s", record)
	}
	var views []core.MeetingView
	tm.b.must(200, "GET", "/api/threads/"+th.ID+"/meetings", nil, &views)
	if len(views) != 1 || views[0].State != "done" || len(views[0].Participants) != 2 || views[0].RecordID != mt.RecordID {
		t.Fatalf("meetings API %+v", views)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND kind = 'meeting' AND meta->'meeting'->>'state' = 'done'`, th.ID); n != 1 {
		t.Fatalf("meeting card %d", n)
	}
}

// TestMeetingClock (§10 test 6): a five-minute silence reminds the writer and host once, five
// minutes before the deadline everybody is reminded once, past the deadline only the writer and
// host speak, and after the grace the meeting times out with a record and no landing task.
func TestMeetingClock(t *testing.T) {
	tm := meetingTeam(t, 2)
	th, lead := tm.openThread(t, "Clock", nil)
	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-1", "dev-2"}, "writer": "dev-1", "host": "dev-1", "lander": "dev"})
	dev1, _ := startTask(t, tm, "dev-1", "会议 m1")
	dev2, _ := startTask(t, tm, "dev-2", "会议 m1")
	dev1.expectSend("[Meeting m1 · 开会]")
	dev2.expectSend("[Meeting m1 · 开会]")

	tm.sql(t, `UPDATE at_meetings SET last_said_at = now() - interval '6 minutes' WHERE conversation_id = $1`, th.ID)
	tm.sweepMeetings(t)
	tm.sweepMeetings(t)
	dev1.expectSend("[Meeting m1 · 冷场]")
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND meta->>'meeting_note' LIKE 'm1:idle:%'`, th.ID); n != 1 {
		t.Fatalf("idle reminder sent %d times", n)
	}

	tm.sql(t, `UPDATE at_meetings SET deadline = now() + interval '4 minutes' WHERE conversation_id = $1`, th.ID)
	tm.sweepMeetings(t)
	tm.sweepMeetings(t)
	dev2.expectSend("还剩 5 分钟")
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND meta->>'meeting_note' = 'm1:warn'`, th.ID); n != 2 {
		t.Fatalf("five-minute reminder %d notes, want one per attendee", n)
	}

	tm.sql(t, `UPDATE at_meetings SET deadline = now() - interval '1 minute' WHERE conversation_id = $1`, th.ID)
	tm.sweepMeetings(t)
	dev1.expectSend("[Meeting m1 · 时间到]")
	if st := tm.meeting(t, th.ID, "m1").State; st != core.MeetingClosing {
		t.Fatalf("past the deadline: %s", st)
	}
	if res := dev2.call("send_message", map[string]any{"to": "meeting", "text": "还想说"}); res.Ok {
		t.Fatal("a member spoke in closing")
	}
	dev1.mustCall("send_message", map[string]any{"to": "meeting", "text": "草稿结果"})

	tm.sql(t, `UPDATE at_meetings SET deadline = now() - interval '11 minutes' WHERE conversation_id = $1`, th.ID)
	tm.sweepMeetings(t)
	note := lead.expectSend("[Meeting m1 timeout]")
	if !strings.Contains(note.Text, "drop_group(meeting_id=\"m1\")") || !strings.Contains(note.Text, "panel/") {
		t.Fatalf("timeout note %s", note.Text)
	}
	mt := tm.meeting(t, th.ID, "m1")
	if mt.State != core.MeetingTimeout || mt.RecordID == "" || mt.Result.LandingTask != "" {
		t.Fatalf("timed out meeting %+v", mt)
	}
	if record := tm.recordBody(t, mt.RecordID); !strings.Contains(record, "草稿结果") || !strings.Contains(record, "未收尾") {
		t.Fatalf("timeout record:\n%s", record)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_tasks WHERE thread_id = ? AND kind = 'work'`, th.ID); n != 0 {
		t.Fatalf("a timeout assigned %d landing tasks", n)
	}
}

// TestMeetingGathering (§10 test 5): a busy attendee keeps the meeting gathering; past gather_min
// it opens with the two that came, the busy one absent and the writer moved to the first present
// one; with only one there the lead is told once and it keeps waiting.
func TestMeetingGathering(t *testing.T) {
	tm := meetingTeam(t, 3)
	th, lead := tm.openThread(t, "Gather", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-3", "instruction": "busy work", "main": "做"})
	startTask(t, tm, "dev-3", "busy work")
	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-3", "dev-1", "dev-2"}, "gather_min": 1})
	startTask(t, tm, "dev-1", "会议 m1")
	if st := tm.meeting(t, th.ID, "m1").State; st != core.MeetingGathering {
		t.Fatalf("meeting %s with one attendee there", st)
	}
	tm.sql(t, `UPDATE at_meetings SET deadline = now() - interval '1 second' WHERE conversation_id = $1`, th.ID)
	tm.sweepMeetings(t)
	tm.sweepMeetings(t)
	note := lead.expectSend("[Meeting m1 · 凑不齐]")
	if !strings.Contains(note.Text, "dev-3 在 #1 忙 t1") {
		t.Fatalf("gather note %s", note.Text)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND meta->>'meeting_note' = 'm1:gather'`, th.ID); n != 1 {
		t.Fatalf("gather note sent %d times", n)
	}

	startTask(t, tm, "dev-2", "会议 m1")
	tm.sweepMeetings(t)
	open := lead.expectSend("[Meeting m1 · 开会]")
	if !strings.Contains(open.Text, "缺席：dev-3") {
		t.Fatalf("open note %s", open.Text)
	}
	mt := tm.meeting(t, th.ID, "m1")
	if a, _ := mt.Attendee("dev-3"); a.State != core.AttendeeAbsent || mt.Writer.Name != "dev-1" || mt.Host.Name != "dev-1" {
		t.Fatalf("opened %+v", mt)
	}
}

// TestMeetingCancel (§10 tests 4, 7): the lead cancels a waiting meeting (a member may not); a
// cancelled meeting task cancels its meeting and the other meeting tasks; a meeting whose waited
// tasks all dropped is cancelled with the lead's three ways on.
func TestMeetingCancel(t *testing.T) {
	tm := meetingTeam(t, 2)
	th, lead := tm.openThread(t, "Cancel", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "only copy", "main": "做"})
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-2", "instruction": "second copy", "main": "做"})
	startMeetingCall(t, lead, map[string]any{"participants": []any{map[string]string{"task": "t1"}, "dev-2"}, "wait_for": []string{"t1"}})
	dev1, _ := startTask(t, tm, "dev-1", "only copy")
	if res := dev1.call("end_meeting", map[string]any{"meeting_id": "m1", "cancel": true}); res.Ok {
		t.Fatal("a member cancelled a meeting")
	}
	if res := lead.call("end_meeting", map[string]any{"meeting_id": "m1", "cancel": true, "conclusion": "x", "synth": "merge", "disputes": []string{}}); res.Ok {
		t.Fatal("cancel with a result accepted")
	}
	lead.mustCall("end_meeting", map[string]any{"meeting_id": "m1", "cancel": true, "reason": "改主意"})
	lead.expectSend("[Meeting m1 cancelled]")
	if mt := tm.meeting(t, th.ID, "m1"); mt.State != core.MeetingCancelled || mt.RecordID != "" {
		t.Fatalf("cancelled waiting meeting %+v", mt)
	}

	// Everything it waits for drops: cancelled with the ways on.
	startMeetingCall(t, lead, map[string]any{"participants": []any{map[string]string{"task": "t1"}, map[string]string{"task": "t2"}},
		"wait_for": []string{"t1", "t2"}})
	lead.mustCall("cancel_task", map[string]any{"task_id": "t1"})
	if st := tm.meeting(t, th.ID, "m2").State; st != core.MeetingWaiting {
		t.Fatalf("m2 %s with t2 still open", st)
	}
	lead.mustCall("cancel_task", map[string]any{"task_id": "t2"})
	note := lead.expectSend("[Meeting m2 cancelled]")
	if !strings.Contains(note.Text, "assign_task(target_branch=") || !strings.Contains(note.Text, "drop_group(meeting_id=\"m2\")") {
		t.Fatalf("all dropped note %s", note.Text)
	}

	// A cancelled meeting task cancels the meeting.
	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-1", "dev-2"}})
	mt := tm.meeting(t, th.ID, "m3")
	if mt.State != core.MeetingGathering {
		t.Fatalf("m3 %s", mt.State)
	}
	lead.mustCall("cancel_task", map[string]any{"task_id": mt.Participants[1].TaskID})
	lead.expectSend("[Meeting m3 cancelled]")
	if st := tm.taskRow(t, th.ID, mt.Participants[0].TaskID).Status; st != "cancelled" {
		t.Fatalf("the other meeting task %s", st)
	}
}

// stubPanels records the panel calls of a meeting's end (S4's side).
type stubPanels struct{ landing, drop []string }

func (p *stubPanels) LandingBranch(_ context.Context, _ *core.Tx, th core.Thread, m core.Meeting) (string, error) {
	return "panel/" + itoa(th.No) + "/" + m.ID, nil
}

func (p *stubPanels) Landing(_ context.Context, _ *core.Tx, _ core.Thread, _ core.Meeting, task core.Task) error {
	p.landing = append(p.landing, task.ID+" "+task.TargetBranch)
	return nil
}

func (p *stubPanels) Drop(_ context.Context, _ *core.Tx, _ core.Thread, m core.Meeting) error {
	p.drop = append(p.drop, m.ID)
	return nil
}

// TestMeetingLanding (§5.8 step 4): a confirmed result with a lander assigns the landing task on
// the panel branch in end_meeting's transaction and hands it to the panel side; synth=none hands
// the empty absorb over instead and assigns nothing.
func TestMeetingLanding(t *testing.T) {
	tm := meetingTeam(t, 3)
	panels := &stubPanels{}
	tm.w.e.Tools.Panels = panels
	th, lead := tm.openThread(t, "Land", nil)
	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-1", "dev-2"}, "lander": "dev-3"})
	dev1, _ := startTask(t, tm, "dev-1", "会议 m1")
	dev2, _ := startTask(t, tm, "dev-2", "会议 m1")
	dev1.expectSend("[Meeting m1 · 开会]")
	dev1.mustCall("send_message", map[string]any{"to": "meeting", "text": "结果草稿"})
	dev2.mustCall("send_message", map[string]any{"to": "meeting", "text": "同意"})
	dev1.mustCall("end_meeting", endArgs("m1"))
	note := lead.expectSend("[Meeting m1 done]")
	mt := tm.meeting(t, th.ID, "m1")
	branch := "panel/" + itoa(th.No) + "/m1"
	if mt.Result.LandingTask == "" || mt.Result.PanelBranch != branch || !strings.Contains(note.Text, "landing task "+mt.Result.LandingTask) {
		t.Fatalf("landing %+v note %s", mt.Result, note.Text)
	}
	landing := tm.taskRow(t, th.ID, mt.Result.LandingTask)
	if landing.TargetBranch != branch || landing.Assignee != "dev-3" || landing.CreatedBy != "lead" || !strings.Contains(landing.Instruction, "以 B 为底") {
		t.Fatalf("landing task %+v", landing)
	}
	if len(panels.landing) != 1 || panels.landing[0] != landing.ID+" "+branch {
		t.Fatalf("panel landing calls %v", panels.landing)
	}

	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-1", "dev-2"}, "lander": "dev-3"})
	dev1.expectSend("会议 m2")
	dev2.expectSend("会议 m2")
	eventually(t, "m2 open", func() bool { return tm.meeting(t, th.ID, "m2").State == core.MeetingOpen })
	dev1.mustCall("send_message", map[string]any{"to": "meeting", "text": "都不要"})
	dev2.mustCall("send_message", map[string]any{"to": "meeting", "text": "同意"})
	args := endArgs("m2")
	args["synth"] = "none"
	dev1.mustCall("end_meeting", args)
	lead.expectSend("[Meeting m2 done]")
	if len(panels.drop) != 1 || tm.meeting(t, th.ID, "m2").Result.LandingTask != "" {
		t.Fatalf("synth=none: drop %v result %+v", panels.drop, tm.meeting(t, th.ID, "m2").Result)
	}
}

func (tm *team) threadTasks(t *testing.T, threadID string) []core.Task {
	t.Helper()
	list, err := core.ThreadTasks(tm.w.ctx, tm.w.e.Core.Pool, threadID, core.TaskFilter{})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// TestMeetingFirstAcrossThreads (§10 test 5): the reviewer whose review makes a meeting ready
// takes its meeting task next, before an older task of another thread waiting in its role's pool.
func TestMeetingFirstAcrossThreads(t *testing.T) {
	tm := meetingTeam(t, 1)
	one, lead1 := tm.openThread(t, "One", nil)
	lead1.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "review it", "kind": "review", "main": "做"})
	startMeetingCall(t, lead1, map[string]any{"participants": []any{map[string]string{"task": "t1"}, "dev-1"}, "wait_for": []string{"t1"}})
	dev, _ := startTask(t, tm, "dev-1", "review it")
	_, lead2 := tm.openThread(t, "Two", nil)
	lead2.mustCall("assign_task", map[string]any{"assignee": "dev", "instruction": "other thread work", "main": "做"})
	tm.sql(t, `UPDATE at_tasks SET ready_at = now() - interval '20 minutes', created_at = now() - interval '20 minutes'
		WHERE instruction = 'other thread work'`)
	dev.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "结论：通过"})
	dev.expectSend("会议 m1")
	if mt := tm.meeting(t, one.ID, "m1"); mt.State != core.MeetingOpen {
		t.Fatalf("meeting %s after its only attendee came", mt.State)
	}
}

// TestMeetingWaitsForTurnBlocked (§10 test 4): a review marked blocked for its stalled turns (not
// for a dropped dependency) has not dropped: the meeting keeps waiting, the lead decides.
func TestMeetingWaitsForTurnBlocked(t *testing.T) {
	tm := meetingTeam(t, 2)
	th, lead := tm.openThread(t, "Stalled", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "slow review", "kind": "review", "main": "做"})
	startMeetingCall(t, lead, map[string]any{"participants": []any{map[string]string{"task": "t1"}, "dev-2"}, "wait_for": []string{"t1"}})
	dev, _ := startTask(t, tm, "dev-1", "slow review")
	for range 3 {
		endMemberTurn(dev)
	}
	eventually(t, "t1 blocked", func() bool { return tm.taskRow(t, th.ID, "t1").Status == "blocked" })
	time.Sleep(300 * time.Millisecond)
	if st := tm.meeting(t, th.ID, "m1").State; st != core.MeetingWaiting {
		t.Fatalf("meeting %s with its review blocked for turns", st)
	}
}
