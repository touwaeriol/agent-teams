package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"gorm.io/gorm"
)

// Live review meetings (#93 design §5): one at_meetings row per meeting, one kind=meeting task per
// attendee. A meeting waits (waiting) for its wait_for tasks, gathers its attendees (gathering),
// talks (open), past its deadline lets only the writer and host speak (closing), and ends done,
// cancelled or timeout.

// Meeting states.
const (
	MeetingWaiting   = "waiting"
	MeetingGathering = "gathering"
	MeetingOpen      = "open"
	MeetingClosing   = "closing"
	MeetingDone      = "done"
	MeetingCancelled = "cancelled"
	MeetingTimeout   = "timeout"
)

// Attendee states.
const (
	AttendeeWaiting = "waiting" // its meeting task is not running yet
	AttendeePresent = "present"
	AttendeeLeft    = "left"   // was present, its session went away
	AttendeeAbsent  = "absent" // not there when the meeting opened
)

// HostLead is the host value naming the thread's lead.
const HostLead = "lead"

// Person is a member name, "lead" (host only) or {"task":"tX"}: whoever does tX, resolved when the
// meeting is ready.
type Person struct {
	Name string
	Task string
}

// MarshalJSON writes a name as a string and a task as {"task":…}.
func (p Person) MarshalJSON() ([]byte, error) {
	if p.Task != "" {
		return json.Marshal(map[string]string{"task": p.Task})
	}
	return json.Marshal(p.Name)
}

// UnmarshalJSON reads either form.
func (p *Person) UnmarshalJSON(b []byte) error {
	var name string
	if json.Unmarshal(b, &name) == nil {
		*p = Person{Name: name}
		return nil
	}
	var t struct{ Task string }
	err := json.Unmarshal(b, &t)
	*p = Person{Task: t.Task}
	return err
}

// Attendee is one participant: as given (Spec), and once the meeting is ready the member, its
// meeting task, its presence and how many messages it sent.
type Attendee struct {
	Spec   Person `json:"spec"`
	Name   string `json:"name,omitempty"`
	TaskID string `json:"task_id,omitempty"`
	State  string `json:"state,omitempty"`
	Said   int    `json:"said"`
}

// MeetingRef is a result under review: a task, a deliverable or a branch at a commit.
type MeetingRef struct {
	Task        string `json:"task,omitempty"`
	Deliverable string `json:"deliverable,omitempty"`
	Branch      string `json:"branch,omitempty"`
	SHA         string `json:"sha,omitempty"`
}

// MeetingDrop is a ref task or attendee left out when the meeting became ready, with the reason.
type MeetingDrop struct {
	Task   string `json:"task,omitempty"`
	Member string `json:"member,omitempty"`
	Reason string `json:"reason"`
}

// MeetingCandidate is the host's assessment of one candidate.
type MeetingCandidate struct {
	Ref   string   `json:"ref"`
	Label string   `json:"label,omitempty"`
	Pros  string   `json:"pros,omitempty"`
	Cons  string   `json:"cons,omitempty"`
	Score *float64 `json:"score,omitempty"`
}

// MeetingAdopt is what is taken from a candidate.
type MeetingAdopt struct {
	From string `json:"from"`
	What string `json:"what"`
}

// MeetingResult is how a meeting ended: the host's result (end_meeting), or the reason of a
// cancellation or timeout, and the landing that followed.
type MeetingResult struct {
	Conclusion  string             `json:"conclusion,omitempty"`
	Candidates  []MeetingCandidate `json:"candidates,omitempty"`
	Base        string             `json:"base,omitempty"`
	Adopt       []MeetingAdopt     `json:"adopt,omitempty"`
	Synth       string             `json:"synth,omitempty" enum:"merge,as_is,none,"`
	Disputes    []string           `json:"disputes,omitempty"`
	Reason      string             `json:"reason,omitempty"`
	LandingTask string             `json:"landing_task,omitempty"`
	PanelBranch string             `json:"panel_branch,omitempty"`
}

// Meeting is a row of at_meetings.
type Meeting struct {
	ConversationID string
	ID             string
	Topic          string
	MainTaskID     *string
	Refs           []MeetingRef  `gorm:"serializer:jsonb"`
	Dropped        []MeetingDrop `gorm:"serializer:jsonb"`
	WaitFor        []string      `gorm:"serializer:jsonb"`
	Participants   []Attendee    `gorm:"serializer:jsonb"`
	Writer         Person        `gorm:"serializer:jsonb"`
	Host           Person        `gorm:"serializer:jsonb"`
	Lander         string
	State          string
	MaxMinutes     int
	MaxTurns       int
	GatherMin      int
	// OpenedAt is when the talk began; Deadline is the end of gathering while gathering, then the
	// end of the talk; LastSaidAt the latest message (or the opening).
	OpenedAt   *time.Time
	Deadline   *time.Time
	LastSaidAt *time.Time
	Result     *MeetingResult `gorm:"serializer:jsonb"`
	RecordID   string
	CreatedBy  string
	CreatedAt  time.Time
}

// TableName is at_meetings.
func (Meeting) TableName() string { return "at_meetings" }

// Live reports a meeting that has not ended.
func (m Meeting) Live() bool {
	return !slices.Contains([]string{MeetingDone, MeetingCancelled, MeetingTimeout}, m.State)
}

// Talking reports a meeting whose attendees are gathered or talking (their tasks are exempt from
// the turn-end nudges).
func (m Meeting) Talking() bool {
	return slices.Contains([]string{MeetingGathering, MeetingOpen, MeetingClosing}, m.State)
}

// Attendee returns the attendee of that name.
func (m *Meeting) Attendee(name string) (*Attendee, bool) {
	for i := range m.Participants {
		if m.Participants[i].Name == name && name != "" {
			return &m.Participants[i], true
		}
	}
	return nil, false
}

// Present lists the attendees present now.
func (m Meeting) Present() []string {
	var out []string
	for _, a := range m.Participants {
		if a.State == AttendeePresent {
			out = append(out, a.Name)
		}
	}
	return out
}

// RestAbsent reports whether every attendee not present is absent (none awaited, none left).
func (m Meeting) RestAbsent() bool {
	return !slices.ContainsFunc(m.Participants, func(a Attendee) bool {
		return a.State != AttendeePresent && a.State != AttendeeAbsent
	})
}

// Solo reports whether one attendee closes the meeting alone, as writer and host: never with the
// lead hosting; while gathering, a meeting called with one attendee; once it talks, one attendee
// present and every other one absent (one who came and left took part: no solo).
func (m Meeting) Solo() bool {
	switch {
	case m.State == MeetingWaiting || m.Host.Name == HostLead:
		return false
	case m.State == MeetingGathering:
		return len(m.Participants) == 1
	}
	return len(m.Present()) == 1 && m.RestAbsent()
}

// Speaks reports whether name is the writer or the host (no message limit, may speak in closing).
func (m Meeting) Speaks(name string) bool { return m.Writer.Name == name || m.Host.Name == name }

func meetings(ctx context.Context, q DB) *gorm.DB { return q.Gorm(ctx).Model(&Meeting{}) }

// InsertMeeting allocates m<n> in the thread conversation and stores the meeting (waiting).
func InsertMeeting(ctx context.Context, tx *Tx, m Meeting) (Meeting, error) {
	id, err := nextLocalID(ctx, tx, "at_meetings", "m", m.ConversationID)
	if err != nil {
		return m, err
	}
	m.ID, m.State = id, MeetingWaiting
	if m.Refs == nil {
		m.Refs = []MeetingRef{}
	}
	m.Dropped, m.WaitFor = nonNilSlice(m.Dropped), nonNilStrings(m.WaitFor)
	if err := tx.Gorm(ctx).Omit("CreatedAt").Create(&m).Error; err != nil {
		return m, err
	}
	return MeetingByID(ctx, tx, m.ConversationID, id)
}

func nonNilSlice[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

// MeetingByID loads a meeting.
func MeetingByID(ctx context.Context, q DB, conversationID, id string) (Meeting, error) {
	return take[Meeting](meetings(ctx, q).Where("conversation_id = ? AND id = ?", conversationID, id))
}

// LockMeeting loads a meeting FOR UPDATE.
func LockMeeting(ctx context.Context, tx *Tx, conversationID, id string) (Meeting, error) {
	return take[Meeting](meetings(ctx, tx).Clauses(ForUpdate).Where("conversation_id = ? AND id = ?", conversationID, id))
}

// SaveMeeting writes back a meeting's changing columns.
func SaveMeeting(ctx context.Context, tx *Tx, m Meeting) error {
	return tx.Gorm(ctx).Model(&Meeting{}).Where("conversation_id = ? AND id = ?", m.ConversationID, m.ID).
		Select("refs", "dropped", "participants", "writer", "host", "state", "opened_at", "deadline", "last_said_at", "result", "record_id").
		Updates(&m).Error
}

// WaitingMeetings locks a thread's meetings still waiting for their tasks.
func WaitingMeetings(ctx context.Context, tx *Tx, conversationID string) ([]Meeting, error) {
	return find[Meeting](meetings(ctx, tx).Clauses(ForUpdate).Where("conversation_id = ? AND state = ?", conversationID, MeetingWaiting).
		Order("substring(id from 2)::int"))
}

// ThreadMeetings lists a thread's meetings in id order.
func ThreadMeetings(ctx context.Context, q DB, conversationID string) ([]Meeting, error) {
	return find[Meeting](meetings(ctx, q).Where("conversation_id = ?", conversationID).Order("substring(id from 2)::int"))
}

// MeetingKey names a meeting of a thread.
type MeetingKey struct {
	ConversationID string
	ID             string
	ProjectID      string
}

// TalkingMeetings lists the meetings the sweep looks at: gathering, open or closing, and the live
// ones of threads that ended (they are cancelled).
func TalkingMeetings(ctx context.Context, q DB) ([]MeetingKey, error) {
	var out []MeetingKey
	err := q.Gorm(ctx).Raw(`SELECT m.conversation_id, m.id, th.project_id FROM at_meetings m
		JOIN at_threads th ON th.id = m.conversation_id
		WHERE m.state IN ('gathering','open','closing')
		OR (m.state = 'waiting' AND th.status IN ('done','failed','archived')) ORDER BY m.created_at`).Scan(&out).Error
	return out, err
}

// LiveMeetingsOf lists the live meetings of a thread one member attends (or that the lead hosts,
// for the lead), newest first.
func LiveMeetingsOf(ctx context.Context, q DB, conversationID string, e Employee) ([]Meeting, error) {
	g := meetings(ctx, q).Where("conversation_id = ? AND state IN ('gathering','open','closing')", conversationID)
	if e.Tier == "lead" {
		g = g.Where("host = ?::jsonb", `"`+HostLead+`"`)
	} else {
		g = g.Where("participants @> ?::jsonb", `[{"name":`+mustJSON(e.Name)+`}]`)
	}
	return find[Meeting](g.Order("created_at DESC"))
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// InLiveMeeting reports a meeting task whose meeting gathers or talks: its member waits for the
// others' messages, so an ended turn is not a stalled task (§5.5).
func InLiveMeeting(ctx context.Context, q DB, t Task) (bool, error) {
	if t.Kind != "meeting" || t.MeetingID == "" {
		return false, nil
	}
	m, err := MeetingByID(ctx, q, t.ConversationID, t.MeetingID)
	if err != nil {
		return false, ignoreNotFound(err)
	}
	return m.Talking(), nil
}

func ignoreNotFound(err error) error {
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// MeetingMailTo is the at_mail recipient of a meeting's messages.
func MeetingMailTo(id string) string { return "meeting:" + id }

// MeetingMail lists a meeting's messages in order.
func MeetingMail(ctx context.Context, q DB, conversationID, id string) ([]Mail, error) {
	return find[Mail](q.Gorm(ctx).Where("conversation_id = ? AND recipient = ?", conversationID, MeetingMailTo(id)).Order("id"))
}

// MeetingNoted reports whether a platform note with meta.meeting_note = key was recorded in the
// thread (each reminder goes out once).
func MeetingNoted(ctx context.Context, q DB, conversationID, key string) (bool, error) {
	var n int64
	err := q.Gorm(ctx).Table("at_messages").Where("conversation_id = ? AND author = 'platform' AND meta->>'meeting_note' = ?",
		conversationID, key).Count(&n).Error
	return n > 0, err
}

// MeetingAttendeeView is an attendee in a MeetingView.
type MeetingAttendeeView struct {
	Spec   string `json:"spec" doc:"As given: a member name, or tX for whoever does task tX"`
	Name   string `json:"name" doc:"The member ('' until the meeting is ready)"`
	TaskID string `json:"task_id" doc:"Its meeting task"`
	State  string `json:"state" enum:"waiting,present,left,absent,"`
	Said   int    `json:"said" doc:"Messages it sent"`
}

// MeetingView is a meeting for the thread page (meeting card): §6.2.
type MeetingView struct {
	ID           string                `json:"id"`
	ThreadNo     int                   `json:"thread_no"`
	Topic        string                `json:"topic"`
	MainTaskID   *string               `json:"main_task_id"`
	State        string                `json:"state" enum:"waiting,gathering,open,closing,done,cancelled,timeout"`
	Solo         bool                  `json:"solo" doc:"One attendee closes the meeting alone"`
	WaitFor      []string              `json:"wait_for"`
	Refs         []MeetingRef          `json:"refs"`
	Dropped      []MeetingDrop         `json:"dropped"`
	Participants []MeetingAttendeeView `json:"participants"`
	Writer       string                `json:"writer" doc:"Member name, or tX before the meeting is ready"`
	Host         string                `json:"host" doc:"Member name, lead, or tX before the meeting is ready"`
	Lander       string                `json:"lander"`
	MaxMinutes   int                   `json:"max_minutes"`
	MaxTurns     int                   `json:"max_turns"`
	GatherMin    int                   `json:"gather_min"`
	OpenedAt     *time.Time            `json:"opened_at"`
	Deadline     *time.Time            `json:"deadline" doc:"End of gathering while gathering, then end of the talk"`
	LastSaidAt   *time.Time            `json:"last_said_at"`
	Result       *MeetingResult        `json:"result"`
	RecordID     string                `json:"record_id" doc:"The review record deliverable ('' until it ends)"`
	PanelBranch  string                `json:"panel_branch" doc:"The panel branch that lands or absorbs the meeting's candidates ('' when none)"`
	PanelState   string                `json:"panel_state" doc:"State of panel_branch: open, merged or dropped ('' when none)"`
	CreatedBy    string                `json:"created_by"`
	CreatedAt    time.Time             `json:"created_at"`
}

func personLabel(p Person) string {
	if p.Task != "" {
		return p.Task
	}
	return p.Name
}

// MeetingViewOf renders a meeting.
func MeetingViewOf(m Meeting, threadNo int) MeetingView {
	parts := make([]MeetingAttendeeView, len(m.Participants))
	for i, a := range m.Participants {
		parts[i] = MeetingAttendeeView{Spec: personLabel(a.Spec), Name: a.Name, TaskID: a.TaskID, State: a.State, Said: a.Said}
	}
	return MeetingView{ID: m.ID, ThreadNo: threadNo, Topic: m.Topic, MainTaskID: m.MainTaskID, State: m.State,
		Solo: m.Solo(), WaitFor: nonNilStrings(m.WaitFor), Refs: nonNilSlice(m.Refs),
		Dropped: nonNilSlice(m.Dropped), Participants: parts, Writer: personLabel(m.Writer), Host: personLabel(m.Host), Lander: m.Lander,
		MaxMinutes: m.MaxMinutes, MaxTurns: m.MaxTurns, GatherMin: m.GatherMin, OpenedAt: m.OpenedAt, Deadline: m.Deadline,
		LastSaidAt: m.LastSaidAt, Result: m.Result, RecordID: m.RecordID, CreatedBy: m.CreatedBy, CreatedAt: m.CreatedAt}
}

// EvMeeting carries a MeetingView when a meeting changes (the meeting card follows it).
const EvMeeting = "meeting"

// MeetingViewIn renders a meeting with the state of its panel branch.
func MeetingViewIn(ctx context.Context, q DB, m Meeting, threadNo int) (MeetingView, error) {
	v := MeetingViewOf(m, threadNo)
	p, ok, err := MeetingPanel(ctx, q, m)
	if ok {
		v.PanelBranch, v.PanelState = p.Branch, p.State
	}
	return v, err
}

// EmitMeeting emits the meeting's current view.
func (tx *Tx) EmitMeeting(ctx context.Context, m Meeting) error {
	_, err := tx.emitMeeting(ctx, m)
	return err
}

func (tx *Tx) emitMeeting(ctx context.Context, m Meeting) (MeetingView, error) {
	th, err := ThreadByID(ctx, tx, m.ConversationID)
	if err != nil {
		return MeetingView{}, err
	}
	v, err := MeetingViewIn(ctx, tx, m, th.No)
	if err != nil {
		return v, err
	}
	_, err = tx.Emit(ctx, th.ProjectID, &th.ID, EvMeeting, "", map[string]any{"thread_no": th.No, "meeting": v})
	return v, err
}

// MeetingChanged emits the meeting's view and updates its chat card in place; false when the
// meeting has no card yet.
func (tx *Tx) MeetingChanged(ctx context.Context, th Thread, m Meeting) (MeetingView, bool, error) {
	v, err := tx.emitMeeting(ctx, m)
	if err != nil {
		return v, false, err
	}
	card, err := MeetingCard(ctx, tx, th.ID, m.ID)
	if err != nil {
		return v, false, ignoreNotFound(err)
	}
	updated, err := UpdateCard(ctx, tx, card.ID, MeetingCardText(m), map[string]any{"meeting_id": m.ID, "meeting": v})
	if err == nil {
		err = tx.EmitMessage(ctx, th.ProjectID, &th.ID, updated)
	}
	return v, true, err
}

// MeetingCardText is the text of a meeting's chat card.
func MeetingCardText(m Meeting) string {
	return fmt.Sprintf("会议 %s：%s（%s）", m.ID, m.Topic, m.State)
}

// CardMeeting is the chat card kind of a meeting (one card per meeting, updated in place).
const CardMeeting = "meeting"

// MeetingCard loads the meeting's chat card.
func MeetingCard(ctx context.Context, q DB, conversationID, id string) (Message, error) {
	return take[Message](q.Gorm(ctx).Where("conversation_id = ? AND kind = ? AND meta->>'meeting_id' = ?", conversationID, CardMeeting, id).
		Order("id DESC"))
}

// HasWaitingMeeting reports whether the thread has a meeting waiting for its tasks (no lock: the
// cheap check before the project and meeting locks).
func HasWaitingMeeting(ctx context.Context, q DB, conversationID string) (bool, error) {
	var n int64
	err := meetings(ctx, q).Where("conversation_id = ? AND state = ?", conversationID, MeetingWaiting).Limit(1).Count(&n).Error
	return n > 0, err
}
