package core

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// System events (#105): every message the platform writes into a conversation (a scheduled
// wake-up, a thread's status, a task result, a platform check…) is stored as role=system,
// kind=event with meta.event, and drawn as one compact line instead of a user bubble or raw
// text. Only the stored row is shaped here: what the runtime receives (Delivery.Text) stays
// as it was.

// EventKind is the message kind of a system event; EventMeta is its meta key.
const (
	EventKind = "event"
	EventMeta = "event"
)

// Event types (meta.event.type).
const (
	EventSchedule     = "schedule"      // the user's scheduled task (【定时任务：…】)
	EventWake         = "wake"          // an agent's own wake-up (【定时唤醒：…】)
	EventThreadStatus = "thread_status" // [Thread #N · title · status]
	EventAnswer       = "answer"        // [Answer to qN]
	EventTask         = "task"          // [Task tN …]
	EventMeeting      = "meeting"       // [Meeting mN …]
	EventCheck        = "check"         // the platform pushing the lead on (stalled, wrap-up, refused…)
	EventComment      = "comment"       // a deliverable comment (the user's words in Quote)
	EventBrief        = "brief"         // a thread or task brief
	EventQuestion     = "question"      // [Question qN from X]
	EventPermission   = "permission"    // [Permission request qN from X]
	EventNotice       = "notice"        // any other platform note (（平台）…, [Merge · …] …)
	EventAgent        = "agent"         // [Agent aN · status] a sub-agent run's result (docs/v2/subagents.md §6)
)

// SystemEvent is meta.event: what the compact line shows. Title is one line written where the
// message is made; the web never parses the content.
type SystemEvent struct {
	Type   string          `json:"type"`
	Title  string          `json:"title"`
	Status string          `json:"status,omitempty"`
	Quote  string          `json:"quote,omitempty"`
	Ref    *SystemEventRef `json:"ref,omitempty"`
}

// SystemEventRef is what an event links to.
type SystemEventRef struct {
	ThreadNo      int    `json:"thread_no,omitempty"`
	ScheduleID    string `json:"schedule_id,omitempty"`
	TaskID        string `json:"task_id,omitempty"`
	MeetingID     string `json:"meeting_id,omitempty"`
	QuestionID    string `json:"question_id,omitempty"`
	DeliverableID string `json:"deliverable_id,omitempty"`
	Agent         string `json:"agent,omitempty"` // a sub-agent run's handle (a<n>)
}

// EventTitleMax is the most runes a title keeps.
const EventTitleMax = 80

// EventRecord is the one way a platform message is stored: role system, author platform, kind
// event, meta.event = ev next to the caller's meta (to, attachments, stalled, schedule_id…).
func EventRecord(conv, content string, ev SystemEvent, meta map[string]any) *NewMessage {
	out := make(map[string]any, len(meta)+1)
	for k, v := range meta {
		out[k] = v
	}
	ev.Title = clipTitle(ev.Title)
	out[EventMeta] = ev
	return &NewMessage{ConversationID: conv, Role: "system", Author: "platform", Kind: EventKind, Content: content, Meta: out}
}

// EventOf reads a stored message's system event (false: not an event or no meta.event).
func EventOf(m Message) (SystemEvent, bool) {
	var ev SystemEvent
	raw, ok := m.Meta[EventMeta]
	if !ok || m.Kind != EventKind {
		return ev, false
	}
	b, err := json.Marshal(raw)
	return ev, err == nil && json.Unmarshal(b, &ev) == nil
}

// The fixed heads of platform text, shared by EventFromText and the 00730 backfill (keep the
// two in step).
var (
	wakeHead     = regexp.MustCompile(`^【定时唤醒：([^】]*)】`)
	scheduleHead = regexp.MustCompile(`^【定时任务：([^】]*)】`)
	threadHead   = regexp.MustCompile(`^(（平台）)?\[Thread #(\d+) · ([^\]\n]*)\]`)
	taskHead     = regexp.MustCompile(`^\[Task (t\d+)([^\]\n]*)\]`)
	meetingHead  = regexp.MustCompile(`^\[Meeting (m\d+)([^\]\n]*)\]`)
	answerHead   = regexp.MustCompile(`^\[Answer to (q\d+)\]`)
	questionHead = regexp.MustCompile(`^\[Question (q\d+) from ([^\]\n]*)\]`)
	permHead     = regexp.MustCompile(`^\[Permission request (q\d+) from ([^\]\n]*)\]`)
	commentHead  = regexp.MustCompile(`^\[交付物批注\] 对「(.*?)」( 第 \d+ 版)?的批注：`)
	bracketHead  = regexp.MustCompile(`^\[([^\]\n]+)\]`)
)

// taskStates are the task heads' last parts that are a status ([Task t3 · dev-2 · done]).
var taskStates = map[string]bool{"done": true, "failed": true, "cancelled": true, "blocked": true}

// EventFromText classifies a platform text by its fixed head: the event of a delivery whose
// maker gave none. Makers that know more (a schedule id, a task) pass their own Event.
func EventFromText(text string) SystemEvent {
	for _, c := range textRules {
		if m := c.re.FindStringSubmatch(text); m != nil {
			return c.event(text, m)
		}
	}
	return SystemEvent{Type: EventNotice, Title: noticeTitle(text)}
}

type textRule struct {
	re    *regexp.Regexp
	event func(text string, m []string) SystemEvent
}

var textRules = []textRule{
	{wakeHead, func(_ string, m []string) SystemEvent { return SystemEvent{Type: EventWake, Title: m[1]} }},
	{scheduleHead, func(_ string, m []string) SystemEvent { return SystemEvent{Type: EventSchedule, Title: m[1]} }},
	{threadHead, threadEvent},
	{taskHead, func(_ string, m []string) SystemEvent { return TaskEvent(m[1], m[2]) }},
	{meetingHead, func(_ string, m []string) SystemEvent {
		return SystemEvent{Type: EventMeeting, Title: m[1] + m[2], Ref: &SystemEventRef{MeetingID: m[1]}}
	}},
	{answerHead, func(text string, m []string) SystemEvent {
		return SystemEvent{Type: EventAnswer, Title: m[1], Quote: strings.TrimSpace(text[len(m[0]):]), Ref: &SystemEventRef{QuestionID: m[1]}}
	}},
	{questionHead, func(_ string, m []string) SystemEvent {
		return SystemEvent{Type: EventQuestion, Title: m[1] + " · " + m[2], Ref: &SystemEventRef{QuestionID: m[1]}}
	}},
	{permHead, func(_ string, m []string) SystemEvent {
		return SystemEvent{Type: EventPermission, Title: m[1] + " · " + m[2], Ref: &SystemEventRef{QuestionID: m[1]}}
	}},
	{commentHead, func(text string, m []string) SystemEvent {
		return SystemEvent{Type: EventComment, Title: "「" + m[1] + "」" + m[2], Quote: commentQuote(text[len(m[0]):])}
	}},
}

// threadEvent: a head ending the line ("[Thread #N · title]\n…", the title may hold " · ") is a
// brief; "[Thread #N · title · status] …" (a space after the bracket) a status change; any other
// "[Thread #N · …]" (a refusal, a wrap-up nudge, （平台）…) the platform pushing the lead.
func threadEvent(text string, m []string) SystemEvent {
	no, _ := strconv.Atoi(m[2])
	ref := &SystemEventRef{ThreadNo: no}
	parts := strings.Split(m[3], " · ")
	rest := text[len(m[0]):]
	switch {
	case m[1] == "" && (rest == "" || rest[0] == '\n'):
		return SystemEvent{Type: EventBrief, Title: "#" + m[2] + " " + m[3], Ref: ref}
	case m[1] == "" && rest[0] == ' ' && len(parts) >= 2:
		return SystemEvent{Type: EventThreadStatus, Title: "#" + m[2] + " " + strings.Join(parts[:len(parts)-1], " · "),
			Status: parts[len(parts)-1], Ref: ref}
	}
	return SystemEvent{Type: EventCheck, Title: "#" + m[2] + " " + m[3], Ref: ref}
}

// TaskEvent is the event of a "[Task tN<rest>]" head: rest " · dev-2 · done" gives the title
// "tN · dev-2" and the status done.
func TaskEvent(id, rest string) SystemEvent {
	parts := strings.Split(strings.TrimPrefix(rest, " · "), " · ")
	status := ""
	if last := parts[len(parts)-1]; taskStates[last] {
		status, parts = last, parts[:len(parts)-1]
	}
	title := id
	if s := strings.Join(parts, " · "); s != "" {
		title += " · " + s
	}
	return SystemEvent{Type: EventTask, Title: title, Status: status, Ref: &SystemEventRef{TaskID: id}}
}

// commentQuote is the user's words of a deliverable comment: its text without the platform's
// trailing note to the agent (a line starting with （这一版由 or 改稿：).
func commentQuote(s string) string {
	for _, mark := range []string{"\n（这一版由 ", "\n改稿："} {
		if i := strings.Index(s, mark); i >= 0 {
			s = s[:i]
		}
	}
	return strings.TrimSpace(s)
}

// noticeTitle is a plain note's title: its bracketed head, else its first line, without the
// platform's mark (（平台） or [平台]).
func noticeTitle(text string) string {
	text = strings.TrimSpace(text)
	for _, mark := range []string{"（平台）", "[平台]"} {
		text = strings.TrimSpace(strings.TrimPrefix(text, mark))
	}
	if m := bracketHead.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	line, _, _ := strings.Cut(text, "\n")
	return strings.TrimSpace(line)
}

func clipTitle(s string) string {
	s = strings.TrimSpace(s)
	if line, _, cut := strings.Cut(s, "\n"); cut {
		s = strings.TrimSpace(line)
	}
	if r := []rune(s); len(r) > EventTitleMax {
		return string(r[:EventTitleMax-1]) + "…"
	}
	return s
}
