package core

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// How a thread is delivered, as the last step of its workflows says: report is the result itself,
// without a pull request.
const (
	DeliverPR     = "pr"
	DeliverAuto   = "auto" // the lead merges (merge_pr); named when the platform did
	DeliverManual = "manual"
	DeliverReport = "report"
)

// Where a thread's delivery comes from.
const (
	DeliveryFromFlow = "flow"
	DeliveryFromNone = "none"
)

// DeliveryHow tells a lead who merges and how the thread ends, for each delivery.
var DeliveryHow = map[string]string{
	DeliverPR:     "A person merges: once the PR checks pass you wrap up with finish, and the PR stays open for a person to merge on GitHub. Do not merge it.",
	DeliverAuto:   "You, the lead, merge: once the PR checks pass call merge_pr, then wrap up with finish. The platform only reminds you, it does not merge by itself.",
	DeliverManual: "The user accepts the PR on the page; only then the platform merges it, which ends the thread. Do not merge it.",
	DeliverReport: "Your final report (finish) is the result, no PR is needed: changes on the thread branch stay there, so name the branch and what is on it in the report. A PR opened anyway is delivered as pr.",
}

// ThreadFlow is a workflow a thread's lead works by, as it was when the lead recorded it: later
// edits of the workflow do not change how a running thread ends.
type ThreadFlow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Delivery string `json:"delivery" enum:"pr,auto,manual,report"`
}

// ThreadDelivery is how a thread ends and what decided it.
type ThreadDelivery struct {
	Value  string `json:"value" enum:"pr,auto,manual,report" doc:"pr = the PR is left for a person to merge; auto = the thread's lead merges it once the checks pass; manual = merged once the user accepts; report = no pull request, the report is the result"`
	Source string `json:"source" enum:"flow,none" doc:"flow = its recorded workflows (the strictest of several); none = no workflow recorded, always pr"`
}

// strictness orders the deliveries of several flows: report only counts when every flow says so.
var strictness = []string{DeliverReport, DeliverAuto, DeliverPR, DeliverManual}

// strict is v's place in strictness; one the platform does not know is manual: when in doubt the user decides.
func strict(v string) int { return slices.Index(strictness, KnownDelivery(v)) }

// KnownDelivery is v, or manual for a value the platform does not know.
func KnownDelivery(v string) string {
	if slices.Contains(strictness, v) {
		return v
	}
	return DeliverManual
}

// ErrDeliveryLoosened: recording other flows would deliver the thread with less say for the user.
var ErrDeliveryLoosened = errors.New("the flows would loosen how the thread is delivered")

// decidingFlow is the strictest of the flows, the first of equals (false: there is none).
func decidingFlow(flows []ThreadFlow) (ThreadFlow, bool) {
	if len(flows) == 0 {
		return ThreadFlow{}, false
	}
	return slices.MaxFunc(flows, func(a, b ThreadFlow) int { return strict(a.Delivery) - strict(b.Delivery) }), true
}

// DeliveryOfThread is the one rule for how a thread is delivered: the strictest of its flows, pr
// without one, and pr for a pull request opened under report. SQL: store.ThreadDelivery.
func DeliveryOfThread(t Thread) ThreadDelivery {
	f, ok := decidingFlow(t.Flows)
	switch {
	case !ok:
		return ThreadDelivery{Value: DeliverPR, Source: DeliveryFromNone}
	case f.Delivery == DeliverReport && t.PRNumber != nil:
		return ThreadDelivery{Value: DeliverPR, Source: DeliveryFromFlow}
	}
	return ThreadDelivery{Value: KnownDelivery(f.Delivery), Source: DeliveryFromFlow}
}

// DeliveredAs names the thread's delivery and the workflow it comes from, for its lead.
func DeliveredAs(t Thread) string {
	v := DeliveryOfThread(t).Value
	f, ok := decidingFlow(t.Flows)
	switch {
	case !ok:
		return v + " (no workflow is recorded)"
	case f.Delivery == DeliverReport && v != DeliverReport:
		return fmt.Sprintf("%s (workflow %q delivers a report, but a PR was opened)", v, f.Name)
	}
	return fmt.Sprintf("%s (by workflow %q)", v, f.Name)
}

// SetThreadFlows records the workflows the lead of the thread (locked) works by. Once some are
// recorded, or a pull request is open, others may only keep the delivery or make it stricter
// (ErrDeliveryLoosened): a lead must not get around the user's acceptance by naming another flow.
// Clearing them is refused too: the next ones would pass as the first.
func SetThreadFlows(ctx context.Context, tx *Tx, t Thread, flows []ThreadFlow) error {
	recorded := len(t.Flows) > 0
	if (recorded && len(flows) == 0) || ((recorded || t.PRNumber != nil) && loosens(t, flows)) {
		return ErrDeliveryLoosened
	}
	if err := UpdateThread(ctx, tx, t.ID, map[string]any{"flows": jsonOf(orEmpty(flows))}); err != nil {
		return err
	}
	cur := t
	cur.Flows = orEmpty(flows)
	return recordReviewOnDeliveryChange(ctx, tx, t, cur)
}

// recordReviewOnDeliveryChange adds the feed entry of a thread that now waits for the user's acceptance.
func recordReviewOnDeliveryChange(ctx context.Context, tx *Tx, old, cur Thread) error {
	if cur.Solo() || AwaitsUser(old) || !AwaitsUser(cur) {
		return nil
	}
	var kind string
	if err := store.QueryRow(ctx, tx, `SELECT kind FROM at_projects WHERE id = $1`, cur.ProjectID).Scan(&kind); err != nil || kind == store.KindSession {
		return MapErr(err)
	}
	f := reviewFeed(cur.ProjectID, cur.No, cur.Title, cur.PRNumber, cur.MergeError)
	f.UserID, f.ProjectID, f.ThreadID = cur.UserID, &cur.ProjectID, &cur.ID
	return AddFeed(ctx, tx, f)
}

// loosens compares the flows as the thread is and with a pull request, under which report is pr.
func loosens(t Thread, flows []ThreadFlow) bool {
	opened := t
	opened.PRNumber = new(int)
	return slices.ContainsFunc([]Thread{t, opened}, func(old Thread) bool {
		next := old
		next.Flows = flows
		return strict(DeliveryOfThread(old).Value) > strict(DeliveryOfThread(next).Value)
	})
}
