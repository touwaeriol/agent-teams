package toolsvc

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// graph: t6, t7 candidates; t8 reviews t6, t9 reviews t7; t8b depends on t8.
func graph(status map[string]string) taskGraph {
	g := taskGraph{
		"t6":  {Status: "done", ClaimedBy: "dev-1", Kind: "work"},
		"t7":  {Status: "done", ClaimedBy: "dev-2", Kind: "work"},
		"t8":  {Status: "done", ClaimedBy: "rev-1", Kind: "review", DependsOn: []string{"t6"}},
		"t9":  {Status: "done", ClaimedBy: "rev-2", Kind: "review", DependsOn: []string{"t7"}},
		"t8b": {Status: "pending", ClaimedBy: "", Kind: "review", DependsOn: []string{"t8"}},
	}
	for id, s := range status {
		n := g[id]
		n.Status = s
		g[id] = n
	}
	return g
}

// TestMeetingReady covers the five states a wait_for task can be in (#93 §5.3): done, cancelled,
// failed, blocked by a dependency that dropped (also indirectly), and blocked by its turns.
func TestMeetingReady(t *testing.T) {
	cases := []struct {
		name    string
		status  map[string]string
		waitFor []string
		ready   bool
		dropped string // a wait_for task expected to have dropped
	}{
		{"all done", nil, []string{"t8", "t9"}, true, ""},
		{"one still running", map[string]string{"t9": "running"}, []string{"t8", "t9"}, false, ""},
		{"cancelled counts as dropped", map[string]string{"t8": "cancelled"}, []string{"t8", "t9"}, true, "t8"},
		{"failed counts as dropped", map[string]string{"t8": "failed"}, []string{"t8", "t9"}, true, "t8"},
		{"blocked by a cancelled dependency", map[string]string{"t6": "cancelled", "t8": "blocked"}, []string{"t8", "t9"}, true, "t8"},
		{"blocked two steps down a failed task", map[string]string{"t6": "failed", "t8": "blocked", "t8b": "blocked"}, []string{"t8b"}, true, "t8b"},
		{"blocked for its turns waits", map[string]string{"t8": "blocked"}, []string{"t8", "t9"}, false, ""},
		{"missing task dropped", nil, []string{"t8", "t99"}, true, "t99"},
		{"nothing to wait for", nil, nil, true, ""},
	}
	for _, c := range cases {
		g := graph(c.status)
		if got := meetingReady(c.waitFor, g); got != c.ready {
			t.Errorf("%s: ready %v, want %v", c.name, got, c.ready)
		}
		if c.dropped != "" && g.dropReason(c.dropped) == "" {
			t.Errorf("%s: %s should have dropped", c.name, c.dropped)
		}
	}
}

func TestDropReasonCycle(t *testing.T) {
	g := taskGraph{"a": {Status: "blocked", DependsOn: []string{"b"}}, "b": {Status: "blocked", DependsOn: []string{"a"}}}
	if why := g.dropReason("a"); why != "" {
		t.Fatalf("a cycle without a dead task dropped: %s", why)
	}
}

// TestConveneResolution: refs drop with their reviews, {"task"} attendees resolve to the workers
// (a dropped one does not attend), a writer or host who does not attend moves to the first
// attendee, and "lead" stays.
func TestConveneResolution(t *testing.T) {
	g := graph(map[string]string{"t6": "cancelled", "t8": "blocked"})
	refs, dropped := keptRefs([]core.MeetingRef{{Task: "t6"}, {Task: "t7"}, {Task: "t8"}, {Task: "t9"}, {Deliverable: "dl_x"}}, g)
	if len(refs) != 3 || refs[0].Task != "t7" || refs[1].Task != "t9" || refs[2].Deliverable != "dl_x" || len(dropped) != 2 {
		t.Fatalf("refs %+v dropped %+v", refs, dropped)
	}
	specs := []core.Attendee{{Spec: core.Person{Task: "t8"}}, {Spec: core.Person{Task: "t9"}}, {Spec: core.Person{Name: "rev-2"}}}
	att, gone := resolveAttendees(specs, g)
	if len(att) != 1 || att[0].Name != "rev-2" || att[0].State != core.AttendeeWaiting || len(gone) != 1 || gone[0].Task != "t8" {
		t.Fatalf("attendees %+v dropped %+v", att, gone)
	}
	if w := resolveRole(core.Person{Task: "t8"}, att, g); w.Name != "rev-2" {
		t.Fatalf("writer of a dropped review %+v", w)
	}
	if h := resolveRole(core.Person{Name: core.HostLead}, att, g); h.Name != core.HostLead {
		t.Fatalf("lead host %+v", h)
	}
	if w := resolveRole(core.Person{Task: "t9"}, att, g); w.Name != "rev-2" {
		t.Fatalf("writer t9 %+v", w)
	}
}
