package core

import (
	"context"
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

// DeliveryOfThread is the one rule for how a thread is delivered: the user's choice for it, else the
// strictest of its flows, else the project's policy. A pull request opened under report goes by
// the project.
func DeliveryOfThread(t Thread, policy string) ThreadDelivery {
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
		d := ThreadDelivery{Value: f.Delivery, Source: DeliveryFromFlow}
		if f.Delivery == DeliverFollow {
			d = ThreadDelivery{Value: policy, Source: DeliveryFromProject}
		}
		if slices.Index(strictness, d.Value) > slices.Index(strictness, best.Value) {
			best = d
		}
	}
	if best.Value == "" {
		best.Value = policy
	}
	return best
}

// SetThreadFlows records the workflows the thread's lead works by.
func SetThreadFlows(ctx context.Context, tx *Tx, threadID string, flows []ThreadFlow) error {
	return UpdateThread(ctx, tx, threadID, map[string]any{"flows": jsonOf(orEmpty(flows))})
}
