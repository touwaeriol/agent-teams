package scheduler

import (
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

func TestParseVerdict(t *testing.T) {
	for in, want := range map[string]string{
		"结论：建议驳回\n理由…":    "reject",
		"结论: 建议驳回":        "reject",
		"Verdict: reject": "reject",
		"verdict:PASS":    "pass",
		"  结论：通过，小问题见下":   "pass",
		"VERDICT：Approve": "pass",
		"结论：驳回":           "reject",
		"看起来不错":           "unmarked",
		"结论：再议":           "unmarked",
		"第一行\n结论：通过":      "unmarked",
		"":                "unmarked",
	} {
		if got := ParseVerdict(in); got != want {
			t.Errorf("ParseVerdict(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestCheckGroupName(t *testing.T) {
	for _, ok := range []string{"", "g1", "G-2_x", "m", "m1a", "mm1", "abcdefghijabcdefghijabcdefghijabcdefghij"} {
		if err := checkGroupName(ok); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"m3", "M12", "g 1", "组", "a/b", "abcdefghijabcdefghijabcdefghijabcdefghijk"} {
		if err := checkGroupName(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// TestGroupRules: the group rules are hard (StarveAfter never relaxes them).
func TestGroupRules(t *testing.T) {
	starving := func(j job) job { j.Ready = ago(time.Hour); return j }
	grouped := func(j job, g groupSide) job { j.G = g; return j }
	seats := []seat{dev("dev-1", "A"), dev("dev-2", "A")}

	// the member who took g1's first task never takes its second, even starving
	j := starving(grouped(work("A"), groupSide{Kind: "work", Group: "g1", Takers: []string{"dev-1"}}))
	if si, _, ok := pick(seats[:1], []job{j}, t0); ok {
		t.Fatalf("dev-1 took a second g1 task (seat %d)", si)
	}
	if si, _, ok := pick(seats, []job{j}, t0); !ok || si != 1 {
		t.Fatalf("g1's second task went to seat %d ok=%v, want dev-2", si, ok)
	}

	// a lead's review is never taken by the author of what it reviews; a platform gate keeps NotBy
	r := starving(grouped(work("A"), groupSide{Kind: "review"}))
	r.DepWorkers = []string{"dev-1"}
	if _, _, ok := pick(seats[:1], []job{r}, t0); ok {
		t.Fatal("the author took the review of its own work")
	}
	r.Gate = true
	if _, _, ok := pick(seats[:1], []job{r}, t0); !ok {
		t.Fatal("a starving platform gate still follows NotBy, not the author rule")
	}

	holds := map[string]core.GroupHold{"dev-1": {Groups: []string{"g1"}}, "dev-2": {Busy: "t4"}}
	plain := starving(grouped(work("A"), groupSide{Kind: "work", Writable: true, Holds: holds}))
	if si, _, ok := pick(seats, []job{plain}, t0); !ok || si != 1 {
		t.Fatalf("writable work: seat %d ok=%v, want dev-2 (a busy branch only keeps it from group and panel work)", si, ok)
	}
	review := starving(grouped(work("A"), groupSide{Kind: "review", Holds: holds}))
	if si, _, ok := pick(seats[:1], []job{review}, t0); !ok || si != 0 {
		t.Fatal("an unabsorbed candidate keeps its member from writable work only")
	}
	candidate := starving(grouped(work("A"), groupSide{Kind: "work", Group: "g2", Writable: true, Holds: holds}))
	if _, _, ok := pick(seats, []job{candidate}, t0); ok {
		t.Fatal("a code group task went to a member with an unabsorbed candidate or a busy branch")
	}
	landing := starving(grouped(work("A"), groupSide{Kind: "work", Writable: true, Panel: "panel/1/g1", PanelGroups: []string{"g1"}, Holds: holds}))
	if si, _, ok := pick(seats, []job{landing}, t0); !ok || si != 0 {
		t.Fatalf("landing on its own panel: seat %d ok=%v, want dev-1", si, ok)
	}
	if why := groupRefusal("dev-2", candidate); why == "" {
		t.Fatal("no reason for the busy branch")
	}
}
