package toolsvc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/scheduler"
)

// A meeting's life (#93 design §5.3–§5.8): waiting → (wait_for ended) gathering → (all present,
// or gather_min passed with two there) open → (deadline) closing → done / timeout; cancelled from
// any live state. The scheduler hooks drive readiness and presence; SweepMeetings the clock.

// Meeting clock (§5.7).
const (
	MeetingIdleAfter  = 5 * time.Minute  // silence before the writer and host are reminded
	MeetingWarnBefore = 5 * time.Minute  // the "5 minutes left" reminder
	MeetingGrace      = 10 * time.Minute // after the deadline, before the meeting times out
)

// Panels is the panel-branch side of a meeting's end (S4: ensurePanel, the empty absorb). Every
// method runs inside end_meeting's transaction; the remote calls follow its commit. Nil: a project
// with repositories lands on panel/<n>/<meeting> without an at_panels row.
type Panels interface {
	// LandingBranch is the panel branch a meeting's landing task works on ("" when the meeting
	// has no code candidate: no landing task).
	LandingBranch(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) (string, error)
	// Landing records the panel branch of the landing task just inserted.
	Landing(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting, task core.Task) error
	// Drop records the empty absorb of a meeting that keeps nothing (synth=none).
	Drop(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) error
}

// PanelBranch is the panel branch of a meeting or group in a thread.
func PanelBranch(threadNo int, name string) string { return fmt.Sprintf("panel/%d/%s", threadNo, name) }

// afterFinish (scheduler.AfterFinish): a meeting task cancelled cancels its meeting, one that
// failed (its session crashed twice) leaves it; then the thread's waiting meetings are checked
// again, also after blockDependents (§5.3 rule 3).
func (s *Service) afterFinish(ctx context.Context, tx *core.Tx, task core.Task) error {
	if err := s.deliv.ResumeFixed(ctx, tx, task); err != nil {
		return err
	}
	if task.Kind == "meeting" && task.MeetingID != "" && task.Status != "done" {
		if err := s.meetingTaskEnded(ctx, tx, task); err != nil {
			return err
		}
	}
	return s.checkMeetings(ctx, tx, task.ConversationID)
}

func (s *Service) meetingTaskEnded(ctx context.Context, tx *core.Tx, task core.Task) error {
	th, m, err := s.lockMeeting(ctx, tx, task.ConversationID, task.MeetingID)
	if err != nil || !m.Live() {
		return ignoreMissing(err)
	}
	if task.Status == "cancelled" {
		return s.cancelMeeting(ctx, tx, th, m, fmt.Sprintf("参会任务 %s 被取消", task.ID))
	}
	return s.presence(ctx, tx, th, m)
}

// lockMeeting takes the project lock, then the meeting's (the order every meeting path keeps).
func (s *Service) lockMeeting(ctx context.Context, tx *core.Tx, conversationID, id string) (core.Thread, core.Meeting, error) {
	th, err := core.ThreadByID(ctx, tx, conversationID)
	if err != nil {
		return th, core.Meeting{}, err
	}
	if err := core.LockProject(ctx, tx, th.ProjectID); err != nil {
		return th, core.Meeting{}, err
	}
	m, err := core.LockMeeting(ctx, tx, conversationID, id)
	return th, m, err
}

// checkMeetings convenes the thread's waiting meetings that are ready.
func (s *Service) checkMeetings(ctx context.Context, tx *core.Tx, conversationID string) error {
	if has, err := core.HasWaitingMeeting(ctx, tx, conversationID); err != nil || !has {
		return err
	}
	th, err := core.ThreadByID(ctx, tx, conversationID)
	if err != nil {
		return err
	}
	if err := core.LockProject(ctx, tx, th.ProjectID); err != nil {
		return err
	}
	waiting, err := core.WaitingMeetings(ctx, tx, conversationID)
	if err != nil {
		return err
	}
	tasks, err := core.ThreadTasks(ctx, tx, th.ID, core.TaskFilter{})
	if err != nil {
		return err
	}
	g := graphOf(tasks)
	for _, m := range waiting {
		if !meetingReady(m.WaitFor, g) {
			continue
		}
		if err := s.convene(ctx, tx, th, m, g); err != nil {
			return err
		}
	}
	return nil
}

// convene resolves a ready meeting (§5.3 rule 4): drops what dropped, resolves the attendees,
// writer and host, then calls them (two or more), lets one close alone, or cancels (none left).
func (s *Service) convene(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting, g taskGraph) error {
	refs, droppedRefs := keptRefs(m.Refs, g)
	attendees, droppedPeople := resolveAttendees(m.Participants, g)
	attendees, retired, err := s.activeAttendees(ctx, tx, th, attendees)
	if err != nil {
		return err
	}
	droppedPeople = append(droppedPeople, retired...)
	m.Refs, m.Participants = refs, attendees
	m.Dropped = append(append(m.Dropped, droppedRefs...), droppedPeople...)
	m.Writer = resolveRole(m.Writer, attendees, g)
	m.Host = resolveRole(m.Host, attendees, g)
	if len(attendees) == 0 {
		return s.cancelMeeting(ctx, tx, th, m, "就绪时没有留下任何参会者")
	}
	if len(attendees) == 1 { // the one left writes, and hosts unless the lead does
		m.Writer = core.Person{Name: attendees[0].Name}
		if m.Host.Name != core.HostLead {
			m.Host = m.Writer
		}
	}
	deadline := time.Now().UTC().Add(time.Duration(m.GatherMin) * time.Minute)
	m.State, m.Deadline = core.MeetingGathering, &deadline
	brief, err := s.meetingBrief(ctx, tx, th, m)
	if err != nil {
		return err
	}
	for i := range m.Participants {
		if m.Participants[i].TaskID, err = s.attendanceTask(ctx, tx, th, m, m.Participants[i].Name, brief); err != nil {
			return err
		}
	}
	if err := core.SaveMeeting(ctx, tx, m); err != nil {
		return err
	}
	if err := s.meetingChanged(ctx, tx, th, m); err != nil {
		return err
	}
	return s.meetingLeadNote(ctx, tx, th, m, "", readyText(m))
}

// activeAttendees leaves out the attendees who are no active member any more (retired since the
// meeting started): they are dropped, not called.
func (s *Service) activeAttendees(ctx context.Context, tx *core.Tx, th core.Thread, in []core.Attendee) ([]core.Attendee, []core.MeetingDrop, error) {
	var kept []core.Attendee
	var dropped []core.MeetingDrop
	for _, a := range in {
		active, err := s.memberActive(ctx, tx, th, a.Name)
		if err != nil {
			return nil, nil, err
		}
		if !active {
			dropped = append(dropped, core.MeetingDrop{Task: a.Spec.Task, Member: a.Name, Reason: "已退编"})
			continue
		}
		kept = append(kept, a)
	}
	return kept, dropped, nil
}

// memberActive reports whether name is an active member of the thread's project.
func (s *Service) memberActive(ctx context.Context, tx *core.Tx, th core.Thread, name string) (bool, error) {
	e, err := core.EmployeeByName(ctx, tx, th.ProjectID, &th.ID, name)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	return err == nil && e.Active, err
}

func readyText(m core.Meeting) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Meeting %s · 就绪] 参会：%s", m.ID, strings.Join(attendeeNames(m), "、"))
	if len(m.Dropped) > 0 {
		fmt.Fprintf(&b, "；剔掉：%s", dropList(m.Dropped))
	}
	switch {
	case m.Solo():
		fmt.Fprintf(&b, "。%s 只剩 %s，按单人收尾；要换人就 end_meeting(meeting_id=%q, cancel=true) 后重开", m.ID, m.Participants[0].Name, m.ID)
	case len(m.Participants) == 1:
		fmt.Fprintf(&b, "。%s 只剩 %s：他在会上发出结果后，由你确认并调用 end_meeting(meeting_id=%q, …) 结会", m.ID, m.Participants[0].Name, m.ID)
	}
	return b.String() + "。"
}

func attendeeNames(m core.Meeting) []string {
	out := make([]string, len(m.Participants))
	for i, a := range m.Participants {
		out[i] = a.Name
	}
	return out
}

func dropList(ds []core.MeetingDrop) string {
	parts := make([]string, len(ds))
	for i, d := range ds {
		parts[i] = fmt.Sprintf("%s（%s）", orText(d.Task, d.Member), d.Reason)
	}
	return strings.Join(parts, "、")
}

// attendanceTask names a meeting task to the attendee: no dependencies, first in every thread
// (tierMeeting), created by the platform so a thread's role limit does not keep it out.
func (s *Service) attendanceTask(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting, name, brief string) (string, error) {
	e, err := core.EmployeeByName(ctx, tx, th.ProjectID, &th.ID, name)
	if err != nil {
		return "", err
	}
	task, err := core.InsertTask(ctx, tx, core.NewTask{Thread: th, MainTaskID: m.MainTaskID, Assignee: e.Name, Role: e.Role,
		Kind: "meeting", Instruction: brief, Priority: 1, CreatedBy: "platform", MeetingID: m.ID})
	if err != nil {
		return "", err
	}
	if err := tx.EmitTask(ctx, task); err != nil {
		return "", err
	}
	tx.AfterCommit(func(ctx context.Context) { s.sched.Kick(ctx, th.ProjectID) })
	return task.ID, nil
}

// taskStarted (scheduler.TaskStarted): an attendee whose meeting task reached its session is
// present; the meeting opens once all are, and a late one gets the talk so far.
func (s *Service) taskStarted(ctx context.Context, tx *core.Tx, task core.Task) error {
	if task.Kind != "meeting" || task.MeetingID == "" {
		return nil
	}
	th, m, err := s.lockMeeting(ctx, tx, task.ConversationID, task.MeetingID)
	if err != nil || !m.Talking() {
		return ignoreMissing(err)
	}
	if m.State != core.MeetingGathering {
		if err := s.sendTranscript(ctx, tx, th, m, task.ClaimedBy); err != nil {
			return err
		}
	}
	return s.presence(ctx, tx, th, m)
}

// presence brings the attendees' states up to date with their tasks (running = present; a
// present one whose task stopped running has left; a waiting one who retired is absent), moves
// the writer and host off attendees who are not there, opens a gathering meeting once nobody is
// still awaited, and times out an open one nobody is left in. Nothing changed: nothing is written.
func (s *Service) presence(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) error {
	before := presenceKey(m)
	if err := s.markPresence(ctx, tx, th, &m); err != nil {
		return err
	}
	switch {
	case m.State == core.MeetingGathering && gathered(m):
		return s.openMeeting(ctx, tx, th, m)
	case m.State != core.MeetingGathering && len(m.Present()) == 0:
		return s.closeMeeting(ctx, tx, th, m, core.MeetingTimeout, &core.MeetingResult{Reason: "所有参会者都离开了"})
	case m.State != core.MeetingGathering:
		if err := s.replaceRoles(ctx, tx, th, &m); err != nil {
			return err
		}
	}
	if presenceKey(m) == before {
		return nil
	}
	return s.saveMeeting(ctx, tx, th, m)
}

func (s *Service) markPresence(ctx context.Context, tx *core.Tx, th core.Thread, m *core.Meeting) error {
	running, err := s.runningAttendees(ctx, tx, *m)
	if err != nil {
		return err
	}
	for i := range m.Participants {
		a := &m.Participants[i]
		switch {
		case running[a.Name]:
			a.State = core.AttendeePresent
		case a.State == core.AttendeePresent:
			a.State = core.AttendeeLeft
		case a.State == core.AttendeeWaiting:
			active, err := s.memberActive(ctx, tx, th, a.Name)
			if err != nil {
				return err
			}
			if !active {
				a.State = core.AttendeeAbsent // retired after the meeting was called: its task is kept for nobody
			}
		}
	}
	return nil
}

// gathered: somebody came and nobody is still awaited (every other attendee is absent).
func gathered(m core.Meeting) bool {
	return len(m.Present()) > 0 && m.RestAbsent()
}

// presenceKey is what presence may change: the meeting's state, its roles and who is there.
func presenceKey(m core.Meeting) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%s|%s", m.State, m.Writer.Name, m.Host.Name)
	for _, a := range m.Participants {
		fmt.Fprintf(&b, "|%s=%s", a.Name, a.State)
	}
	return b.String()
}

// saveMeeting stores the meeting and updates its view and card.
func (s *Service) saveMeeting(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) error {
	if err := core.SaveMeeting(ctx, tx, m); err != nil {
		return err
	}
	return s.meetingChanged(ctx, tx, th, m)
}

func (s *Service) runningAttendees(ctx context.Context, tx *core.Tx, m core.Meeting) (map[string]bool, error) {
	out := map[string]bool{}
	for _, a := range m.Participants {
		if a.TaskID == "" {
			continue
		}
		t, err := core.TaskByID(ctx, tx, m.ConversationID, a.TaskID)
		if err != nil {
			return nil, err
		}
		out[a.Name] = t.Status == "running" || t.Status == "blocked"
	}
	return out, nil
}

// replaceRoles hands the writer's or host's part to the first present attendee when its holder
// is not there, and tells everybody (§5.6).
func (s *Service) replaceRoles(ctx context.Context, tx *core.Tx, th core.Thread, m *core.Meeting) error {
	present := m.Present()
	if len(present) == 0 {
		return nil
	}
	var moved []string
	for _, r := range []struct {
		p    *core.Person
		name string
	}{{&m.Writer, "执笔人"}, {&m.Host, "主持人"}} {
		if r.p.Name == core.HostLead || contains(present, r.p.Name) {
			continue
		}
		moved = append(moved, fmt.Sprintf("%s由 %s 换成 %s", r.name, orText(r.p.Name, "（无）"), present[0]))
		*r.p = core.Person{Name: present[0]}
	}
	if len(moved) == 0 {
		return nil
	}
	text := fmt.Sprintf("[Meeting %s] %s（原来的不在场）。", m.ID, strings.Join(moved, "，"))
	if err := s.toMeeting(ctx, tx, th, *m, "", text); err != nil {
		return err
	}
	return s.meetingLeadNote(ctx, tx, th, *m, "", text)
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// openMeeting starts the talk with whoever is present: the others are absent; the clock starts.
func (s *Service) openMeeting(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) error {
	now := time.Now().UTC()
	deadline := now.Add(time.Duration(m.MaxMinutes) * time.Minute)
	m.State, m.OpenedAt, m.Deadline, m.LastSaidAt = core.MeetingOpen, &now, &deadline, &now
	var absent []string
	for i := range m.Participants {
		if a := &m.Participants[i]; a.State != core.AttendeePresent {
			a.State = core.AttendeeAbsent
			absent = append(absent, a.Name)
		}
	}
	if err := s.replaceRoles(ctx, tx, th, &m); err != nil {
		return err
	}
	if err := core.SaveMeeting(ctx, tx, m); err != nil {
		return err
	}
	if err := s.toMeeting(ctx, tx, th, m, "", openingText(m)); err != nil {
		return err
	}
	if err := s.meetingChanged(ctx, tx, th, m); err != nil {
		return err
	}
	text := fmt.Sprintf("[Meeting %s · 开会] 到场：%s", m.ID, strings.Join(m.Present(), "、"))
	if len(absent) > 0 {
		text += "；缺席：" + strings.Join(absent, "、")
	}
	return s.meetingLeadNote(ctx, tx, th, m, "", text)
}

func openingText(m core.Meeting) string {
	if m.Solo() {
		return fmt.Sprintf("[Meeting %s · 开会] 单人收尾：你同时是执笔人和主持人，直接给出结果并调用 end_meeting(meeting_id=%q, …)。", m.ID, m.ID)
	}
	return fmt.Sprintf("[Meeting %s · 开会] 到场：%s。建议顺序：第一轮按参会者顺序各自陈述评审，执笔人（%s）最后；之后自由讨论；"+
		"最后执笔人用 send_message(to=\"meeting\") 给出完整结果，主持人（%s）确认后调用 end_meeting。会议在 %s 截止。",
		m.ID, strings.Join(m.Present(), "、"), m.Writer.Name, hostName(m.Host), m.Deadline.Format("15:04 MST"))
}

// sendTranscript gives a late attendee the talk so far.
func (s *Service) sendTranscript(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting, name string) error {
	mail, err := core.MeetingMail(ctx, tx, th.ID, m.ID)
	if err != nil || len(mail) == 0 {
		return err
	}
	e, err := core.EmployeeByName(ctx, tx, th.ProjectID, &th.ID, name)
	if err != nil {
		return ignoreMissing(err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Meeting %s · 目前的记录]\n", m.ID)
	for _, x := range mail {
		fmt.Fprintf(&b, "- %s %s：%s\n", x.CreatedAt.UTC().Format("15:04"), x.Sender, x.Body)
	}
	return s.pushMail(ctx, tx, e, b.String(), nil, "next", true) // the attendees' talk
}

// cancelMeeting ends a meeting as cancelled (the lead, a cancelled meeting task, nobody left).
func (s *Service) cancelMeeting(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting, reason string) error {
	return s.closeMeeting(ctx, tx, th, m, core.MeetingCancelled, &core.MeetingResult{Reason: reason})
}

// closeMeeting ends a meeting (§5.8): the review record, the meeting tasks (done, or cancelled
// with the meeting), the card, the landing of a confirmed result and the lead's note, all in the
// caller's transaction. The meeting's final state is stored first, so the meeting tasks ending
// below do not come back here.
func (s *Service) closeMeeting(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting, state string, res *core.MeetingResult) error {
	talked := m.OpenedAt != nil // cancelled before it opened: no (empty) record
	m.State, m.Result = state, res
	if err := core.SaveMeeting(ctx, tx, m); err != nil {
		return err
	}
	if talked {
		id, err := s.publishRecord(ctx, tx, th, m)
		if err != nil {
			return err
		}
		m.RecordID = id
	}
	if state == core.MeetingDone {
		if err := s.land(ctx, tx, th, &m); err != nil {
			return err
		}
	}
	if err := core.SaveMeeting(ctx, tx, m); err != nil {
		return err
	}
	if err := s.endAttendance(ctx, tx, th, m); err != nil {
		return err
	}
	if err := s.meetingChanged(ctx, tx, th, m); err != nil {
		return err
	}
	return s.meetingLeadNote(ctx, tx, th, m, "", endText(th, m))
}

// endAttendance ends the meeting tasks: cancelled with a cancelled meeting (their members are
// told to stop), else done (the host's with the conclusion), their members told the meeting ended.
func (s *Service) endAttendance(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) error {
	for _, a := range m.Participants {
		if a.TaskID == "" {
			continue
		}
		task, err := core.LockTask(ctx, tx, th.ID, a.TaskID)
		if err != nil {
			return err
		}
		if task.Finished() {
			continue
		}
		if m.State == core.MeetingCancelled {
			if _, err := s.sched.Cancel(ctx, tx, task, fmt.Sprintf("会议 %s 已取消（%s）。", m.ID, m.Result.Reason)); err != nil {
				return err
			}
			continue
		}
		if err := s.attendanceDone(ctx, tx, th, m, task); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) attendanceDone(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting, task core.Task) error {
	summary := fmt.Sprintf("会议 %s 已结束（%s）", m.ID, m.State)
	if task.Assignee == m.Host.Name && m.Result.Conclusion != "" {
		summary = m.Result.Conclusion
	}
	worker := task.ClaimedBy
	task, err := core.UpdateTask(ctx, tx, task, map[string]any{"summary": summary})
	if err != nil {
		return err
	}
	if _, err := s.sched.Finish(ctx, tx, task, "done"); err != nil || worker == "" || task.Status != "running" {
		return err
	}
	e, err := core.EmployeeByName(ctx, tx, th.ProjectID, &th.ID, worker)
	if err != nil {
		return ignoreMissing(err)
	}
	text := fmt.Sprintf("[Meeting %s · %s] 会议已结束，参会任务 %s 已由平台完成，不用调用 complete_task。", m.ID, m.State, task.ID)
	_, err = s.orch.Deliver(ctx, tx, e, orchestrator.Delivery{Text: text, Kind: "system", Priority: "next", Event: meetingEvent(m)})
	return err
}

func endText(th core.Thread, m core.Meeting) string {
	r := m.Result
	record := orText(m.RecordID, "none")
	entries := fmt.Sprintf("you can start a new meeting, assign_task(target_branch=%q, …) to land from the record, or drop_group(meeting_id=%q)",
		PanelBranch(th.No, m.ID), m.ID)
	switch m.State {
	case core.MeetingCancelled:
		return fmt.Sprintf("[Meeting %s cancelled] %s; record %s; candidates not absorbed yet: %s.", m.ID, r.Reason, record, entries)
	case core.MeetingTimeout:
		return fmt.Sprintf("[Meeting %s timeout] %s; record %s; candidates not absorbed yet: %s.", m.ID, orText(r.Reason, "未收尾"), record, entries)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[Meeting %s done] %s", m.ID, clipText(r.Conclusion, 300))
	if r.Base != "" {
		fmt.Fprintf(&b, "; base %s", r.Base)
	}
	if len(r.Adopt) > 0 {
		adopt := make([]string, len(r.Adopt))
		for i, a := range r.Adopt {
			adopt[i] = a.From + ": " + a.What
		}
		fmt.Fprintf(&b, "; adopt %s", strings.Join(adopt, ", "))
	}
	fmt.Fprintf(&b, "; disputes %d; record %s", len(r.Disputes), record)
	switch {
	case r.LandingTask != "":
		fmt.Fprintf(&b, "; panel branch %s (being created); landing task %s assigned to %s.", r.PanelBranch, r.LandingTask, m.Lander)
	case r.Synth == "none" && r.Reason != "":
		fmt.Fprintf(&b, "; nothing is kept, but %s; drop_group the groups yourself.", r.Reason)
	case r.Synth == "none":
		b.WriteString("; nothing is kept: the candidates are absorbed without changes.")
	case r.Reason != "":
		fmt.Fprintf(&b, "; %s; assign the landing task yourself with target_branch=%q.", r.Reason, PanelBranch(th.No, m.ID))
	default:
		fmt.Fprintf(&b, "; assign the landing task with target_branch=%q when the candidates are code.", PanelBranch(th.No, m.ID))
	}
	return b.String()
}

func clipText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// land assigns the landing task of a confirmed result when a lander was named (§5.8 step 4):
// on the panel branch, inserted in end_meeting's transaction (the branch itself is S4's, after
// the commit). synth=none keeps nothing: the empty absorb is S4's (Panels.Drop).
func (s *Service) land(ctx context.Context, tx *core.Tx, th core.Thread, m *core.Meeting) error {
	if m.Result.Synth == "none" {
		if s.Panels == nil {
			return nil
		}
		err := s.Panels.Drop(ctx, tx, th, *m)
		if errors.Is(err, scheduler.ErrGroupRule) { // the result stands: the lead drops the groups (endText says why)
			m.Result.Reason = fmt.Sprintf("候选没能自动放弃：%v", err)
			return nil
		}
		return err
	}
	if m.Lander == "" {
		return nil
	}
	branch, err := s.landingBranch(ctx, tx, th, *m)
	if errors.Is(err, scheduler.ErrGroupRule) { // the result stands: the lead lands it (endText says why)
		m.Result.Reason = fmt.Sprintf("落地任务没能自动派给 %s：%v", m.Lander, err)
		return nil
	}
	if err != nil || branch == "" {
		return err
	}
	text, err := s.landingBrief(ctx, tx, th, *m, branch)
	if err != nil {
		return err
	}
	main := ""
	if m.MainTaskID != nil {
		main = *m.MainTaskID
	}
	var task core.Task
	err = tx.Savepoint(ctx, func(sub *core.Tx) error {
		var err error
		task, _, err = s.sched.Assign(ctx, sub, scheduler.Assignment{Thread: th, Assignee: m.Lander, Instruction: text, Main: main,
			Kind: "work", CreatedBy: "lead", TargetBranch: branch})
		return err
	})
	if err != nil {
		// The result stands: the lead assigns the landing task instead (endText says why).
		s.log.Warn("assign meeting landing task", "thread_id", th.ID, "meeting", m.ID, "lander", m.Lander, "err", err)
		m.Result.Reason = fmt.Sprintf("落地任务没能自动派给 %s：%v", m.Lander, err)
		return nil
	}
	m.Result.LandingTask, m.Result.PanelBranch = task.ID, branch
	if s.Panels == nil {
		return nil
	}
	return s.Panels.Landing(ctx, tx, th, *m, task)
}

func (s *Service) landingBranch(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) (string, error) {
	if s.Panels != nil {
		return s.Panels.LandingBranch(ctx, tx, th, m)
	}
	if !s.orch.HasRepo(ctx, th.ProjectID) {
		return "", nil
	}
	return PanelBranch(th.No, m.ID), nil
}

// meetingChanged emits the meeting's view and keeps its chat card (one per meeting) up to date.
func (s *Service) meetingChanged(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) error {
	view, carded, err := tx.MeetingChanged(ctx, th, m)
	if err != nil || carded {
		return err
	}
	msg, err := core.InsertMessage(ctx, tx, core.NewMessage{ConversationID: th.ID, Role: "system", Author: "platform",
		Kind: core.CardMeeting, Content: core.MeetingCardText(m), Meta: map[string]any{"meeting_id": m.ID, "meeting": view}})
	if err != nil {
		return err
	}
	return tx.EmitMessage(ctx, th.ProjectID, &th.ID, msg)
}

// meetingLeadNote tells the lead; key (when set) makes it a once-only note.
func (s *Service) meetingLeadNote(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting, key, text string) error {
	lead, err := core.Lead(ctx, tx, th.ID)
	if err != nil {
		return ignoreMissing(err)
	}
	return s.meetingNote(ctx, tx, th, lead, m, key, text)
}

// meetingNote delivers a platform note about the meeting, recorded in the thread with
// meta.meeting_note when key is set (core.MeetingNoted finds it).
func (s *Service) meetingNote(ctx context.Context, tx *core.Tx, th core.Thread, to core.Employee, m core.Meeting, key, text string) error {
	meta := map[string]any{"to": to.Name, "meeting_id": m.ID}
	if key != "" {
		meta["meeting_note"] = key
	}
	priority := "next" // an attendee hears it at once; the lead after its turn, as its other notes
	if to.Tier == "lead" && m.Host.Name != core.HostLead {
		priority = "later"
	}
	_, err := s.orch.Deliver(ctx, tx, to, orchestrator.Delivery{Text: text, Kind: "system", Priority: priority,
		Record: core.EventRecord(th.ID, text, *meetingEvent(m), meta)})
	return err
}

// meetingEvent is the system event of a meeting note: titled with the meeting's topic, its state.
func meetingEvent(m core.Meeting) *core.SystemEvent {
	return &core.SystemEvent{Type: core.EventMeeting, Title: m.ID + " " + m.Topic, Status: string(m.State),
		Ref: &core.SystemEventRef{MeetingID: m.ID}}
}

// SweepMeetings runs the meetings' clock (§5.6, §5.7): gathering past gather_min, the silence
// and five-minute reminders, the deadline, the grace and the timeout. It returns how many
// meetings it looked at.
func (s *Service) SweepMeetings(ctx context.Context) (string, error) {
	keys, err := core.TalkingMeetings(ctx, s.core.Pool)
	if err != nil || len(keys) == 0 {
		return "", err
	}
	for _, k := range keys {
		err := s.core.InTx(ctx, func(tx *core.Tx) error { return s.tick(ctx, tx, k, time.Now().UTC()) })
		if err != nil && ctx.Err() == nil {
			s.log.Warn("meeting sweep", "thread_id", k.ConversationID, "meeting", k.ID, "err", err)
		}
	}
	return fmt.Sprintf("检查了 %d 个会议", len(keys)), nil
}

func (s *Service) tick(ctx context.Context, tx *core.Tx, k core.MeetingKey, now time.Time) error {
	th, m, err := s.lockMeeting(ctx, tx, k.ConversationID, k.ID)
	if err != nil || !m.Live() {
		return ignoreMissing(err)
	}
	if slices.Contains([]string{"done", "failed", "archived"}, th.Status) {
		return s.cancelMeeting(ctx, tx, th, m, "讨论串已结束")
	}
	if !th.Active() || !m.Talking() || m.Deadline == nil {
		return nil // a paused thread's meetings wait for it
	}
	switch m.State {
	case core.MeetingGathering:
		return s.tickGathering(ctx, tx, th, m, now)
	case core.MeetingOpen:
		return s.tickOpen(ctx, tx, th, m, now)
	}
	if now.After(m.Deadline.Add(MeetingGrace)) {
		return s.closeMeeting(ctx, tx, th, m, core.MeetingTimeout, &core.MeetingResult{Reason: "截止后宽限期内没有收尾"})
	}
	return s.presence(ctx, tx, th, m)
}

// tickGathering opens a meeting past gather_min with two attendees there (or one, with every
// other one absent); with fewer it tells the lead once and keeps waiting (§5.6).
func (s *Service) tickGathering(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting, now time.Time) error {
	if now.Before(*m.Deadline) {
		return s.presence(ctx, tx, th, m)
	}
	before := presenceKey(m)
	if err := s.markPresence(ctx, tx, th, &m); err != nil {
		return err
	}
	if n := len(m.Present()); n >= 2 || gathered(m) {
		return s.openMeeting(ctx, tx, th, m)
	}
	if presenceKey(m) != before {
		if err := s.saveMeeting(ctx, tx, th, m); err != nil {
			return err
		}
	}
	key := m.ID + ":gather"
	if noted, err := core.MeetingNoted(ctx, tx, th.ID, key); err != nil || noted {
		return err
	}
	why, err := s.missingWhy(ctx, tx, th, m)
	if err != nil {
		return err
	}
	text := fmt.Sprintf("[Meeting %s · 凑不齐] 等了 %d 分钟，到场不足 2 人：%s。可以继续等、end_meeting(meeting_id=%q, cancel=true) 取消，或换人重开。",
		m.ID, m.GatherMin, why, m.ID)
	return s.meetingLeadNote(ctx, tx, th, m, key, text)
}

// missingWhy says where each attendee that is not there is.
func (s *Service) missingWhy(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) (string, error) {
	var parts []string
	for _, a := range m.Participants {
		if a.State == core.AttendeePresent {
			continue
		}
		e, err := core.EmployeeByName(ctx, tx, th.ProjectID, &th.ID, a.Name)
		switch {
		case errors.Is(err, core.ErrNotFound) || (err == nil && !e.Active):
			parts = append(parts, a.Name+" 已退编")
		case err != nil:
			return "", err
		default:
			parts = append(parts, a.Name+" "+s.whereIs(ctx, tx, e))
		}
	}
	return strings.Join(parts, "，"), nil
}

func (s *Service) whereIs(ctx context.Context, tx *core.Tx, e core.Employee) string {
	if e.NodeID == nil || !s.gw.Online(*e.NodeID) {
		return "离线"
	}
	if t, err := core.CurrentTaskOf(ctx, tx, e); err == nil {
		if th, err := core.ThreadByID(ctx, tx, t.ConversationID); err == nil {
			return fmt.Sprintf("在 #%d 忙 %s", th.No, t.ID)
		}
	}
	return "还没开始参会任务"
}

// tickOpen: presence; past the deadline only the writer and host speak (closing); five minutes
// before it everybody is reminded once; after MeetingIdleAfter of silence the writer and host are
// reminded once per silence.
func (s *Service) tickOpen(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting, now time.Time) error {
	switch {
	case !now.Before(*m.Deadline):
		m.State = core.MeetingClosing
		if err := s.saveMeeting(ctx, tx, th, m); err != nil {
			return err
		}
		if err := s.remind(ctx, tx, th, m, m.ID+":closing", []string{m.Writer.Name, m.Host.Name},
			fmt.Sprintf("[Meeting %s · 时间到] 现在只有执笔人和主持人能发言：请执笔人给出结果、主持人确认后 end_meeting；%d 分钟内不收尾会议按超时结束。",
				m.ID, int(MeetingGrace.Minutes()))); err != nil {
			return err
		}
	case now.After(m.Deadline.Add(-MeetingWarnBefore)):
		if err := s.remind(ctx, tx, th, m, m.ID+":warn", m.Present(),
			fmt.Sprintf("[Meeting %s · 还剩 5 分钟] 请执笔人给出结果。", m.ID)); err != nil {
			return err
		}
	}
	if m.LastSaidAt != nil && now.Sub(*m.LastSaidAt) >= MeetingIdleAfter {
		key := fmt.Sprintf("%s:idle:%d", m.ID, m.LastSaidAt.Unix())
		if err := s.remind(ctx, tx, th, m, key, []string{m.Writer.Name, m.Host.Name},
			fmt.Sprintf("[Meeting %s · 冷场] 已经 %d 分钟没人发言，执笔人请给出结果，或者点名请人回应。", m.ID, int(MeetingIdleAfter.Minutes()))); err != nil {
			return err
		}
	}
	return s.presence(ctx, tx, th, m)
}

// remind sends a once-only reminder (key) to the named attendees (the lead for host "lead").
func (s *Service) remind(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting, key string, names []string, text string) error {
	if noted, err := core.MeetingNoted(ctx, tx, th.ID, key); err != nil || noted {
		return err
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] || name == "" {
			continue
		}
		seen[name] = true
		e, err := s.recipient(ctx, tx, th, core.Employee{}, name)
		if err != nil {
			return ignoreUser(err)
		}
		if err := s.meetingNote(ctx, tx, th, e, m, key, text); err != nil {
			return err
		}
	}
	return nil
}

func ignoreUser(err error) error {
	if _, ok := err.(userError); ok {
		return nil
	}
	return err
}
