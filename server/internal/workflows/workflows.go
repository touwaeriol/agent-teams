// Package workflows keeps a user's flow templates (流程图, docs/v2/workflows.md): steps, each
// optionally suggesting a role, and the edges between them. A thread lead gets its project's flow as text in
// its system prompt (Render) and splits tasks by it; the platform neither expands nor blocks
// tasks.
package workflows

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// Limits of one flow.
const (
	MaxSteps        = 30
	MaxEdges        = 60
	MaxPerUser      = 20
	MaxNameRunes    = 40
	MaxDescRunes    = 2000
	MaxInstrRunes   = 2000
	MaxLabelRunes   = 20
	MaxCoord        = 100000
	leadRole        = "lead"
	approvalKind    = "approval"
	meetingKind     = "meeting"
	reviewKind      = "review"
	MinMulti        = 2
	MaxMulti        = 6
	nextEdge        = "next"
	rejectEdge      = "reject"
	branchEdge      = "branch"
	defaultStepKind = "work"
)

// FlowStep kinds and edge kinds.
var (
	StepKinds = []string{"work", reviewKind, "decision", approvalKind, meetingKind}
	EdgeKinds = []string{nextEdge, branchEdge, rejectEdge}
	stepID    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	agentName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
	meetingID = regexp.MustCompile(`^[mM][0-9]+$`)
)

// ErrNotFound is returned for a flow that does not exist or is not the user's.
var ErrNotFound = errors.New("workflow not found")

// FlowStep is one box of the flow.
type FlowStep struct {
	ID           string  `json:"id" maxLength:"32" doc:"Unique in the flow: letters, digits, _ and -"`
	Name         string  `json:"name" maxLength:"40"`
	Role         string  `json:"role" required:"false" maxLength:"24" doc:"Optional: the suggested member role (its role key, e.g. dev) or lead; '' = the lead decides who does it"`
	Kind         string  `json:"kind" required:"false" enum:"work,review,decision,approval,meeting" doc:"work = does the step; review / decision = checks the previous step's result; approval = waits for the user's confirmation; meeting = the reviewers meet and merge the candidates"`
	Instructions string  `json:"instructions" required:"false" maxLength:"2000" doc:"What the step does and how it is accepted"`
	X            float64 `json:"x" required:"false" doc:"Position on the canvas"`
	Y            float64 `json:"y" required:"false"`
	Optional     bool    `json:"optional,omitempty" doc:"可选步骤，组长按需执行"`
	// Agent and Model bind the step's tasks (assign_task agent, model; #93).
	Agent string     `json:"agent,omitempty" maxLength:"32" doc:"Runtime (claude / codex / antigravity) or role agent id the step's tasks run on; '' = any"`
	Model string     `json:"model,omitempty" maxLength:"100" doc:"Model of the step's tasks; '' = the usual order"`
	Multi *StepMulti `json:"multi,omitempty" doc:"work / review: done independently by several members (one group)"`
	Meet  *StepMeet  `json:"meet,omitempty" doc:"meeting: who writes, hosts and lands the result"`
}

// StepMulti marks a step done (or reviewed) independently by Count members, one task each in
// one group; Agents binds the copies in order (fewer than Count: the rest run on any agent).
type StepMulti struct {
	Count  int      `json:"count" minimum:"2" maximum:"6"`
	Agents []string `json:"agents,omitempty" maxItems:"6"`
}

// StepMeet is a meeting step's roles: Writer and Host are review step ids (” = the first
// attendee / the writer; Host may be "lead"); Lander is a role or a work step id (whoever did it;
// ” = the lead assigns the landing task); the limits are start_meeting's (” / 0 = its default).
type StepMeet struct {
	Writer     string `json:"writer,omitempty" maxLength:"32"`
	Host       string `json:"host,omitempty" maxLength:"32"`
	Lander     string `json:"lander,omitempty" maxLength:"32"`
	MaxMinutes int    `json:"max_minutes,omitempty" minimum:"0" maximum:"60"`
	MaxTurns   int    `json:"max_turns,omitempty" minimum:"0" maximum:"8"`
}

// GroupName is the independent execution group of a step's copies: its id, except that an id
// of the form m<digits> (reserved for meeting ids) becomes g-<id>.
func GroupName(stepID string) string {
	if meetingID.MatchString(stepID) {
		return "g-" + stepID
	}
	return stepID
}

// FlowEdge is one arrow of the flow.
type FlowEdge struct {
	From  string `json:"from" maxLength:"32"`
	To    string `json:"to" maxLength:"32"`
	Kind  string `json:"kind" required:"false" enum:"next,branch,reject" doc:"next = then (several out of one step run in parallel); branch = then only when the label's condition holds (one branch of a step is taken); reject = back to this step when the step rejects"`
	Label string `json:"label,omitempty" maxLength:"20" doc:"The condition of a branch edge (required there)"`
}

// Flow is a row of at_workflows.
type Flow struct {
	ID               string     `json:"id"`
	Name             string     `json:"name"`
	Description      string     `json:"description"`
	Steps            []FlowStep `json:"steps"`
	Edges            []FlowEdge `json:"edges"`
	EnabledByDefault bool       `json:"enabled_by_default" doc:"Followed by every project that did not turn it off (at_projects.workflows_disabled); off = only projects that turned it on (workflows_enabled)"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// FlowDraft is what a create or update stores.
type FlowDraft struct {
	Name             string     `json:"name" maxLength:"40"`
	Description      string     `json:"description,omitempty" maxLength:"2000"`
	Steps            []FlowStep `json:"steps" maxItems:"30"`
	Edges            []FlowEdge `json:"edges" required:"false" maxItems:"60"`
	EnabledByDefault *bool      `json:"enabled_by_default,omitempty" doc:"Followed by projects that did not turn it off; not given = true on create, unchanged on update"`
}

// OnByDefault is the draft's enabled_by_default, or fallback when not given (true on create, the
// saved value on update).
func (d FlowDraft) OnByDefault(fallback bool) bool {
	if d.EnabledByDefault == nil {
		return fallback
	}
	return *d.EnabledByDefault
}

// Problem is a validation failure shown to the user (a translatable message).
type Problem struct{ text msg.Text }

func (p *Problem) Error() string { return p.text.String() }

// Msg is the translatable message (msg.Of).
func (p *Problem) Msg() msg.Text { return p.text }

func problem(key string, kv ...any) error { return &Problem{msg.T(key, kv...)} }

// IsProblem reports whether err is a validation failure.
func IsProblem(err error) bool {
	var p *Problem
	return errors.As(err, &p)
}

// Normalize trims the draft's text and fills the default kinds.
func Normalize(d *FlowDraft) {
	d.Name = strings.TrimSpace(d.Name)
	d.Description = strings.TrimSpace(d.Description)
	for i := range d.Steps {
		s := &d.Steps[i]
		s.ID, s.Name, s.Role = strings.TrimSpace(s.ID), strings.TrimSpace(s.Name), strings.TrimSpace(s.Role)
		s.Instructions = strings.TrimSpace(s.Instructions)
		s.Agent, s.Model = strings.TrimSpace(s.Agent), strings.TrimSpace(s.Model)
		if s.Kind == "" {
			s.Kind = defaultStepKind
		}
		if s.Kind != "work" && s.Kind != reviewKind {
			s.Multi = nil // only work and review steps run as several copies
		}
		if s.Kind != meetingKind {
			s.Meet = nil
		}
	}
	for i := range d.Edges {
		e := &d.Edges[i]
		e.From, e.To, e.Label = strings.TrimSpace(e.From), strings.TrimSpace(e.To), strings.TrimSpace(e.Label)
		if e.Kind == "" {
			e.Kind = nextEdge
		}
	}
	if d.Steps == nil {
		d.Steps = []FlowStep{}
	}
	if d.Edges == nil {
		d.Edges = []FlowEdge{}
	}
}

// Validate checks a normalized draft. A step's role is not checked against the team: it only
// suggests who does the step, and Render marks a role no longer on the team.
func Validate(d FlowDraft) error {
	if err := checkHeader(d); err != nil {
		return err
	}
	ids := map[string]bool{}
	for i, s := range d.Steps {
		if err := checkStep(i, s, ids); err != nil {
			return err
		}
		ids[s.ID] = true
	}
	for i, s := range d.Steps {
		if err := checkMeet(i, s, ids); err != nil {
			return err
		}
	}
	seen := map[FlowEdge]bool{}
	for i, e := range d.Edges {
		if err := checkEdge(i, e, ids, seen); err != nil {
			return err
		}
		seen[FlowEdge{From: e.From, To: e.To, Kind: e.Kind}] = true
	}
	return nil
}

func checkHeader(d FlowDraft) error {
	switch {
	case d.Name == "":
		return problem("请填写流程名称")
	case utf8.RuneCountInString(d.Name) > MaxNameRunes:
		return problem("流程名称最多 {n} 个字", "n", MaxNameRunes)
	case utf8.RuneCountInString(d.Description) > MaxDescRunes:
		return problem("流程说明最多 {n} 个字", "n", MaxDescRunes)
	case len(d.Steps) == 0:
		return problem("流程至少要有一个步骤")
	case len(d.Steps) > MaxSteps:
		return problem("一个流程最多 {n} 个步骤", "n", MaxSteps)
	case len(d.Edges) > MaxEdges:
		return problem("一个流程最多 {n} 条连线", "n", MaxEdges)
	}
	return nil
}

func checkStep(i int, s FlowStep, ids map[string]bool) error {
	label := stepLabel(i, s)
	switch {
	case !stepID.MatchString(s.ID):
		return problem("{step} 的 id 只能是 1–32 个字母、数字、_ 或 -", "step", label)
	case ids[s.ID]:
		return problem("步骤 id 重复：{id}", "id", s.ID)
	case s.Name == "":
		return problem("第 {n} 个步骤没有名称", "n", i+1)
	case utf8.RuneCountInString(s.Name) > MaxNameRunes:
		return problem("{step} 的名称最多 {n} 个字", "step", label, "n", MaxNameRunes)
	case utf8.RuneCountInString(s.Instructions) > MaxInstrRunes:
		return problem("{step} 的说明最多 {n} 个字", "step", label, "n", MaxInstrRunes)
	case !slices.Contains(StepKinds, s.Kind):
		return problem("{step} 的类型只能是做事、审查、决策、等用户确认或会议合并", "step", label)
	case !inCanvas(s.X) || !inCanvas(s.Y):
		return problem("{step} 的位置超出画布", "step", label)
	case s.Agent != "" && !agentName.MatchString(s.Agent):
		return problem("{step} 的 agent 只能是 1–32 个字母、数字、.、_ 或 -", "step", label)
	case s.Model != "" && !composer.ValidModel(s.Model):
		return problem("{step} 的模型 ID 只能用字母、数字和 . _ - : / @ [ ]，最多 100 个字符", "step", label)
	}
	return checkMulti(label, s.Multi)
}

func checkMulti(label msg.Text, m *StepMulti) error {
	switch {
	case m == nil:
		return nil
	case m.Count < MinMulti || m.Count > MaxMulti:
		return problem("{step} 的份数只能是 {min}–{max}", "step", label, "min", MinMulti, "max", MaxMulti)
	case len(m.Agents) > m.Count:
		return problem("{step} 指定的 agent 比份数多", "step", label)
	case slices.ContainsFunc(m.Agents, func(a string) bool { return a != "" && !agentName.MatchString(a) }):
		return problem("{step} 的 agent 只能是 1–32 个字母、数字、.、_ 或 -", "step", label)
	}
	return nil
}

// checkMeet: a meeting step's writer and host name steps of the flow (the host may be the lead),
// its lander a role or a step, and its limits are start_meeting's.
func checkMeet(i int, s FlowStep, ids map[string]bool) error {
	m := s.Meet
	if m == nil {
		return nil
	}
	label := stepLabel(i, s)
	switch {
	case m.Writer != "" && !ids[m.Writer], m.Host != "" && m.Host != leadRole && !ids[m.Host]:
		return problem("{step} 的执笔人或主持人指向了不存在的步骤", "step", label)
	case m.Lander != "" && !stepID.MatchString(m.Lander):
		return problem("{step} 的落地人只能是岗位或步骤", "step", label)
	case m.MaxMinutes != 0 && (m.MaxMinutes < 5 || m.MaxMinutes > 60):
		return problem("{step} 的会议时长只能是 5–60 分钟", "step", label)
	case m.MaxTurns < 0 || m.MaxTurns > 8:
		return problem("{step} 的每人发言次数只能是 1–8", "step", label)
	}
	return nil
}

func checkEdge(i int, e FlowEdge, ids map[string]bool, seen map[FlowEdge]bool) error {
	switch {
	case !ids[e.From] || !ids[e.To]:
		return problem("第 {n} 条连线连到了不存在的步骤", "n", i+1)
	case e.From == e.To:
		return problem("第 {n} 条连线首尾是同一个步骤", "n", i+1)
	case !slices.Contains(EdgeKinds, e.Kind):
		return problem("第 {n} 条连线的类型只能是“然后”“条件分支”或“不通过退回”", "n", i+1)
	case e.Kind == branchEdge && e.Label == "":
		return problem("第 {n} 条连线是条件分支，请在线上写条件（比如：需要设计）", "n", i+1)
	case utf8.RuneCountInString(e.Label) > MaxLabelRunes:
		return problem("第 {n} 条连线的文字最多 {max} 个字", "n", i+1, "max", MaxLabelRunes)
	case seen[FlowEdge{From: e.From, To: e.To, Kind: e.Kind}]:
		return problem("第 {n} 条连线重复了", "n", i+1)
	}
	return nil
}

func stepLabel(i int, s FlowStep) msg.Text {
	if s.Name != "" {
		return msg.T("步骤“{name}”", "name", s.Name)
	}
	return msg.T("第 {n} 个步骤", "n", i+1)
}

func inCanvas(v float64) bool { return v >= -MaxCoord && v <= MaxCoord }
