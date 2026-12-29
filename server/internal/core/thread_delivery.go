package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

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

// How a thread treats GitHub CI, the other half of that step: checks waits for the checks before a merge or an
// end, background reads them without waiting and reports failures, off never reads them.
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
	DeliverPR:     "A person merges: once the PR is ready (its checks passed, where GitHub CI is waited for) you wrap up with finish, and the PR stays open for a person to merge on GitHub. Do not merge it.",
	DeliverAuto:   "You, the lead, merge: once the PR is ready (its checks passed, where GitHub CI is waited for) call merge_pr, then wrap up with finish. The platform only reminds you, it does not merge by itself.",
	DeliverManual: "The user accepts the PR on the page; only then the platform merges it, which ends the thread. Do not merge it.",
	DeliverReport: "Your final report (finish) is the result, no PR is needed: changes on the thread branch stay there, so name the branch and what is on it in the report. A PR opened anyway is delivered as pr.",
}

// CIHow tells a lead what waits for GitHub CI and who hears of a failure, for each CI mode.
var CIHow = map[string]string{
	CIModeChecks:     "Merges wait for GitHub CI: merge_branch answers ci_running and merges once the checks pass (unless the project turned its merge gate off), and the wrap-up, merge_pr and the user's acceptance need the PR checks to pass. You are told when they pass or fail; a failure is yours to have fixed.",
	CIModeBackground: "Nothing waits for GitHub CI: merge_branch, the wrap-up, merge_pr and the user's acceptance go ahead while checks run or fail. Judge a sub-agent's work by the local checks in its report_result; do not wait for CI or set wake-ups to watch it. A check that fails later is reported to you while the thread goes on, to the coordinator once it ended or the PR is merged.",
	CIModeOff:        "The platform does not read GitHub CI: nothing waits for it, and nobody is told when it fails. Judge a sub-agent's work by the local checks in its report_result; do not wait for CI or set wake-ups to watch it.",
}

// ThreadFlow is a workflow a thread's lead works by, as it was when the lead recorded it: later
// edits of the workflow do not change how a running thread ends.
type ThreadFlow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Delivery string `json:"delivery" enum:"pr,auto,manual,report"`
	CI       string `json:"ci" enum:"checks,background,off"` // read with DeliveryOfThread: 2.2.4 records none
}

// ThreadDelivery is how a thread ends and what decided it.
type ThreadDelivery struct {
	Value  string `json:"value" enum:"pr,auto,manual,report" doc:"pr = the PR is left for a person to merge; auto = the thread's lead merges it once the checks pass; manual = merged once the user accepts; report = no pull request, the report is the result"`
	CI     string `json:"ci" enum:"checks,background,off" doc:"How GitHub CI is treated: checks = merges and the end wait for the checks; background = nothing waits, a failure is reported; off = the checks are not read"`
	Source string `json:"source" enum:"flow,none" doc:"flow = its recorded workflows (for value and ci each the strictest of several); none = no workflow recorded, always pr and checks"`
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

func decidingFlow(flows []ThreadFlow) (ThreadFlow, bool) {
	return deliveries.deciding(flows, func(f ThreadFlow) string { return f.Delivery })
}

func decidingCI(flows []ThreadFlow) (ThreadFlow, bool) {
	return ciModes.deciding(flows, func(f ThreadFlow) string { return f.CI })
}

// ErrDeliveryLoosened: recording other flows would deliver the thread with less say for the user, or wait
// less for GitHub CI. SetThreadFlows says which.
var ErrDeliveryLoosened = errors.New("the flows would loosen how the thread is delivered")

// DeliveryOfThread is the one rule for how a thread is delivered: for the delivery and for GitHub CI, each by
// itself, the strictest of its flows; pr and checks without one, and pr for a pull request opened under report.
// SQL of the value: store.ThreadDelivery.
func DeliveryOfThread(t Thread) ThreadDelivery {
	f, ok := decidingFlow(t.Flows)
	if !ok {
		return ThreadDelivery{Value: DeliverPR, CI: CIModeChecks, Source: DeliveryFromNone}
	}
	c, _ := decidingCI(t.Flows)
	d := ThreadDelivery{Value: KnownDelivery(f.Delivery), CI: ciModes.known(c.CI), Source: DeliveryFromFlow}
	if d.Value == DeliverReport && t.PRNumber != nil {
		d.Value = DeliverPR
	}
	return d
}

// CITightened reports a thread that waits for GitHub CI more than under mode, which a decision was made by.
func CITightened(mode string, t Thread) bool {
	return ciModes.rank(DeliveryOfThread(t).CI) > ciModes.rank(mode)
}

// DeliveredAs names the thread's delivery and the workflow it comes from, for its lead.
func DeliveredAs(t Thread) string {
	v := DeliveryOfThread(t).Value
	f, ok := decidingFlow(t.Flows)
	if ok && f.Delivery == DeliverReport && v != DeliverReport {
		return fmt.Sprintf("%s (workflow %q delivers a report, but a PR was opened)", v, f.Name)
	}
	return v + " " + byFlow(f, ok)
}

// CITreatedAs names the thread's CI mode and the workflow it comes from, which may be another than the delivery's.
func CITreatedAs(t Thread) string {
	f, ok := decidingCI(t.Flows)
	return DeliveryOfThread(t).CI + " " + byFlow(f, ok)
}

// CISays tells a lead how its thread treats GitHub CI, where that comes from and what it means.
func CISays(t Thread) string {
	return "GitHub CI: " + CITreatedAs(t) + ". " + CIHow[DeliveryOfThread(t).CI]
}

func byFlow(f ThreadFlow, ok bool) string {
	if !ok {
		return "(no workflow is recorded)"
	}
	return fmt.Sprintf("(by workflow %q)", f.Name)
}

// SetThreadFlows records the workflows the lead of the thread (locked) works by. Once some are
// recorded, or a pull request is open, others may only keep the delivery and the CI mode or make them
// stricter (ErrDeliveryLoosened): a lead must not get around the user's acceptance, or failing checks, by
// naming another flow.
// Clearing them is refused too: the next ones would pass as the first.
func SetThreadFlows(ctx context.Context, tx *Tx, t Thread, flows []ThreadFlow) error {
	recorded := len(t.Flows) > 0
	if recorded && len(flows) == 0 {
		return fmt.Errorf("%w: recorded flows cannot be cleared", ErrDeliveryLoosened)
	}
	if loose := loosened(t, flows); (recorded || t.PRNumber != nil) && len(loose) > 0 {
		return fmt.Errorf("%w: %s", ErrDeliveryLoosened, strings.Join(loose, ", "))
	}
	cur := t
	cur.Flows = orEmpty(flows)
	set := map[string]any{"flows": jsonOf(cur.Flows)}
	if t.PRState == "open" && CITightened(DeliveryOfThread(t).CI, cur) { // ready without the checks it now needs
		set["finish_nudged_at"], set["finish_escalated_at"] = nil, nil
	}
	if err := UpdateThread(ctx, tx, t.ID, set); err != nil {
		return err
	}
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

// loosened names what the flows would make looser than it is, now or with a pull request, under which report is pr.
func loosened(t Thread, flows []ThreadFlow) []string {
	opened := t
	opened.PRNumber = new(int)
	for _, old := range []Thread{t, opened} {
		next := old
		next.Flows = flows
		was, now := DeliveryOfThread(old), DeliveryOfThread(next)
		out := []string{}
		if deliveries.rank(was.Value) > deliveries.rank(now.Value) {
			out = append(out, fmt.Sprintf("the delivery from %s to %s", was.Value, now.Value))
		}
		if CITightened(now.CI, old) {
			out = append(out, fmt.Sprintf("GitHub CI from %s to %s", was.CI, now.CI))
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}
