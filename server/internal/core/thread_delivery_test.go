package core

import (
	"errors"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// flowsOf is one flow per spec, "delivery" or "delivery/ci", named after it. Without ci it is one 2.2.4 recorded.
func flowsOf(specs ...string) []ThreadFlow {
	out := []ThreadFlow{}
	for _, s := range specs {
		delivery, ci, _ := strings.Cut(s, "/")
		out = append(out, ThreadFlow{ID: "wf_" + s, Name: s, Delivery: delivery, CI: ci})
	}
	return out
}

type deliveryCase struct {
	name string
	t    Thread
	want ThreadDelivery
}

func deliveryCases() []deliveryCase {
	pr := 7
	return []deliveryCase{
		{"no flow", Thread{}, ThreadDelivery{"pr", "checks", "none"}},
		{"no flow, a PR", Thread{PRNumber: &pr}, ThreadDelivery{"pr", "checks", "none"}},
		{"one flow", Thread{Flows: flowsOf("auto")}, ThreadDelivery{"auto", "checks", "flow"}},
		{"strictest of several", Thread{Flows: flowsOf("auto", "manual", "pr")}, ThreadDelivery{"manual", "checks", "flow"}},
		{"pr over auto", Thread{Flows: flowsOf("auto", "pr")}, ThreadDelivery{"pr", "checks", "flow"}},
		{"report with a code flow", Thread{Flows: flowsOf("report", "auto")}, ThreadDelivery{"auto", "checks", "flow"}},
		{"all report", Thread{Flows: flowsOf("report", "report")}, ThreadDelivery{"report", "checks", "flow"}},
		{"report then a PR", Thread{Flows: flowsOf("report"), PRNumber: &pr}, ThreadDelivery{"pr", "checks", "flow"}},
		{"a flow delivery it does not know", Thread{Flows: flowsOf("auto", "later")}, ThreadDelivery{"manual", "checks", "flow"}},
		{"CI of one flow", Thread{Flows: flowsOf("auto/background")}, ThreadDelivery{"auto", "background", "flow"}},
		{"CI off by all", Thread{Flows: flowsOf("auto/off", "pr/off")}, ThreadDelivery{"pr", "off", "flow"}},
		{"CI and delivery from different flows", Thread{Flows: flowsOf("manual/off", "auto/background")}, ThreadDelivery{"manual", "background", "flow"}},
		{"checks over the rest", Thread{Flows: flowsOf("pr/off", "auto/checks", "pr/background")}, ThreadDelivery{"pr", "checks", "flow"}},
		{"a flow recorded without ci", Thread{Flows: flowsOf("pr/off", "auto")}, ThreadDelivery{"pr", "checks", "flow"}},
		{"a CI mode it does not know", Thread{Flows: flowsOf("pr/off", "auto/later")}, ThreadDelivery{"pr", "checks", "flow"}},
		{"follow, recorded by an older image after a rollback", Thread{Flows: flowsOf("follow")}, ThreadDelivery{"manual", "checks", "flow"}},
	}
}

// TestDeliveryOfThread: the strictest of the thread's flows (report only when every flow says so),
// else pr; a pull request opened under report is pr; what is unknown is manual.
func TestDeliveryOfThread(t *testing.T) {
	for _, c := range deliveryCases() {
		if got := DeliveryOfThread(c.t); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// TestDeliveredAs names the flow that decides, for the lead.
func TestDeliveredAs(t *testing.T) {
	pr := 7
	for want, th := range map[string]Thread{
		"pr (no workflow is recorded)":                                  {},
		`manual (by workflow "manual")`:                                 {Flows: flowsOf("auto", "manual", "pr")},
		`report (by workflow "report")`:                                 {Flows: flowsOf("report")},
		`pr (workflow "report" delivers a report, but a PR was opened)`: {Flows: flowsOf("report"), PRNumber: &pr},
	} {
		if got := DeliveredAs(th); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

// TestCISays names the flow that decides about GitHub CI, which may be another than the delivery's.
func TestCISays(t *testing.T) {
	both := Thread{Flows: flowsOf("manual/off", "auto/background")}
	for want, th := range map[string]Thread{
		"GitHub CI: checks (no workflow is recorded). Merges wait":             {},
		`GitHub CI: background (by workflow "auto/background"). Nothing waits`: both,
		`GitHub CI: off (by workflow "pr/off"). The platform does not read`:    {Flows: flowsOf("pr/off")},
		`GitHub CI: checks (by workflow "old"). Merges wait`:                   {Flows: []ThreadFlow{{Name: "old", Delivery: "pr"}}},
	} {
		if got := CISays(th); !strings.HasPrefix(got, want) {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if got := DeliveredAs(both); got != `manual (by workflow "manual/off")` {
		t.Errorf("delivered as %q", got)
	}
}

// TestThreadDeliverySQL: store.ThreadDelivery answers as DeliveryOfThread, for its cases and every
// combination of up to two flows and a pull request.
func TestThreadDeliverySQL(t *testing.T) {
	w := newStaffWorld(t)
	pr := 7
	cases := deliveryCases()
	values := []string{"follow", "report", "auto", "pr", "manual", "later"}
	lists := [][]ThreadFlow{nil, {}}
	for _, a := range values {
		lists = append(lists, flowsOf(a))
		for _, b := range values {
			lists = append(lists, flowsOf(a, b))
		}
	}
	for _, flows := range lists {
		for _, number := range []*int{nil, &pr} {
			cases = append(cases, deliveryCase{t: Thread{Flows: flows, PRNumber: number}})
		}
	}
	for _, c := range cases {
		var got string
		err := store.QueryRow(w.ctx, w.s.Pool, `SELECT `+store.ThreadDelivery+` FROM (SELECT $1::jsonb AS flows, $2::int AS pr_number) t`,
			string(jsonOf(c.t.Flows)), c.t.PRNumber).Scan(&got)
		if want := DeliveryOfThread(c.t).Value; err != nil || got != want {
			t.Errorf("%s %+v: SQL %q (%v), Go %q", c.name, c.t, got, err, want)
		}
	}
}

// TestSetThreadFlowsNeverLoosens: the first flows are free; after them (or with a pull request
// open) others may only keep the delivery or make it stricter, and they cannot be cleared.
func TestSetThreadFlowsNeverLoosens(t *testing.T) {
	w := newStaffWorld(t)
	pr := 7
	for _, c := range []struct {
		name     string
		from     Thread
		to       []string
		loosened bool
	}{
		{"the first ones", Thread{}, []string{"auto"}, false},
		{"the first ones with a PR open", Thread{PRNumber: &pr}, []string{"auto"}, true},
		{"stricter with a PR open", Thread{PRNumber: &pr}, []string{"manual"}, false},
		{"none, none before", Thread{PRNumber: &pr}, nil, false},
		{"stricter", Thread{Flows: flowsOf("auto")}, []string{"auto", "manual"}, false},
		{"the same", Thread{Flows: flowsOf("pr")}, []string{"pr"}, false},
		{"looser", Thread{Flows: flowsOf("manual")}, []string{"auto"}, true},
		{"one dropped", Thread{Flows: flowsOf("manual", "auto")}, []string{"auto"}, true},
		{"report, whose PR would be pr", Thread{Flows: flowsOf("report")}, []string{"auto"}, true},
		{"report to code", Thread{Flows: flowsOf("report")}, []string{"pr"}, false},
		{"CI looser", Thread{Flows: flowsOf("pr/checks")}, []string{"pr/background"}, true},
		{"CI looser, delivery stricter", Thread{Flows: flowsOf("auto/background")}, []string{"manual/off"}, true},
		{"CI stricter", Thread{Flows: flowsOf("pr/off")}, []string{"pr/background"}, false},
		{"the stricter CI dropped", Thread{Flows: flowsOf("pr/checks", "pr/off")}, []string{"pr/off"}, true},
		{"CI looser than a flow recorded without ci", Thread{Flows: flowsOf("pr")}, []string{"pr/background"}, true},
		{"the first ones with a PR open, CI looser", Thread{PRNumber: &pr}, []string{"pr/background"}, true},
		{"the first ones, CI looser", Thread{}, []string{"pr/off"}, false},
		{"cleared", Thread{Flows: flowsOf("manual")}, nil, true},
	} {
		th := w.thread(c.name)
		th.Flows, th.PRNumber = c.from.Flows, c.from.PRNumber
		err := w.s.InTx(w.ctx, func(tx *Tx) error { return SetThreadFlows(w.ctx, tx, th, flowsOf(c.to...)) })
		if (err != nil) != c.loosened || (c.loosened && !errors.Is(err, ErrDeliveryLoosened)) {
			t.Errorf("%s: %v", c.name, err)
		}
		if says := "GitHub CI from "; c.loosened && strings.Contains(err.Error(), says) != strings.Contains(c.name, "CI") {
			t.Errorf("%s: %v", c.name, err)
		}
		got, err := ThreadByID(w.ctx, w.s.Pool, th.ID)
		if want := len(c.to); err != nil || (!c.loosened && len(got.Flows) != want) || (c.loosened && len(got.Flows) != 0) {
			t.Errorf("%s: stored %+v %v", c.name, got.Flows, err)
		}
	}
}

// TestLegacyMergePolicy: merge_policy, which older clients judge an acceptance by, is how the
// thread is delivered; report, which they do not know, reads as pr. The project's own is not read.
func TestLegacyMergePolicy(t *testing.T) {
	w := newStaffWorld(t)
	w.exec(`UPDATE at_projects SET merge_policy = 'manual' WHERE id = 'p1'`)
	for flow, want := range map[string]string{"": "pr", "pr": "pr", "auto": "auto", "manual": "manual", "report": "pr"} {
		th := w.thread("legacy")
		flows := []ThreadFlow{}
		if flow != "" {
			flows = flowsOf(flow)
		}
		w.exec(`UPDATE at_threads SET status = 'review', flows = $2::jsonb WHERE id = $1`, th.ID, string(jsonOf(flows)))
		th, err := ThreadByID(w.ctx, w.s.Pool, th.ID)
		if err != nil {
			t.Fatal(err)
		}
		v, err := w.s.ThreadViewOf(w.ctx, w.s.Pool, th)
		if err != nil || v.MergePolicy != want {
			t.Errorf("%q: merge_policy %q %v", flow, v.MergePolicy, err)
		}
	}
}
