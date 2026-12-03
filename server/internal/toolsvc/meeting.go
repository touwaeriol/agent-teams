package toolsvc

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// The meeting tools (#93 design §5): start_meeting (lead), end_meeting (the host submits the
// result; the lead may cancel) and send_message(to="meeting"). The meeting's life in between is
// in meeting_flow.go.

// Meeting limits (§5.4, §5.7).
const (
	meetingSayMax     = 4000 // runes per message
	defaultMaxMinutes = 30
	defaultMaxTurns   = 4
	defaultGatherMin  = 15
)

// startMeetingInput is start_meeting's arguments (participants, writer and host are a name or
// {"task":…}; the schema has checked the shapes and bounds).
type startMeetingInput struct {
	Topic        string            `json:"topic"`
	Main         string            `json:"main"`
	Participants []core.Person     `json:"participants"`
	Writer       *core.Person      `json:"writer"`
	Host         *core.Person      `json:"host"`
	Lander       string            `json:"lander"`
	WaitFor      []string          `json:"wait_for"`
	Refs         []core.MeetingRef `json:"refs"`
	MaxMinutes   int               `json:"max_minutes"`
	MaxTurns     int               `json:"max_turns"`
	GatherMin    int               `json:"gather_min"`
}

func (s *Service) startMeeting(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in startMeetingInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	m, err := s.newMeeting(ctx, tx, t, c.emp(), in)
	if err != nil {
		return Result{}, err
	}
	if err := core.LockProject(ctx, tx, t.ProjectID); err != nil {
		return Result{}, err
	}
	if m, err = core.InsertMeeting(ctx, tx, m); err != nil {
		return Result{}, err
	}
	if err := s.meetingChanged(ctx, tx, t, m); err != nil {
		return Result{}, err
	}
	if err := s.checkMeetings(ctx, tx, t.ID); err != nil {
		return Result{}, err
	}
	if m, err = core.MeetingByID(ctx, tx, t.ID, m.ID); err != nil {
		return Result{}, err
	}
	text := fmt.Sprintf("started meeting %s (%s). It gathers once every wait_for task has ended; the host ends it with end_meeting, "+
		"you may cancel it with end_meeting(meeting_id=%q, cancel=true).", m.ID, m.State, m.ID)
	return okJSON(text, protocol.StartMeetingResult{MeetingID: protocol.MeetingID(m.ID), State: protocol.MeetingState(m.State)}), nil
}

// newMeeting checks start_meeting's arguments against the thread (§5.3) and fills the defaults.
func (s *Service) newMeeting(ctx context.Context, tx *core.Tx, t core.Thread, lead core.Employee, in startMeetingInput) (core.Meeting, error) {
	main, err := core.MainTaskByTitle(ctx, tx, t.ID, in.Main)
	if err != nil {
		return core.Meeting{}, refuse("the plan has no step %q (update_plan first)", in.Main)
	}
	if err := s.checkMeetingTasks(ctx, tx, t, in); err != nil {
		return core.Meeting{}, err
	}
	team, err := core.ThreadTeam(ctx, tx, t)
	if err != nil {
		return core.Meeting{}, err
	}
	attendees, err := meetingAttendees(in, team)
	if err != nil {
		return core.Meeting{}, err
	}
	writer := attendees[0].Spec
	if in.Writer != nil {
		writer = *in.Writer
	}
	host := writer
	if in.Host != nil {
		host = *in.Host
	}
	if !attends(attendees, writer) {
		return core.Meeting{}, refuse("the writer must be one of the participants")
	}
	if !attends(attendees, host) && host != (core.Person{Name: core.HostLead}) {
		return core.Meeting{}, refuse("the host must be one of the participants, or \"lead\"")
	}
	if in.Lander != "" && !slices.ContainsFunc(team, func(e core.Employee) bool {
		return writes(e) && (e.Name == in.Lander || e.Role == in.Lander)
	}) {
		return core.Meeting{}, refuse("lander %q is no member or role of this thread that writes code (read-only roles cannot land)", in.Lander)
	}
	return core.Meeting{ConversationID: t.ID, Topic: strings.TrimSpace(in.Topic), MainTaskID: &main.ID, Refs: in.Refs,
		WaitFor: in.WaitFor, Participants: attendees, Writer: writer, Host: host, Lander: in.Lander,
		MaxMinutes: orInt(in.MaxMinutes, defaultMaxMinutes), MaxTurns: orInt(in.MaxTurns, defaultMaxTurns),
		GatherMin: orInt(in.GatherMin, defaultGatherMin), CreatedBy: lead.Name}, nil
}

// checkMeetingTasks: the ref and wait_for tasks are the thread's.
func (s *Service) checkMeetingTasks(ctx context.Context, tx *core.Tx, t core.Thread, in startMeetingInput) error {
	ids := slices.Clone(in.WaitFor)
	for _, r := range in.Refs {
		if r.Task != "" {
			ids = append(ids, r.Task)
		}
	}
	for _, id := range ids {
		if _, err := core.TaskByID(ctx, tx, t.ID, id); err != nil {
			return refuse("this thread has no task %s", id)
		}
	}
	return nil
}

// meetingAttendees: a named participant is a member of the thread's team; {"task":"tX"} needs tX
// in wait_for (it has a worker, or has dropped, once the meeting is ready).
func meetingAttendees(in startMeetingInput, team []core.Employee) ([]core.Attendee, error) {
	out := make([]core.Attendee, 0, len(in.Participants))
	for _, p := range in.Participants {
		switch {
		case p.Task != "" && !slices.Contains(in.WaitFor, p.Task):
			return nil, refuse("participant {\"task\":%q} needs %s in wait_for", p.Task, p.Task)
		case p.Task == "" && !slices.ContainsFunc(team, func(e core.Employee) bool { return e.Tier == "member" && e.Name == p.Name }):
			return nil, refuse("participant %q is no member of this thread (name a member, or {\"task\":…})", p.Name)
		case attends(out, p):
			return nil, refuse("participant %s is named twice", label(p))
		}
		out = append(out, core.Attendee{Spec: p})
	}
	return out, nil
}

// writes reports whether the employee is a member of a role that writes (not read-only).
func writes(e core.Employee) bool {
	return e.Tier == "member" && (e.Spec.ReadOnly == nil || !*e.Spec.ReadOnly)
}

func attends(list []core.Attendee, p core.Person) bool {
	return slices.ContainsFunc(list, func(a core.Attendee) bool { return a.Spec == p })
}

func label(p core.Person) string {
	if p.Task != "" {
		return p.Task
	}
	return p.Name
}

func orInt(v, d int) int {
	if v == 0 {
		return d
	}
	return v
}

// endMeeting: the lead cancels (cancel=true); the host submits the result the writer gave.
func (s *Service) endMeeting(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.EndMeetingInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if err := core.LockProject(ctx, tx, t.ProjectID); err != nil {
		return Result{}, err
	}
	m, err := core.LockMeeting(ctx, tx, t.ID, string(in.MeetingID))
	if err != nil {
		return Result{}, refuse("this thread has no meeting %s", in.MeetingID)
	}
	if !m.Live() {
		return Result{}, refuse("meeting %s has already ended (%s)", m.ID, m.State)
	}
	if in.Cancel != nil && *in.Cancel {
		if c.emp().Tier != "lead" {
			return Result{}, refuse("only the lead may cancel a meeting")
		}
		if in.Conclusion != nil || in.Synth != nil {
			return Result{}, refuse("cancel=true ends the meeting without a result: leave conclusion and synth out")
		}
		return okText("cancelled " + m.ID), s.cancelMeeting(ctx, tx, t, m, "组长取消："+orText(deref(in.Reason), "未说明原因"))
	}
	if err := checkHost(m, c.emp()); err != nil {
		return Result{}, err
	}
	if in.Conclusion == nil || in.Synth == nil || in.Disputes == nil {
		return Result{}, refuse("end_meeting needs conclusion, synth and disputes ([] when none), or cancel=true (lead only)")
	}
	res := resultOf(in)
	if err := s.closeMeeting(ctx, tx, t, m, core.MeetingDone, res); err != nil {
		return Result{}, err
	}
	m, err = core.MeetingByID(ctx, tx, t.ID, m.ID)
	if err != nil {
		return Result{}, err
	}
	return okText(fmt.Sprintf("meeting %s ended; record %s%s", m.ID, orText(m.RecordID, "(not saved)"), landingNote(m.Result))), nil
}

// checkHost: only the current host submits, once the meeting talks, and (unless it is past its
// deadline or one attendee closes alone) after every present attendee has spoken (§5.7).
func checkHost(m core.Meeting, e core.Employee) error {
	host := m.Host.Name == e.Name || (m.Host.Name == core.HostLead && e.Tier == "lead")
	switch {
	case !host:
		return refuse("only the host (%s) ends the meeting: the writer posts the result in the meeting and the host confirms it", m.Host.Name)
	case m.State != core.MeetingOpen && m.State != core.MeetingClosing:
		return refuse("meeting %s has not opened yet (%s)", m.ID, m.State)
	case m.State == core.MeetingClosing || m.Solo():
		return nil
	}
	var silent []string
	for _, a := range m.Participants {
		if a.State == core.AttendeePresent && a.Said == 0 {
			silent = append(silent, a.Name)
		}
	}
	if len(silent) > 0 {
		return refuse("%s have not spoken yet: every attendee speaks at least once before the meeting ends", strings.Join(silent, ", "))
	}
	return nil
}

func resultOf(in protocol.EndMeetingInput) *core.MeetingResult {
	r := &core.MeetingResult{Conclusion: deref(in.Conclusion), Base: deref(in.Base), Disputes: in.Disputes}
	if in.Synth != nil {
		r.Synth = string(*in.Synth)
	}
	for _, c := range in.Candidates {
		r.Candidates = append(r.Candidates, core.MeetingCandidate{Ref: c.Ref, Label: deref(c.Label), Pros: deref(c.Pros), Cons: deref(c.Cons), Score: c.Score})
	}
	for _, a := range in.Adopt {
		r.Adopt = append(r.Adopt, core.MeetingAdopt{From: a.From, What: a.What})
	}
	return r
}

func landingNote(r *core.MeetingResult) string {
	if r == nil || r.LandingTask == "" {
		return ""
	}
	return fmt.Sprintf("; landing task %s on %s", r.LandingTask, r.PanelBranch)
}

func orText(v, d string) string {
	if strings.TrimSpace(v) == "" {
		return d
	}
	return v
}

// meetingTarget reports send_message's to naming a meeting: "meeting" (the caller's) or "meeting:<id>".
func meetingTarget(to string) (string, bool) {
	if to == "meeting" {
		return "", true
	}
	id, ok := strings.CutPrefix(to, "meeting:")
	return id, ok
}

// say posts a message to a meeting and fans it out to the other present attendees (and the lead
// when it hosts) at once (§5.4).
func (s *Service) say(ctx context.Context, tx *core.Tx, c *call, t core.Thread, id, text string) (Result, error) {
	if n := len([]rune(text)); n > meetingSayMax {
		return Result{}, refuse("a meeting message is at most %d characters (this one has %d)", meetingSayMax, n)
	}
	if err := core.LockProject(ctx, tx, t.ProjectID); err != nil {
		return Result{}, err
	}
	m, err := s.meetingOf(ctx, tx, t, c.emp(), id)
	if err != nil {
		return Result{}, err
	}
	me := c.emp().Name
	if err := mayTalk(m, c.emp()); err != nil {
		return Result{}, err
	}
	if a, ok := m.Attendee(me); ok {
		a.Said++
	}
	now := time.Now().UTC()
	m.LastSaidAt = &now
	if err := core.SaveMeeting(ctx, tx, m); err != nil {
		return Result{}, err
	}
	if err := s.mail(ctx, tx, t, me, core.MeetingMailTo(m.ID), text); err != nil {
		return Result{}, err
	}
	head := fmt.Sprintf("[Meeting %s · %s]\n", m.ID, me)
	if err := s.toMeeting(ctx, tx, t, m, me, head+text); err != nil {
		return Result{}, err
	}
	return okText(fmt.Sprintf("said in %s%s", m.ID, turnsLeft(m, me))), s.meetingChanged(ctx, tx, t, m)
}

// meetingOf locks the meeting a message goes to: the one named, else the caller's only live one.
func (s *Service) meetingOf(ctx context.Context, tx *core.Tx, t core.Thread, e core.Employee, id string) (core.Meeting, error) {
	if id != "" {
		m, err := core.LockMeeting(ctx, tx, t.ID, id)
		if err != nil {
			return m, refuse("this thread has no meeting %s", id)
		}
		return m, nil
	}
	live, err := core.LiveMeetingsOf(ctx, tx, t.ID, e)
	if err != nil {
		return core.Meeting{}, err
	}
	switch len(live) {
	case 0:
		return core.Meeting{}, refuse("you attend no meeting now")
	case 1:
		return core.LockMeeting(ctx, tx, t.ID, live[0].ID)
	}
	ids := make([]string, len(live))
	for i, m := range live {
		ids[i] = "meeting:" + m.ID
	}
	return core.Meeting{}, refuse("you attend several meetings: write to=%s", strings.Join(ids, " or "))
}

// mayTalk: the meeting is open (closing: only the writer and the host), the caller attends and is
// present (or is the lead), and has messages left.
func mayTalk(m core.Meeting, e core.Employee) error {
	a, attendee := m.Attendee(e.Name)
	switch {
	case m.State != core.MeetingOpen && m.State != core.MeetingClosing:
		return refuse("meeting %s is %s: messages go in once it opens", m.ID, m.State)
	case e.Tier == "lead":
		return nil
	case !attendee:
		return refuse("you do not attend meeting %s", m.ID)
	case a.State == core.AttendeeAbsent || a.State == core.AttendeeLeft:
		return refuse("you are %s in meeting %s: only present attendees speak", a.State, m.ID)
	case m.State == core.MeetingClosing && !m.Speaks(e.Name):
		return refuse("meeting %s is past its time: only the writer (%s) and the host (%s) speak now", m.ID, m.Writer.Name, m.Host.Name)
	case !m.Speaks(e.Name) && a.Said >= m.MaxTurns:
		return refuse("you have used your %d messages: wait for the host to close the meeting", m.MaxTurns)
	}
	return nil
}

func turnsLeft(m core.Meeting, name string) string {
	a, ok := m.Attendee(name)
	if !ok || m.Speaks(name) {
		return ""
	}
	return fmt.Sprintf(" (%d of %d messages left)", max(m.MaxTurns-a.Said, 0), m.MaxTurns)
}

// toMeeting pushes text to every present attendee but the sender, and to the lead when it hosts.
// An attendee's talk (sender set) is someone's words; the platform's (sender "") a meeting event.
func (s *Service) toMeeting(ctx context.Context, tx *core.Tx, t core.Thread, m core.Meeting, sender, text string) error {
	to := m.Present()
	if m.Host.Name == core.HostLead {
		to = append(to, core.HostLead)
	}
	for _, name := range to {
		if name == sender || (name == core.HostLead && sender == core.HostLead) {
			continue
		}
		e, err := s.recipient(ctx, tx, t, core.Employee{}, name)
		if err != nil {
			return err
		}
		if e.Tier == "lead" && sender == e.Name {
			continue
		}
		if err := s.pushMail(ctx, tx, e, text, nil, "next", sender != ""); err != nil {
			return err
		}
	}
	return nil
}
