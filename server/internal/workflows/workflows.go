// Package workflows keeps a user's flow templates (流程图, docs/v2/workflows.md): steps, each
// optionally suggesting a role, and the edges between them. A thread lead gets its project's flow as text in
// its system prompt (Render) and splits tasks by it; the platform neither expands nor blocks
// tasks.
package workflows

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/core"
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
	legacyMeeting   = "meeting" // a #93 meeting step of a flow saved before #119: loads as a review
	reviewKind      = "review"
	MinMulti        = 2
	MaxMulti        = 6
	nextEdge        = "next"
	rejectEdge      = "reject"
	branchEdge      = "branch"
	defaultStepKind = "work"
	defaultDelivery = core.DeliverPR
	defaultCI       = core.CIModeChecks
	legacyFollow    = "follow" // the project's default, gone since 01030: older clients still send it
)

// FlowStep kinds and edge kinds.
var (
	StepKinds = []string{"work", reviewKind, "decision", approvalKind}
	EdgeKinds = []string{nextEdge, branchEdge, rejectEdge}
	stepID    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	agentName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
)

// ErrNotFound is returned for a flow that does not exist or is not the user's.
var ErrNotFound = errors.New("workflow not found")

// FlowStep is one box of the flow.
type FlowStep struct {
	ID           string  `json:"id" maxLength:"32" doc:"Unique in the flow: letters, digits, _ and -"`
	Name         string  `json:"name" maxLength:"40"`
	Role         string  `json:"role" required:"false" maxLength:"24" doc:"Optional: the suggested member role (its role key, e.g. dev) or lead; '' = the lead decides who does it"`
	Kind         string  `json:"kind" required:"false" enum:"work,review,decision,approval" doc:"work = does the step; review / decision = checks the previous step's result; approval = waits for the user's confirmation"`
	Instructions string  `json:"instructions" required:"false" maxLength:"2000" doc:"What the step does and how it is accepted"`
	X            float64 `json:"x" required:"false" doc:"Position on the canvas"`
	Y            float64 `json:"y" required:"false"`
	Optional     bool    `json:"optional,omitempty" doc:"可选步骤，组长按需执行"`
	// Agent and Model bind the step's sub-agents (spawn_agent agent, model; #93).
	Agent string     `json:"agent,omitempty" maxLength:"32" doc:"Runtime (claude / codex / antigravity) or role agent id the step's tasks run on; '' = any"`
	Model string     `json:"model,omitempty" maxLength:"100" doc:"Model of the step's tasks; '' = the usual order"`
	Multi *StepMulti `json:"multi,omitempty" doc:"work / review: done independently by several subagents (one group label)"`
}

// StepMulti marks a step done (or reviewed) independently by Count members, one task each in
// one group; Agents binds the copies in order (fewer than Count: the rest run on any agent).
type StepMulti struct {
	Count  int      `json:"count" minimum:"2" maximum:"6"`
	Agents []string `json:"agents,omitempty" maxItems:"6"`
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
	Delivery         string     `json:"delivery" enum:"pr,auto,manual,report" doc:"The flow's last step (交付): how a thread that works by it ends. pr = the PR is left for a person to merge; auto = the thread's lead merges it; manual = merged once the user accepts; report = no pull request, the report is the result"`
	CI               string     `json:"ci" enum:"checks,background,off" doc:"What the lead of a thread that works by this flow does about GitHub CI (the platform enforces none of it): checks = it waits for the PR's checks to pass before it merges or wraps up; background = it does not wait, and looks at them once before it wraps up; off = it does not look"`
	NoDelivery       bool       `json:"no_delivery" doc:"The flow has no delivery step: a thread that works by it ends when the work is done. delivery is then report and ci off, and neither counts"`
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
	Delivery         string     `json:"delivery,omitempty" enum:"follow,pr,auto,manual,report" doc:"The last step (交付); not given = pr on create, unchanged on update. follow is deprecated (older clients send it) and reads as not given"`
	CI               string     `json:"ci,omitempty" enum:"checks,background,off" doc:"What the lead does about GitHub CI (see the flow); not given = checks on create, unchanged on update"`
	NoDelivery       *bool      `json:"no_delivery,omitempty" doc:"true takes the delivery step away, whatever delivery and ci say. Not given = false on create; on update unchanged, but false when delivery is pr, auto or manual (older clients)"`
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

// ending is how a flow ends: its delivery step, or none.
type ending struct {
	delivery, ci string
	none         bool
}

var (
	defaultEnding = ending{delivery: defaultDelivery, ci: defaultCI}
	noEnding      = ending{delivery: core.DeliverReport, ci: core.CIModeOff, none: true} // what 2.2.4 reads comes to the same
)

// endingFrom is the draft's ending where it says one, else old's (defaultEnding for a new flow). A step added back
// starts from the defaults.
func (d FlowDraft) endingFrom(old ending) ending {
	none := old.none
	if d.NoDelivery != nil {
		none = *d.NoDelivery
	} else if d.Delivery != "" && d.Delivery != core.DeliverReport {
		none = false // set by a client that does not know no_delivery
	}
	if none {
		return noEnding
	}
	if old.none {
		old = defaultEnding
	}
	return ending{delivery: cmp.Or(d.Delivery, old.delivery), ci: cmp.Or(d.CI, old.ci)}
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
	if d.Delivery == legacyFollow {
		d.Delivery = ""
	}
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
		return problem("{step} 的类型只能是做事、审查、决策或等用户确认", "step", label)
	case !inCanvas(s.X) || !inCanvas(s.Y):
		return problem("{step} 的位置超出画布", "step", label)
	case s.Agent != "" && !agentName.MatchString(s.Agent):
		return problem("{step} 的 agent 只能是 1–32 个字母、数字、.、_ 或 -", "step", label)
	case s.Model != "" && !composer.ValidModel(s.Model):
		return problem("{step} 的模型 ID 格式不对（字母、数字和少量符号，最多 100 个字符）", "step", label)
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
