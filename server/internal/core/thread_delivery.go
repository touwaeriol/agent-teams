package core

import (
	"context"
	"errors"
	"slices"
)

// How a thread is delivered: at_projects.merge_policy has the first three; a flow may also say
// follow (the project's) and, like a thread, report (the report is the result, no pull request).
const (
	DeliverPR     = "pr"
	DeliverAuto   = "auto"
	DeliverManual = "manual"
	DeliverReport = "report"
	DeliverFollow = "follow"
)

// Where a thread's delivery comes from.
const (
	DeliveryFromThread  = "thread"
	DeliveryFromFlow    = "flow"
	DeliveryFromProject = "project"
)

// ThreadFlow is a workflow a thread's lead works by, as it was when the lead recorded it: later
// edits of the workflow do not change how a running thread ends.
type ThreadFlow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Delivery string `json:"delivery" enum:"follow,pr,auto,manual,report"`
}

// ThreadDelivery is how a thread ends and what decided it.
type ThreadDelivery struct {
	Value  string `json:"value" enum:"pr,auto,manual,report" doc:"report = no pull request, the report is the result; the others as merge_policy"`
	Source string `json:"source" enum:"thread,flow,project" doc:"thread = the user set it for this thread; flow = its workflows (the strictest of several); project = the project's merge_policy"`
}

// strictness orders the deliveries of several flows: report only counts when every flow says so.
var strictness = []string{DeliverReport, DeliverAuto, DeliverPR, DeliverManual}

// ErrDeliveryLoosened: recording other flows would deliver the thread with less say for the user.
var ErrDeliveryLoosened = errors.New("the flows would loosen how the thread is delivered")

// known is v, or manual for a value the platform does not know: when in doubt the user decides.
func known(v string) string {
	if slices.Contains(strictness, v) {
		return v
	}
	return DeliverManual
}

func stricter(a, b string) bool { return slices.Index(strictness, a) > slices.Index(strictness, b) }

// DeliveryOfThread is the one rule for how a thread is delivered: the user's choice for it, else the
// strictest of its flows, else the project's policy. A pull request opened under report goes by
// the project. A project that cannot be read has the policy ”, which is manual. SQL:
// store.ThreadDelivery.
func DeliveryOfThread(t Thread, policy string) ThreadDelivery {
	policy = known(policy)
	d := chosenDelivery(t, policy)
	if d.Value == DeliverReport && t.PRNumber != nil {
		return ThreadDelivery{Value: policy, Source: DeliveryFromProject}
	}
	return d
}

func chosenDelivery(t Thread, policy string) ThreadDelivery {
	if t.Delivery != "" {
		return ThreadDelivery{Value: t.Delivery, Source: DeliveryFromThread}
	}
	best := ThreadDelivery{Source: DeliveryFromProject}
	for _, f := range t.Flows {
		d := ThreadDelivery{Value: known(f.Delivery), Source: DeliveryFromFlow}
		if f.Delivery == DeliverFollow {
			d = ThreadDelivery{Value: policy, Source: DeliveryFromProject}
		}
		if stricter(d.Value, best.Value) {
			best = d
		}
	}
	if best.Value == "" {
		best.Value = policy
	}
	return best
}

// SetThreadFlows records the workflows the lead of the thread (locked) works by. Once some are
// recorded, or a pull request is open, others may only keep the delivery or make it stricter
// (ErrDeliveryLoosened): a lead must not get around the user's acceptance by naming another flow.
// Clearing them is refused too: the next ones would pass as the first.
func SetThreadFlows(ctx context.Context, tx *Tx, t Thread, flows []ThreadFlow, policy string) error {
	recorded := len(t.Flows) > 0
	if (recorded && len(flows) == 0) || ((recorded || t.PRNumber != nil) && loosens(t, flows, policy)) {
		return ErrDeliveryLoosened
	}
	if err := UpdateThread(ctx, tx, t.ID, map[string]any{"flows": jsonOf(orEmpty(flows))}); err != nil {
		return err
	}
	tx.NotifyProjectWaiting(t.ProjectID) // an acceptance may start waiting on the user
	return nil
}

// loosens compares the flows alone (the user may take back their own choice for the thread), as
// the thread is and with a pull request, under which report goes by the project.
func loosens(t Thread, flows []ThreadFlow, policy string) bool {
	t.Delivery = ""
	opened := t
	opened.PRNumber = new(int)
	return slices.ContainsFunc([]Thread{t, opened}, func(old Thread) bool {
		next := old
		next.Flows = flows
		return stricter(DeliveryOfThread(old, policy).Value, DeliveryOfThread(next, policy).Value)
	})
}
