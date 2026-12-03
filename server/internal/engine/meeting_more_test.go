package engine_test

import (
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// openTwo starts a meeting of dev-1 and dev-2 (extra arguments added) and waits for it to open.
func openTwo(t *testing.T, tm *team, threadID string, lead *fakeAgent, args map[string]any) (*fakeAgent, *fakeAgent) {
	t.Helper()
	args["participants"] = []string{"dev-1", "dev-2"}
	startMeetingCall(t, lead, args)
	dev1, _ := startTask(t, tm, "dev-1", "会议 m1")
	dev2, _ := startTask(t, tm, "dev-2", "会议 m1")
	eventually(t, "m1 open", func() bool { return tm.meeting(t, threadID, "m1").State == core.MeetingOpen })
	return dev1, dev2
}

// crash reports the session crashed without waiting for the row (the platform may move the
// session on before a poll sees "crashed"; the tests wait for the attendee to have left).
func crash(a *fakeAgent) {
	gen := protocol.OpenGen(a.gen)
	a.send(protocol.TypeSessionState, protocol.SessionState{SessionID: protocol.SessionID(a.session), OpenGen: &gen, State: "crashed"})
}

func attendeeState(t *testing.T, tm *team, threadID, id, name string) string {
	t.Helper()
	m := tm.meeting(t, threadID, id)
	a, _ := m.Attendee(name)
	return a.State
}

// TestMeetingLeadHosts (§5.4): with host "lead" every message also goes to the lead at once, and
// the lead ends the meeting.
func TestMeetingLeadHosts(t *testing.T) {
	tm := meetingTeam(t, 2)
	th, lead := tm.openThread(t, "Lead hosts", nil)
	dev1, dev2 := openTwo(t, tm, th.ID, lead, map[string]any{"writer": "dev-1", "host": "lead"})
	dev1.mustCall("send_message", map[string]any{"to": "meeting", "text": "结果：以 B 为底"})
	if got := lead.expectSend("[Meeting m1 · dev-1]"); got.Priority != "next" {
		t.Fatalf("host lead got the message with priority %s", got.Priority)
	}
	dev2.expectSend("结果：以 B 为底")
	dev2.mustCall("send_message", map[string]any{"to": "meeting", "text": "同意"})
	lead.expectSend("[Meeting m1 · dev-2]")
	if res := dev1.call("end_meeting", endArgs("m1")); res.Ok {
		t.Fatal("the writer ended a meeting the lead hosts")
	}
	lead.mustCall("end_meeting", endArgs("m1"))
	lead.expectSend("[Meeting m1 done]")
	if mt := tm.meeting(t, th.ID, "m1"); mt.State != core.MeetingDone || mt.RecordID == "" {
		t.Fatalf("meeting the lead ended %+v", mt)
	}
	if r := newestEvent(t, tm.w, th.ID, "[Meeting m1 done]", core.EventMeeting); r.ref().MeetingID != "m1" || r.Event.Title == "" {
		t.Fatalf("stored meeting note %+v", r)
	}
}

// TestMeetingLateAttendee (§5.6): one who comes after the meeting opened gets the talk so far; an
// absent attendee does not speak before it came.
func TestMeetingLateAttendee(t *testing.T) {
	tm := meetingTeam(t, 3)
	th, lead := tm.openThread(t, "Late", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-3", "instruction": "busy work", "main": "做"})
	dev3, _ := startTask(t, tm, "dev-3", "busy work")
	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-1", "dev-2", "dev-3"}, "gather_min": 1})
	dev1, _ := startTask(t, tm, "dev-1", "会议 m1")
	startTask(t, tm, "dev-2", "会议 m1")
	tm.sql(t, `UPDATE at_meetings SET deadline = now() - interval '1 second' WHERE conversation_id = $1`, th.ID)
	tm.sweepMeetings(t)
	lead.expectSend("[Meeting m1 · 开会]")
	dev1.mustCall("send_message", map[string]any{"to": "meeting", "text": "第一轮：我看好 A"})
	// The platform's opening is a meeting event for every attendee; an attendee's talk stays a note (#105).
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND starts_with(content, '[Meeting m1 · 开会]')
		AND (kind <> 'event' OR meta->'event'->>'type' <> 'meeting')`, th.ID); n != 0 {
		t.Fatalf("%d opening notes are not meeting events", n)
	}
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND starts_with(content, '[Meeting m1 · 开会]')
		AND meta->>'to' = 'dev-1' AND kind = 'event'`, th.ID); n == 0 {
		t.Fatal("dev-1 got no opening event")
	}
	if n := tm.count(t, `SELECT count(*) FROM at_messages WHERE conversation_id = ? AND starts_with(content, '[Meeting m1 · dev-1]')
		AND kind = 'note' AND NOT jsonb_exists(meta, 'event')`, th.ID); n == 0 {
		t.Fatal("dev-1's talk was not stored as a note")
	}
	if res := dev3.call("send_message", map[string]any{"to": "meeting", "text": "插一句"}); res.Ok || !strings.Contains(text(res), "absent") {
		t.Fatalf("absent attendee spoke: ok=%v %s", res.Ok, text(res))
	}

	dev3.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "busy done"})
	dev3.expectSend("会议 m1")
	got := dev3.expectSend("[Meeting m1 · 目前的记录]")
	if !strings.Contains(got.Text, "第一轮：我看好 A") {
		t.Fatalf("transcript %s", got.Text)
	}
	eventually(t, "dev-3 present", func() bool {
		return attendeeState(t, tm, th.ID, "m1", "dev-3") == core.AttendeePresent
	})
	dev3.mustCall("send_message", map[string]any{"to": "meeting", "text": "我来晚了，同意 A"})
}

// TestMeetingSessionLost (§5.6): an attendee whose session went away has left; the writer's and
// the host's parts move to a present attendee and everybody is told.
func TestMeetingSessionLost(t *testing.T) {
	tm := meetingTeam(t, 3)
	th, lead := tm.openThread(t, "Lost", nil)
	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-1", "dev-2", "dev-3"}, "writer": "dev-1", "host": "dev-1"})
	dev1, _ := startTask(t, tm, "dev-1", "会议 m1")
	dev2, _ := startTask(t, tm, "dev-2", "会议 m1")
	dev3, _ := startTask(t, tm, "dev-3", "会议 m1")
	eventually(t, "m1 open", func() bool { return tm.meeting(t, th.ID, "m1").State == core.MeetingOpen })
	dev3.expectSend("[Meeting m1 · 开会]")

	crash(dev1)
	eventually(t, "dev-1 left", func() bool {
		tm.sweepMeetings(t)
		return attendeeState(t, tm, th.ID, "m1", "dev-1") == core.AttendeeLeft
	})
	moved := dev3.expectSend("执笔人由 dev-1 换成 dev-2")
	if !strings.Contains(moved.Text, "主持人由 dev-1 换成 dev-2") {
		t.Fatalf("role change %s", moved.Text)
	}
	lead.expectSend("执笔人由 dev-1 换成 dev-2")
	if mt := tm.meeting(t, th.ID, "m1"); mt.Writer.Name != "dev-2" || mt.Host.Name != "dev-2" {
		t.Fatalf("roles after dev-1 left %+v %+v", mt.Writer, mt.Host)
	}
	// The new host ends it once the present ones spoke (dev-1, who left, need not).
	if res := dev2.call("end_meeting", endArgs("m1")); res.Ok || !strings.Contains(text(res), "dev-2, dev-3 have not spoken") {
		t.Fatalf("end before the present ones spoke: ok=%v %s", res.Ok, text(res))
	}
	dev2.mustCall("send_message", map[string]any{"to": "meeting", "text": "结果：以 B 为底"})
	dev3.mustCall("send_message", map[string]any{"to": "meeting", "text": "同意"})
	dev2.mustCall("end_meeting", endArgs("m1"))
	lead.expectSend("[Meeting m1 done]")
	if st := tm.meeting(t, th.ID, "m1").State; st != core.MeetingDone {
		t.Fatalf("meeting after the new host ended it: %s", st)
	}
}

// TestMeetingSeveral (§5.4): a member in two live meetings names the one it speaks in.
func TestMeetingSeveral(t *testing.T) {
	tm := meetingTeam(t, 3)
	th, lead := tm.openThread(t, "Several", nil)
	dev1, dev2 := openTwo(t, tm, th.ID, lead, map[string]any{})
	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-1", "dev-3"}, "topic": "第二个会"})
	startTask(t, tm, "dev-3", "会议 m2")
	if res := dev1.call("send_message", map[string]any{"to": "meeting", "text": "说给谁"}); res.Ok || !strings.Contains(text(res), "meeting:m1") || !strings.Contains(text(res), "meeting:m2") {
		t.Fatalf("ambiguous meeting message: ok=%v %s", res.Ok, text(res))
	}
	dev1.mustCall("send_message", map[string]any{"to": "meeting:m1", "text": "说给 m1"})
	dev2.expectSend("说给 m1")
	if res := dev1.call("send_message", map[string]any{"to": "meeting:m2", "text": "说给 m2"}); res.Ok {
		t.Fatal("spoke in a meeting that has not opened")
	}
}

// TestMeetingThreadEnds (§5.7): a thread that ended cancels its live meetings; one cancelled
// before it opened publishes no record.
func TestMeetingThreadEnds(t *testing.T) {
	tm := meetingTeam(t, 3)
	th, lead := tm.openThread(t, "Ends", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-3", "instruction": "busy work", "main": "做"})
	startTask(t, tm, "dev-3", "busy work")
	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-1", "dev-3"}})
	startTask(t, tm, "dev-1", "会议 m1")
	if st := tm.meeting(t, th.ID, "m1").State; st != core.MeetingGathering {
		t.Fatalf("m1 %s", st)
	}
	tm.sql(t, `UPDATE at_threads SET status = 'done' WHERE id = $1`, th.ID)
	tm.sweepMeetings(t)
	mt := tm.meeting(t, th.ID, "m1")
	if mt.State != core.MeetingCancelled || !strings.Contains(mt.Result.Reason, "讨论串已结束") || mt.RecordID != "" {
		t.Fatalf("meeting of an ended thread %+v %+v", mt, mt.Result)
	}
	for _, a := range mt.Participants {
		if st := tm.taskRow(t, th.ID, a.TaskID).Status; st != "cancelled" {
			t.Fatalf("%s's meeting task %s", a.Name, st)
		}
	}
}

// TestMeetingOneCopyCancelled (§10 test 4): three candidates, one cancelled with its review: the
// meeting gathers the two reviewers left and opens as usual.
func TestMeetingOneCopyCancelled(t *testing.T) {
	tm := meetingTeam(t, 6)
	th, lead := tm.openThread(t, "Three", nil)
	for i, name := range []string{"A", "B", "C"} {
		lead.mustCall("assign_task", map[string]any{"assignee": "dev-" + itoa(i+1), "instruction": "candidate " + name, "main": "做", "group": "g1"})
	}
	for i := range 3 {
		lead.mustCall("assign_task", map[string]any{"assignee": "dev-" + itoa(i+4), "instruction": "review " + itoa(i+1), "main": "做",
			"kind": "review", "depends_on": []string{"t" + itoa(i+1)}, "group": "r1"})
	}
	var parts, refs []any
	for i := 1; i <= 3; i++ {
		parts = append(parts, map[string]string{"task": "t" + itoa(i+3)})
		refs = append(refs, map[string]string{"task": "t" + itoa(i)}, map[string]string{"task": "t" + itoa(i+3)})
	}
	startMeetingCall(t, lead, map[string]any{"participants": parts, "wait_for": []string{"t4", "t5", "t6"}, "refs": refs})
	for i := 1; i <= 2; i++ {
		dev, _ := startTask(t, tm, "dev-"+itoa(i), "candidate")
		dev.mustCall("complete_task", map[string]any{"task_id": "t" + itoa(i), "summary": "done", "handoff": "无"})
	}
	lead.mustCall("cancel_task", map[string]any{"task_id": "t3"})
	lead.mustCall("cancel_task", map[string]any{"task_id": "t6"})
	var reviewers []*fakeAgent
	for i := 4; i <= 5; i++ {
		rev, _ := startTask(t, tm, "dev-"+itoa(i), "review")
		rev.mustCall("complete_task", map[string]any{"task_id": "t" + itoa(i), "summary": "结论：通过"})
		reviewers = append(reviewers, rev)
	}
	note := lead.expectSend("[Meeting m1 · 就绪]")
	if !strings.Contains(note.Text, "参会：dev-4、dev-5") || !strings.Contains(note.Text, "t3") || !strings.Contains(note.Text, "t6") {
		t.Fatalf("ready note %s", note.Text)
	}
	for _, rev := range reviewers {
		rev.expectSend("会议 m1")
	}
	eventually(t, "m1 open", func() bool { return tm.meeting(t, th.ID, "m1").State == core.MeetingOpen })
	if mt := tm.meeting(t, th.ID, "m1"); len(mt.Participants) != 2 || len(mt.Refs) != 4 {
		t.Fatalf("meeting of two %+v", mt)
	}
}

// TestMeetingRetiredAttendee: an attendee retired before the meeting is ready is dropped; one
// retired while it gathers keeps its meeting task for nobody else and counts absent, so the
// meeting opens with the others. A landing task that cannot be assigned (the lander retired)
// leaves the result standing and the landing to the lead.
func TestMeetingRetiredAttendee(t *testing.T) {
	tm := meetingTeam(t, 5)
	tm.w.e.Tools.Panels = &stubPanels{}
	th, lead := tm.openThread(t, "Retired", nil)
	retire := func(name string) {
		tm.sql(t, `UPDATE at_employees SET active = false WHERE project_id = $1 AND name = $2`, tm.projectID, name)
	}
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-3", "instruction": "busy work", "main": "做"})
	startTask(t, tm, "dev-3", "busy work")
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "review it", "kind": "review", "main": "做"})
	startMeetingCall(t, lead, map[string]any{"participants": []any{"dev-1", "dev-2", "dev-3", "dev-4"}, "wait_for": []string{"t2"}, "lander": "dev-5"})
	retire("dev-4")
	dev1, _ := startTask(t, tm, "dev-1", "review it")
	dev1.mustCall("complete_task", map[string]any{"task_id": "t2", "summary": "结论：通过"})
	note := lead.expectSend("[Meeting m1 · 就绪]")
	if !strings.Contains(note.Text, "参会：dev-1、dev-2、dev-3") || !strings.Contains(note.Text, "dev-4（已退编）") {
		t.Fatalf("ready note %s", note.Text)
	}

	retire("dev-3")
	retire("dev-5")
	dev1.expectSend("会议 m1")
	dev2, _ := startTask(t, tm, "dev-2", "会议 m1")
	eventually(t, "m1 open without dev-3", func() bool {
		tm.sweepMeetings(t)
		return tm.meeting(t, th.ID, "m1").State == core.MeetingOpen
	})
	mt := tm.meeting(t, th.ID, "m1")
	if a, _ := mt.Attendee("dev-3"); a.State != core.AttendeeAbsent {
		t.Fatalf("retired attendee %s", a.State)
	}
	if seat := tm.taskRow(t, th.ID, mt.Participants[2].TaskID); seat.Status != "pending" || seat.ClaimedBy != "" {
		t.Fatalf("retired attendee's meeting task %s by %q", seat.Status, seat.ClaimedBy)
	}

	dev1.mustCall("send_message", map[string]any{"to": "meeting", "text": "结果草稿"})
	dev2.mustCall("send_message", map[string]any{"to": "meeting", "text": "同意"})
	dev1.mustCall("end_meeting", endArgs("m1"))
	done := lead.expectSend("[Meeting m1 done]")
	if !strings.Contains(done.Text, "落地任务没能自动派给 dev-5") || !strings.Contains(done.Text, "assign the landing task yourself") {
		t.Fatalf("done note %s", done.Text)
	}
	if mt := tm.meeting(t, th.ID, "m1"); mt.State != core.MeetingDone || mt.Result.LandingTask != "" {
		t.Fatalf("meeting after a failed landing %+v", mt.Result)
	}
}

// TestMeetingPresenceQuiet: a sweep that changes nothing writes nothing.
func TestMeetingPresenceQuiet(t *testing.T) {
	tm := meetingTeam(t, 2)
	th, lead := tm.openThread(t, "Quiet", nil)
	openTwo(t, tm, th.ID, lead, map[string]any{})
	tm.sweepMeetings(t)
	cards := func() int {
		return tm.count(t, `SELECT count(*) FROM at_events WHERE thread_id = ? AND type = 'meeting'`, th.ID)
	}
	before := cards()
	tm.sweepMeetings(t)
	tm.sweepMeetings(t)
	if after := cards(); after != before {
		t.Fatalf("quiet sweeps emitted %d meeting events", after-before)
	}
}

// TestMeetingRetiredAfterGatherMin (§5.6): attendees who retire after gather_min passed count
// absent at the next sweep: the lead's note says so (a member gone from the table too), and once
// nobody is awaited the meeting opens with the one there, who closes it alone.
func TestMeetingRetiredAfterGatherMin(t *testing.T) {
	tm := meetingTeam(t, 3)
	th, lead := tm.openThread(t, "Retired late", nil)
	for _, name := range []string{"dev-2", "dev-3"} {
		lead.mustCall("assign_task", map[string]any{"assignee": name, "instruction": "busy " + name, "main": "做"})
		startTask(t, tm, name, "busy "+name)
	}
	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-1", "dev-2", "dev-3"}, "gather_min": 1})
	dev1, _ := startTask(t, tm, "dev-1", "会议 m1")
	tm.sql(t, `UPDATE at_meetings SET deadline = now() - interval '1 second' WHERE conversation_id = $1`, th.ID)
	tm.sql(t, `UPDATE at_employees SET name = 'gone-3' WHERE project_id = $1 AND name = 'dev-3'`, tm.projectID)
	tm.sweepMeetings(t)
	note := lead.expectSend("[Meeting m1 · 凑不齐]")
	if !strings.Contains(note.Text, "dev-2 在 #1 忙") || !strings.Contains(note.Text, "dev-3 已退编") {
		t.Fatalf("gather note %s", note.Text)
	}
	if st := attendeeState(t, tm, th.ID, "m1", "dev-3"); st != core.AttendeeAbsent {
		t.Fatalf("dev-3 gone after gather_min: %s", st)
	}

	tm.sql(t, `UPDATE at_employees SET active = false WHERE project_id = $1 AND name = 'dev-2'`, tm.projectID)
	tm.sweepMeetings(t)
	dev1.expectSend("[Meeting m1 · 开会] 单人收尾")
	if st := tm.meeting(t, th.ID, "m1").State; st != core.MeetingOpen {
		t.Fatalf("meeting %s with nobody awaited", st)
	}
	dev1.mustCall("end_meeting", endArgs("m1")) // the only one there closes alone without a talk
	lead.expectSend("[Meeting m1 done]")
	if record := tm.recordBody(t, tm.meeting(t, th.ID, "m1").RecordID); !strings.Contains(record, "单人收尾") {
		t.Fatalf("record:\n%s", record)
	}
}

// TestMeetingLeadHostsOneLeft (§5.7): with the lead hosting, one attendee there and the others
// retired is no solo close: the attendee speaks before the lead ends it, a normal end.
func TestMeetingLeadHostsOneLeft(t *testing.T) {
	tm := meetingTeam(t, 3)
	th, lead := tm.openThread(t, "Lead and one", nil)
	for _, name := range []string{"dev-2", "dev-3"} {
		lead.mustCall("assign_task", map[string]any{"assignee": name, "instruction": "busy " + name, "main": "做"})
		startTask(t, tm, name, "busy "+name)
	}
	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-1", "dev-2", "dev-3"}, "host": "lead"})
	dev1, _ := startTask(t, tm, "dev-1", "会议 m1")
	tm.sql(t, `UPDATE at_employees SET active = false WHERE project_id = $1 AND name IN ('dev-2', 'dev-3')`, tm.projectID)
	tm.sweepMeetings(t)
	open := dev1.expectSend("[Meeting m1 · 开会]")
	if strings.Contains(open.Text, "单人收尾") || !strings.Contains(open.Text, "主持人（组长）") {
		t.Fatalf("opening with the lead hosting %s", open.Text)
	}
	if mt := tm.meeting(t, th.ID, "m1"); mt.Solo() || mt.Host.Name != core.HostLead {
		t.Fatalf("meeting %+v solo=%v", mt.Host, mt.Solo())
	}
	if res := lead.call("end_meeting", endArgs("m1")); res.Ok || !strings.Contains(text(res), "dev-1 have not spoken") {
		t.Fatalf("lead ended before dev-1 spoke: ok=%v %s", res.Ok, text(res))
	}
	dev1.mustCall("send_message", map[string]any{"to": "meeting", "text": "结果：以 B 为底"})
	lead.mustCall("end_meeting", endArgs("m1"))
	lead.expectSend("[Meeting m1 done]")
	if record := tm.recordBody(t, tm.meeting(t, th.ID, "m1").RecordID); !strings.Contains(record, "正常结束") || strings.Contains(record, "单人收尾") {
		t.Fatalf("record:\n%s", record)
	}
}

// TestMeetingOthersLeftNoSolo: attendees who talked and then left leave a normal end, not a
// solo close, even with one attendee there at the end.
func TestMeetingOthersLeftNoSolo(t *testing.T) {
	tm := meetingTeam(t, 3)
	th, lead := tm.openThread(t, "Left", nil)
	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-1", "dev-2", "dev-3"}})
	dev1, _ := startTask(t, tm, "dev-1", "会议 m1")
	dev2, _ := startTask(t, tm, "dev-2", "会议 m1")
	dev3, _ := startTask(t, tm, "dev-3", "会议 m1")
	eventually(t, "m1 open", func() bool { return tm.meeting(t, th.ID, "m1").State == core.MeetingOpen })
	for i, a := range []*fakeAgent{dev1, dev2, dev3} {
		a.mustCall("send_message", map[string]any{"to": "meeting", "text": "发言 " + itoa(i+1)})
	}
	crash(dev2)
	crash(dev3)
	eventually(t, "dev-2 and dev-3 left", func() bool {
		tm.sweepMeetings(t)
		return attendeeState(t, tm, th.ID, "m1", "dev-2") == core.AttendeeLeft && attendeeState(t, tm, th.ID, "m1", "dev-3") == core.AttendeeLeft
	})
	if mt := tm.meeting(t, th.ID, "m1"); mt.Solo() {
		t.Fatal("solo after the others left")
	}
	dev1.mustCall("end_meeting", endArgs("m1"))
	lead.expectSend("[Meeting m1 done]")
	if record := tm.recordBody(t, tm.meeting(t, th.ID, "m1").RecordID); !strings.Contains(record, "正常结束") || strings.Contains(record, "单人收尾") {
		t.Fatalf("record:\n%s", record)
	}
}

// TestMeetingLeadHostsOneAtReady: with the lead hosting and one attendee left when the meeting is
// ready, the lead stays host: the ready note and the brief say the lead ends it after the result,
// not a solo close.
func TestMeetingLeadHostsOneAtReady(t *testing.T) {
	tm := meetingTeam(t, 2)
	th, lead := tm.openThread(t, "Lead at ready", nil)
	lead.mustCall("assign_task", map[string]any{"assignee": "dev-1", "instruction": "review it", "kind": "review", "main": "做"})
	startMeetingCall(t, lead, map[string]any{"participants": []string{"dev-1", "dev-2"}, "wait_for": []string{"t1"}, "host": "lead"})
	tm.sql(t, `UPDATE at_employees SET active = false WHERE project_id = $1 AND name = 'dev-2'`, tm.projectID)
	dev1, _ := startTask(t, tm, "dev-1", "review it")
	dev1.mustCall("complete_task", map[string]any{"task_id": "t1", "summary": "结论：通过"})
	note := lead.expectSend("[Meeting m1 · 就绪]")
	if strings.Contains(note.Text, "单人收尾") || !strings.Contains(note.Text, "由你确认并调用 end_meeting") {
		t.Fatalf("ready note %s", note.Text)
	}
	brief := dev1.expectSend("会议 m1")
	if strings.Contains(brief.Text, "单人收尾") || !strings.Contains(brief.Text, "主持人 组长") || !strings.Contains(brief.Text, "由组长确认后结会") {
		t.Fatalf("brief:\n%s", brief.Text)
	}
	if mt := tm.meeting(t, th.ID, "m1"); mt.Host.Name != core.HostLead || mt.Writer.Name != "dev-1" || mt.Solo() {
		t.Fatalf("roles %+v %+v", mt.Writer, mt.Host)
	}
	eventually(t, "m1 open", func() bool { return tm.meeting(t, th.ID, "m1").State == core.MeetingOpen })
	dev1.mustCall("send_message", map[string]any{"to": "meeting", "text": "结果：以 A 为底"})
	lead.mustCall("end_meeting", endArgs("m1"))
	lead.expectSend("[Meeting m1 done]")
}
