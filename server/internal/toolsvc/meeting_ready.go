package toolsvc

import (
	"fmt"
	"slices"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// The readiness of a meeting (#93 design §5.3) is pure: it reads the thread's tasks and says
// whether every wait_for task has ended, and which tasks dropped out on the way.

// taskNode is what the readiness rules read of a task.
type taskNode struct {
	Status    string
	DependsOn []string
	ClaimedBy string
	Kind      string
}

// taskGraph is a thread's tasks by id.
type taskGraph map[string]taskNode

func graphOf(tasks []core.Task) taskGraph {
	g := make(taskGraph, len(tasks))
	for _, t := range tasks {
		g[t.ID] = taskNode{Status: t.Status, DependsOn: t.DependsOn, ClaimedBy: t.ClaimedBy, Kind: t.Kind}
	}
	return g
}

// dropReason says why a task dropped out ("" when it did not): it is missing, cancelled or
// failed, or blocked with a cancelled or failed task up its dependency chain (blockDependents
// marks indirect dependents too). A task blocked for its stalled turns (TurnEnded) has no such
// task up the chain and has not dropped: the meeting waits, the lead decides.
func (g taskGraph) dropReason(id string) string {
	t, ok := g[id]
	switch {
	case !ok:
		return "不存在"
	case t.Status == "cancelled" || t.Status == "failed":
		return t.Status
	case t.Status == "blocked":
		if dead := g.deadUpstream(id, map[string]bool{}); dead != "" {
			return fmt.Sprintf("依赖的 %s 已%s", dead, statusWord(g[dead].Status))
		}
	}
	return ""
}

// deadUpstream walks depends_on from id and returns the first cancelled or failed task ("" when
// none); seen guards against cycles.
func (g taskGraph) deadUpstream(id string, seen map[string]bool) string {
	if seen[id] {
		return ""
	}
	seen[id] = true
	for _, d := range g[id].DependsOn {
		if s := g[d].Status; s == "cancelled" || s == "failed" {
			return d
		}
		if up := g.deadUpstream(d, seen); up != "" {
			return up
		}
	}
	return ""
}

func statusWord(s string) string {
	if s == "failed" {
		return "失败"
	}
	return "取消"
}

// meetingReady: every wait_for task is done or dropped. Group reviews end done whatever their
// verdict (§3.1), so a negative review keeps its reviewer in the meeting.
func meetingReady(waitFor []string, g taskGraph) bool {
	return !slices.ContainsFunc(waitFor, func(id string) bool {
		return g[id].Status != "done" && g.dropReason(id) == ""
	})
}

// keptRefs leaves out the ref tasks that dropped, and the reviews of a dropped task, and says why.
func keptRefs(refs []core.MeetingRef, g taskGraph) ([]core.MeetingRef, []core.MeetingDrop) {
	kept := []core.MeetingRef{}
	var dropped []core.MeetingDrop
	for _, r := range refs {
		if why := g.refDrop(r); why != "" {
			dropped = append(dropped, core.MeetingDrop{Task: r.Task, Reason: why})
			continue
		}
		kept = append(kept, r)
	}
	return kept, dropped
}

func (g taskGraph) refDrop(r core.MeetingRef) string {
	if r.Task == "" {
		return ""
	}
	if why := g.dropReason(r.Task); why != "" {
		return why
	}
	for _, d := range g[r.Task].DependsOn {
		if why := g.dropReason(d); why != "" {
			return fmt.Sprintf("审的 %s 已剔除（%s）", d, why)
		}
	}
	return ""
}

// resolveAttendees turns the participants as given into members: a name stays; {"task":"tX"} is
// tX's worker, or dropped when tX dropped (nothing to present) or nobody took it. A member named
// twice attends once.
func resolveAttendees(specs []core.Attendee, g taskGraph) ([]core.Attendee, []core.MeetingDrop) {
	var out []core.Attendee
	var dropped []core.MeetingDrop
	seen := map[string]bool{}
	for _, a := range specs {
		name, why := g.person(a.Spec)
		if why != "" {
			dropped = append(dropped, core.MeetingDrop{Task: a.Spec.Task, Member: name, Reason: why})
			continue
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, core.Attendee{Spec: a.Spec, Name: name, State: core.AttendeeWaiting})
	}
	return out, dropped
}

// person resolves one person: the name, or the worker of the task with "" reason; else a reason.
func (g taskGraph) person(p core.Person) (string, string) {
	if p.Task == "" {
		return p.Name, ""
	}
	t := g[p.Task]
	if why := g.dropReason(p.Task); why != "" {
		return t.ClaimedBy, fmt.Sprintf("%s %s", p.Task, why)
	}
	if t.ClaimedBy == "" {
		return "", p.Task + " 没有执行人"
	}
	return t.ClaimedBy, ""
}

// resolveRole picks the writer or host among the attendees: the person given when it attends,
// else the first attendee ("lead" stays for a host).
func resolveRole(p core.Person, attendees []core.Attendee, g taskGraph) core.Person {
	if p.Task == "" && p.Name == core.HostLead {
		return p
	}
	name, _ := g.person(p)
	for _, a := range attendees {
		if a.Name == name && name != "" {
			return core.Person{Name: name}
		}
	}
	if len(attendees) == 0 {
		return core.Person{}
	}
	return core.Person{Name: attendees[0].Name}
}
