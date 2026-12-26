package core

import (
	"context"
	"errors"
	"slices"

	"github.com/touwaeriol/agent-teams/server/internal/store"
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
	cur := t
	cur.Flows = orEmpty(flows)
	return recordReviewOnDeliveryChange(ctx, tx, t, policy, cur, policy)
}

// SetThreadDelivery changes the user's delivery choice for a thread ("" = by its flows, then the
// project), recording a thread_review feed entry when a thread in review newly waits on the user.
func SetThreadDelivery(ctx context.Context, tx *Tx, threadID, delivery string) error {
	old, err := LockThread(ctx, tx, threadID)
	if err != nil {
		return err
	}
	if err := UpdateThread(ctx, tx, old.ID, map[string]any{"delivery": delivery}); err != nil {
		return err
	}
	var policy string
	if err := store.QueryRow(ctx, tx, `SELECT merge_policy FROM at_projects WHERE id = $1`, old.ProjectID).Scan(&policy); err != nil {
		return MapErr(err)
	}
	cur := old
	cur.Delivery = delivery
	return recordReviewOnDeliveryChange(ctx, tx, old, policy, cur, policy)
}

// MergePolicyChanged shows a project's new merge_policy on the going threads that follow it: their
// views are sent again, and those that now wait for the user's acceptance get their feed entry.
// Threads delivered by the user's own choice or by their flows are left alone. One transaction per
// thread, which locks the thread before the project as the merge loop does; what waits on the user
// is notified whatever failed.
func (s *Store) MergePolicyChanged(ctx context.Context, projectID, was, now string) error {
	ts, err := Threads(ctx, s.Pool, projectID, []string{"queued", "running", "waiting", "review", "paused"})
	errs := []error{err}
	for _, t := range ts {
		if DeliveryOfThread(t, was).Value != DeliveryOfThread(t, now).Value {
			errs = append(errs, s.InTx(ctx, func(tx *Tx) error { return showPolicyChange(ctx, tx, t.ID, was, now) }))
		}
	}
	errs = append(errs, s.InTx(ctx, func(tx *Tx) error { tx.NotifyProjectWaiting(projectID); return nil }))
	return errors.Join(errs...)
}

func showPolicyChange(ctx context.Context, tx *Tx, threadID, was, now string) error {
	t, err := LockThread(ctx, tx, threadID)
	if err != nil {
		return err
	}
	if err := recordReviewOnDeliveryChange(ctx, tx, t, was, t, now); err != nil {
		return err
	}
	return tx.EmitThread(ctx, t.ID)
}

func recordReviewOnDeliveryChange(ctx context.Context, tx *Tx, old Thread, oldPolicy string, cur Thread, curPolicy string) error {
	if cur.Solo() || AwaitsUser(old, oldPolicy) || !AwaitsUser(cur, curPolicy) {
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
