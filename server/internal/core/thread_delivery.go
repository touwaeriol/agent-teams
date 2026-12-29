package core

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// How a thread is delivered, as the last step of its workflows says: report is the result itself,
// without a pull request, and what a workflow without that step comes to.
const (
	DeliverPR     = "pr"
	DeliverAuto   = "auto" // the lead merges (merge_pr); named when the platform did
	DeliverManual = "manual"
	DeliverReport = "report"
)

// What the workflow asks of the lead about GitHub CI, the other half of that step. The platform only passes it on
// (CIHow): it neither waits for the checks nor watches them, whatever the mode.
const (
	CIModeChecks     = "checks"
	CIModeBackground = "background"
	CIModeOff        = "off"
)

// Where a thread's delivery comes from.
const (
	DeliveryFromFlow = "flow"
	DeliveryFromNone = "none"
)

// DeliveryHow tells a lead who merges and how the thread ends, for each delivery.
var DeliveryHow = map[string]string{
	DeliverPR:     "A person merges: you wrap up with finish, and the PR stays open for a person to merge on GitHub. Do not merge it.",
	DeliverAuto:   "You, the lead, merge: call merge_pr, then wrap up with finish. The platform only reminds you, it does not merge by itself.",
	DeliverManual: "The user accepts the PR on the page; only then the platform merges it, which ends the thread. Do not merge it.",
	DeliverReport: "Your final report (finish) is the result, no PR is needed: changes on the thread branch stay there, so name the branch and what is on it in the report. A PR opened anyway is delivered as pr.",
}

// CIHow is what each CI mode asks of the lead, as steps to follow.
var CIHow = map[string]string{
	CIModeChecks: "Before you merge or wrap up, see the PR's GitHub checks pass yourself. After open_pr wait for them in a background command (gh pr checks <number> -R <owner/repo> --watch; its end wakes you) or set a wake-up with schedule_create, and end the turn; do not poll in a loop. " +
		"All passed: go on to merge_pr or finish (when the user accepts the PR, tell them the checks passed). One failed: have a sub-agent fix it, merge the fix and wait again. No check appears within a few minutes: see whether the workflow has to be started by hand; when there still is none, say so in the final report, do not count it as passed. merge_branch does not wait for CI. " + ciOnYou,
	CIModeBackground: "Do not wait for GitHub CI: judge a sub-agent's work by the local checks in its report_result and go on. Right before you wrap up look at the PR's checks once (gh pr checks <number> -R <owner/repo>): have a sub-agent fix what already failed, and name what still runs in the final report. " + ciOnYou,
	CIModeOff:        "Neither look at GitHub CI nor wait for it: judge a sub-agent's work by the local checks in its report_result. " + ciOnYou,
}

const ciOnYou = "The platform holds nothing back for CI and does not tell you when a check passes or fails."

// ThreadFlow is a workflow a thread's lead works by, as it was when the lead recorded it: later
// edits of the workflow do not change how a running thread ends.
type ThreadFlow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Delivery string `json:"delivery" enum:"pr,auto,manual,report"`
	CI       string `json:"ci" enum:"checks,background,off"` // read with DeliveryOfThread: 2.2.4 records none
	// NoDelivery: it has no delivery step, the work done is the end. Delivery is then report, which is how 2.2.4 reads it.
	NoDelivery bool `json:"no_delivery,omitempty" doc:"The workflow has no delivery step: the thread ends when the work is done, and delivery and ci count for nothing"`
}

// ThreadDelivery is how a thread ends and what decided it.
type ThreadDelivery struct {
	Value  string `json:"value" enum:"pr,auto,manual,report" doc:"pr = the PR is left for a person to merge; auto = the thread's lead merges it; manual = merged once the user accepts; report = no pull request, the report is the result"`
	CI     string `json:"ci" enum:"checks,background,off" doc:"What the lead does about GitHub CI (the platform enforces none of it): checks = it waits for the PR's checks to pass before it merges or wraps up; background = it does not wait, and looks at them once before it wraps up; off = it does not look"`
	Source string `json:"source" enum:"flow,none" doc:"flow = its recorded workflows (for value and ci each the strictest of several); none = no workflow recorded, always pr and off"`
}

// strictness orders the values of one part of the delivery step, the loosest first. A value the platform
// does not know counts as the strictest.
type strictness []string

var (
	deliveries = strictness{DeliverReport, DeliverAuto, DeliverPR, DeliverManual} // report only counts when every flow says so; when in doubt the user decides
	ciModes    = strictness{CIModeOff, CIModeBackground, CIModeChecks}
)

func (s strictness) known(v string) string {
	if slices.Contains(s, v) {
		return v
	}
	return s[len(s)-1]
}

func (s strictness) rank(v string) int { return slices.Index(s, s.known(v)) }

// deciding is the flow whose value (of) is the strictest, the first of equals (false: there is none).
func (s strictness) deciding(flows []ThreadFlow, of func(ThreadFlow) string) (ThreadFlow, bool) {
	if len(flows) == 0 {
		return ThreadFlow{}, false
	}
	return slices.MaxFunc(flows, func(a, b ThreadFlow) int { return s.rank(of(a)) - s.rank(of(b)) }), true
}

// KnownDelivery is v, or manual for a value the platform does not know.
func KnownDelivery(v string) string { return deliveries.known(v) }

// withStep is the flows that say how a thread is delivered: those with a delivery step, or all when none has one.
func withStep(flows []ThreadFlow) []ThreadFlow {
	if out := slices.DeleteFunc(slices.Clone(flows), func(f ThreadFlow) bool { return f.NoDelivery }); len(out) > 0 {
		return out
	}
	return flows
}

func decidingFlow(flows []ThreadFlow) (ThreadFlow, bool) {
	return deliveries.deciding(withStep(flows), func(f ThreadFlow) string { return f.Delivery })
}

func decidingCI(flows []ThreadFlow) (ThreadFlow, bool) {
	return ciModes.deciding(withStep(flows), func(f ThreadFlow) string { return f.CI })
}

// ErrDeliveryLoosened: recording other flows would deliver the thread with less say for the user.
var ErrDeliveryLoosened = errors.New("the flows would loosen how the thread is delivered")

// DeliveryOfThread is the one rule for how a thread is delivered: for the delivery and for GitHub CI, each by
// itself, the strictest of its flows with a delivery step; report and off when none of them has one, pr and off
// without a flow, and pr for a pull request opened under report.
// SQL of the value: store.ThreadDelivery.
func DeliveryOfThread(t Thread) ThreadDelivery {
	f, ok := decidingFlow(t.Flows)
	if !ok {
		return ThreadDelivery{Value: DeliverPR, CI: CIModeOff, Source: DeliveryFromNone}
	}
	c, _ := decidingCI(t.Flows)
	d := ThreadDelivery{Value: KnownDelivery(f.Delivery), CI: ciModes.known(c.CI), Source: DeliveryFromFlow}
	if f.NoDelivery {
		d.Value, d.CI = DeliverReport, CIModeOff
	}
	if d.Value == DeliverReport && t.PRNumber != nil {
		d.Value = DeliverPR
	}
	return d
}

// DeliveredAs names the thread's delivery and the workflow it comes from, for its lead.
func DeliveredAs(t Thread) string {
	v := DeliveryOfThread(t).Value
	f, ok := decidingFlow(t.Flows)
	switch {
	case f.NoDelivery && v != DeliverReport:
		return fmt.Sprintf("%s (workflow %q has no delivery step, but a PR was opened)", v, f.Name)
	case ok && f.Delivery == DeliverReport && v != DeliverReport:
		return fmt.Sprintf("%s (workflow %q delivers a report, but a PR was opened)", v, f.Name)
	}
	return v + " " + byFlow(f, ok)
}

// NoDeliveryStep: none of the workflows recorded on the thread has a delivery step, so it ends when the work is done.
func NoDeliveryStep(t Thread) bool {
	f, ok := decidingFlow(t.Flows)
	return ok && f.NoDelivery
}

// CITreatedAs names the thread's CI mode and the workflow it comes from, which may be another than the delivery's.
func CITreatedAs(t Thread) string {
	f, ok := decidingCI(t.Flows)
	return DeliveryOfThread(t).CI + " " + byFlow(f, ok)
}

// CISays tells a lead what its thread's workflows ask of it about GitHub CI and which one does.
func CISays(t Thread) string {
	return "GitHub CI: " + CITreatedAs(t) + ". " + CIHow[DeliveryOfThread(t).CI]
}

func byFlow(f ThreadFlow, ok bool) string {
	switch {
	case !ok:
		return "(no workflow is recorded)"
	case f.NoDelivery:
		return fmt.Sprintf("(workflow %q has no delivery step)", f.Name)
	}
	return fmt.Sprintf("(by workflow %q)", f.Name)
}

// SetThreadFlows records the workflows the lead of the thread (locked) works by. Once some are
// recorded, or a pull request is open, others may only keep the delivery or make it stricter
// (ErrDeliveryLoosened): a lead must not get around the user's acceptance by naming another flow. Their CI mode may
// change either way: the platform enforces none.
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
		return deliveries.rank(DeliveryOfThread(old).Value) > deliveries.rank(DeliveryOfThread(next).Value)
	})
}
