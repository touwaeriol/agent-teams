package core

import (
	"errors"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func flowsOf(ds ...string) []ThreadFlow {
	out := []ThreadFlow{}
	for _, d := range ds {
		out = append(out, ThreadFlow{ID: "wf_" + d, Name: d, Delivery: d})
	}
	return out
}

type deliveryCase struct {
	name   string
	t      Thread
	policy string
	want   ThreadDelivery
}

func deliveryCases() []deliveryCase {
	pr := 7
	return []deliveryCase{
		{"nothing set", Thread{}, "auto", ThreadDelivery{"auto", "project"}},
		{"thread wins over flows", Thread{Delivery: "auto", Flows: flowsOf("manual")}, "pr", ThreadDelivery{"auto", "thread"}},
		{"one flow", Thread{Flows: flowsOf("auto")}, "manual", ThreadDelivery{"auto", "flow"}},
		{"strictest of several", Thread{Flows: flowsOf("auto", "manual", "pr")}, "auto", ThreadDelivery{"manual", "flow"}},
		{"report with a code flow", Thread{Flows: flowsOf("report", "auto")}, "pr", ThreadDelivery{"auto", "flow"}},
		{"all report", Thread{Flows: flowsOf("report", "report")}, "pr", ThreadDelivery{"report", "flow"}},
		{"follow is the project's", Thread{Flows: flowsOf("follow")}, "pr", ThreadDelivery{"pr", "project"}},
		{"follow counts with the project's policy", Thread{Flows: flowsOf("follow", "auto")}, "manual", ThreadDelivery{"manual", "project"}},
		{"report then a PR", Thread{Flows: flowsOf("report"), PRNumber: &pr}, "manual", ThreadDelivery{"manual", "project"}},
		{"thread's report then a PR", Thread{Delivery: "report", PRNumber: &pr}, "auto", ThreadDelivery{"auto", "project"}},
		{"a flow delivery it does not know", Thread{Flows: flowsOf("auto", "later")}, "auto", ThreadDelivery{"manual", "flow"}},
	}
}

// TestDeliveryOfThread: the user's choice for the thread, else the strictest of its flows (report
// only when every flow says so), else the project; a pull request opened under report goes by the
// project; what cannot be read or is unknown is manual.
func TestDeliveryOfThread(t *testing.T) {
	unread := deliveryCase{"project not readable", Thread{Flows: flowsOf("follow", "auto")}, "", ThreadDelivery{"manual", "project"}}
	for _, c := range append(deliveryCases(), unread) {
		if got := DeliveryOfThread(c.t, c.policy); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// TestThreadDeliverySQL: store.ThreadDelivery answers as DeliveryOfThread, for its cases and every
// combination of the user's choice, up to two flows, the project's policy and a pull request.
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
	for _, choice := range []string{"", "pr", "auto", "manual", "report"} {
		for _, flows := range lists {
			for _, policy := range []string{"pr", "auto", "manual"} {
				for _, number := range []*int{nil, &pr} {
					cases = append(cases, deliveryCase{t: Thread{Delivery: choice, Flows: flows, PRNumber: number}, policy: policy})
				}
			}
		}
	}
	for _, c := range cases {
		var got string
		err := store.QueryRow(w.ctx, w.s.Pool, `SELECT `+store.ThreadDelivery+` FROM
			(SELECT $1::text AS delivery, $2::jsonb AS flows, $3::int AS pr_number) t, (SELECT $4::text AS merge_policy) p`,
			c.t.Delivery, string(jsonOf(c.t.Flows)), c.t.PRNumber, c.policy).Scan(&got)
		if want := DeliveryOfThread(c.t, c.policy).Value; err != nil || got != want {
			t.Errorf("%s %+v policy %s: SQL %q (%v), Go %q", c.name, c.t, c.policy, got, err, want)
		}
	}
}

// TestSetThreadFlowsNeverLoosens: the first flows are free; after them (or with a pull request
// open) others may only keep the delivery or make it stricter, whatever the user chose for the
// thread meanwhile, and they cannot be cleared.
func TestSetThreadFlowsNeverLoosens(t *testing.T) {
	w := newStaffWorld(t)
	pr := 7
	for _, c := range []struct {
		name     string
		from     Thread
		policy   string
		to       []string
		loosened bool
	}{
		{"the first ones", Thread{}, "manual", []string{"auto"}, false},
		{"the first ones with a PR open", Thread{PRNumber: &pr}, "manual", []string{"auto"}, true},
		{"stricter with a PR open", Thread{PRNumber: &pr}, "auto", []string{"manual"}, false},
		{"none, none before", Thread{PRNumber: &pr}, "auto", nil, false},
		{"stricter", Thread{Flows: flowsOf("auto")}, "auto", []string{"auto", "manual"}, false},
		{"the same", Thread{Flows: flowsOf("pr")}, "manual", []string{"pr"}, false},
		{"looser", Thread{Flows: flowsOf("manual")}, "auto", []string{"auto"}, true},
		{"one dropped", Thread{Flows: flowsOf("manual", "auto")}, "auto", []string{"auto"}, true},
		{"follow replaced", Thread{Flows: flowsOf("follow")}, "manual", []string{"auto"}, true},
		{"report, whose PR would go by a manual project", Thread{Flows: flowsOf("report")}, "manual", []string{"auto"}, true},
		{"report to code", Thread{Flows: flowsOf("report")}, "auto", []string{"pr"}, false},
		{"under the user's own choice", Thread{Delivery: "auto", Flows: flowsOf("manual")}, "auto", []string{"auto"}, true},
		{"cleared", Thread{Flows: flowsOf("manual")}, "manual", nil, true},
	} {
		th := w.thread(c.name)
		th.Delivery, th.Flows, th.PRNumber = c.from.Delivery, c.from.Flows, c.from.PRNumber
		err := w.s.InTx(w.ctx, func(tx *Tx) error { return SetThreadFlows(w.ctx, tx, th, flowsOf(c.to...), c.policy) })
		if (err != nil) != c.loosened || (c.loosened && !errors.Is(err, ErrDeliveryLoosened)) {
			t.Errorf("%s: %v", c.name, err)
		}
		got, err := ThreadByID(w.ctx, w.s.Pool, th.ID)
		if want := len(c.to); err != nil || (!c.loosened && len(got.Flows) != want) || (c.loosened && len(got.Flows) != 0) {
			t.Errorf("%s: stored %+v %v", c.name, got.Flows, err)
		}
	}
}

// TestLegacyMergePolicy: merge_policy, which older clients judge an acceptance by, is how the
// thread is delivered; report, which they do not know, reads as the project's.
func TestLegacyMergePolicy(t *testing.T) {
	w := newStaffWorld(t)
	for _, c := range []struct{ project, flow, choice, want string }{
		{"auto", "", "", "auto"},
		{"auto", "manual", "", "manual"},
		{"pr", "manual", "", "manual"},
		{"manual", "auto", "", "auto"},
		{"auto", "auto", "manual", "manual"},
		{"manual", "report", "", "manual"},
		{"pr", "", "report", "pr"},
	} {
		w.exec(`UPDATE at_projects SET merge_policy = $1 WHERE id = 'p1'`, c.project)
		th := w.thread("legacy")
		flows := []ThreadFlow{}
		if c.flow != "" {
			flows = flowsOf(c.flow)
		}
		w.exec(`UPDATE at_threads SET status = 'review', delivery = $2, flows = $3::jsonb WHERE id = $1`, th.ID, c.choice, string(jsonOf(flows)))
		th, err := ThreadByID(w.ctx, w.s.Pool, th.ID)
		if err != nil {
			t.Fatal(err)
		}
		v, err := w.s.ThreadViewOf(w.ctx, w.s.Pool, th)
		if err != nil || v.MergePolicy != c.want {
			t.Errorf("%+v: merge_policy %q %v", c, v.MergePolicy, err)
		}
	}
}
