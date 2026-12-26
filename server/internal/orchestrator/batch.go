package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// What a batch summary shows of its threads: this many, their titles cut to this many characters.
const (
	batchListed = 30
	batchTitle  = 60
)

// upNote is what the coordinator (a subthread's parent lead) is to be told about a thread: the
// arguments of notifyCoordinator.
type upNote struct {
	thread     core.Thread
	next, line string
}

// batchAction is one of the user's actions on several threads. run gets the locked thread and returns
// the threads it changed and what to report upward (nil: nothing).
type batchAction struct {
	audit     string // the action name of the single route in at_audit_log
	summary   string // the report about several threads, %d of them
	unchanged func(t core.Thread) bool
	run       func(o *Orchestrator, ctx context.Context, tx *core.Tx, t core.Thread) ([]core.Thread, *upNote, error)
}

var batchActions = map[string]batchAction{
	"complete": {audit: "thread_complete", summary: "用户在页面上把 %d 个任务标记为完成。",
		unchanged: func(t core.Thread) bool { return t.Status == "done" },
		run:       (*Orchestrator).batchComplete},
	"reopen": {audit: "thread_reopen", summary: "用户重新打开了 %d 个任务。",
		unchanged: func(t core.Thread) bool { return !core.ThreadEnded(t.Status) },
		run: func(o *Orchestrator, ctx context.Context, tx *core.Tx, t core.Thread) ([]core.Thread, *upNote, error) {
			next, err := o.reopenThread(ctx, tx, t, "user")
			return changed(t, !t.Solo(), next, reopenedLine(t), err)
		}},
	"archive": {audit: "thread_archive",
		unchanged: func(t core.Thread) bool { return t.Status == "archived" },
		run: func(o *Orchestrator, ctx context.Context, tx *core.Tx, t core.Thread) ([]core.Thread, *upNote, error) {
			list, err := o.Archive(ctx, tx, t.ID)
			return list, nil, err
		}},
	"unarchive": {audit: "thread_unarchive",
		unchanged: func(t core.Thread) bool { return t.Status != "archived" },
		run: func(o *Orchestrator, ctx context.Context, tx *core.Tx, t core.Thread) ([]core.Thread, *upNote, error) {
			return changed(t, false, "", "", o.Unarchive(ctx, tx, t))
		}},
	"pin":   pinAction("thread_pin", true),
	"unpin": pinAction("thread_unpin", false),
}

// batchComplete is Complete with the report left to the batch.
func (o *Orchestrator) batchComplete(ctx context.Context, tx *core.Tx, t core.Thread) ([]core.Thread, *upNote, error) {
	if err := completable(ctx, tx, t); err != nil {
		return nil, nil, err
	}
	report, err := o.changeStatus(ctx, tx, t, "done", "")
	return changed(t, report, "done", completedByUser, err)
}

func pinAction(audit string, pinned bool) batchAction {
	return batchAction{audit: audit,
		unchanged: func(t core.Thread) bool { return (t.PinnedAt != nil) == pinned },
		run: func(_ *Orchestrator, ctx context.Context, tx *core.Tx, t core.Thread) ([]core.Thread, *upNote, error) {
			if err := core.SetThreadPinned(ctx, tx, t.ID, pinned); err != nil {
				return nil, nil, err
			}
			return changed(t, false, "", "", tx.EmitThread(ctx, t.ID))
		}}
}

// changed is the result of an action that changed t alone.
func changed(t core.Thread, report bool, next, line string, err error) ([]core.Thread, *upNote, error) {
	if err != nil {
		return nil, nil, err
	}
	if !report {
		return []core.Thread{t}, nil, nil
	}
	return []core.Thread{t}, &upNote{thread: t, next: next, line: line}, nil
}

// BatchSkip is a thread a batch left as it was (No 0: not one of the project's).
type BatchSkip struct {
	ID  string
	No  int
	Err error
}

// Batch does one action to the user's threads of a project, each in a transaction of its own, so one
// refused (skipped with its error, ErrUnchanged when it is as asked already) leaves the others alone.
// done are the threads that changed, subthreads archived with their parent included. The coordinator and
// the parents' leads are told once each, after the last thread.
func (o *Orchestrator) Batch(ctx context.Context, userID, projectID, action string, ids []string) (done []core.Thread, skipped []BatchSkip, err error) {
	act, ok := batchActions[action]
	if !ok {
		return nil, nil, ErrBadState
	}
	var notes []upNote
	seen := map[string]bool{} // done already: named twice, or archived with its parent
	for _, id := range ids {
		if seen[id] {
			continue
		}
		if ctx.Err() != nil { // the caller is gone: what is done is still reported
			break
		}
		seen[id] = true
		no, list, note, err := o.batchOne(ctx, userID, projectID, act, id)
		if err != nil {
			skipped = append(skipped, BatchSkip{ID: id, No: no, Err: err})
			continue
		}
		for _, t := range list {
			seen[t.ID] = true
		}
		done = append(done, list...)
		if note != nil {
			notes = append(notes, *note)
		}
	}
	o.reportBatch(context.WithoutCancel(ctx), act.summary, notes)
	return done, skipped, ctx.Err()
}

func (o *Orchestrator) batchOne(ctx context.Context, userID, projectID string, act batchAction, id string) (no int, list []core.Thread, note *upNote, err error) {
	t, err := core.ThreadOfUser(ctx, o.core.Pool, userID, id)
	if err == nil && t.ProjectID != projectID {
		err = core.ErrNotFound
	}
	if err != nil {
		return 0, nil, nil, err
	}
	err = o.inTxRetry(ctx, func(tx *core.Tx) error {
		cur, _, err := core.LockThreadTree(ctx, tx, id)
		if err != nil {
			return err
		}
		if act.unchanged(cur) {
			return ErrUnchanged
		}
		detail, _ := json.Marshal(map[string]any{"from": cur.Status, "batch": true})
		if err := o.store.On(tx).Audit(ctx, store.AuditEntry{UserID: &userID, Actor: "user:" + userID, Action: act.audit,
			TargetType: "thread", TargetID: id, Detail: detail}); err != nil {
			return err
		}
		list, note, err = act.run(o, ctx, tx, cur)
		return err
	})
	return t.No, list, note, err
}

// reportBatch tells everyone who hears about the threads (the coordinator, the parents' leads) once: about
// one thread as the single action does, about several in one summary. A failure is only logged.
func (o *Orchestrator) reportBatch(ctx context.Context, summary string, notes []upNote) {
	if len(notes) == 0 {
		return
	}
	o.WarmProject(ctx, notes[0].thread.ProjectID) // the message may open a session
	var order []string
	byParent := map[string][]upNote{} // "" = the coordinator
	for _, n := range notes {
		to := ""
		if parent, err := reportsTo(ctx, o.core.Pool, n.thread); err != nil {
			o.log.Warn("batch report: load parent", "thread_id", n.thread.ID, "err", err)
		} else if parent != nil {
			to = parent.ID
		}
		if byParent[to] == nil {
			order = append(order, to)
		}
		byParent[to] = append(byParent[to], n)
	}
	for _, to := range order {
		group := byParent[to]
		if len(group) == 1 {
			o.notifyAfterCommit(ctx, group[0].thread, group[0].next, group[0].line)
			continue
		}
		if err := o.inTxRetry(ctx, func(tx *core.Tx) error { return o.deliverBatch(ctx, tx, to, fmt.Sprintf(summary, len(group)), group) }); err != nil {
			o.log.Warn("batch report", "project_id", group[0].thread.ProjectID, "parent_id", to, "threads", len(group), "err", err)
		}
	}
}

// deliverBatch posts the summary of notes to the lead of thread parentID ("": the coordinator).
func (o *Orchestrator) deliverBatch(ctx context.Context, tx *core.Tx, parentID, head string, notes []upNote) error {
	to, conv, err := o.batchReader(ctx, tx, parentID, notes[0].thread)
	if err != nil {
		return err
	}
	text := batchText(head, notes, func(n upNote) string {
		if n.next != "done" {
			return ""
		}
		return mergedLine(ctx, tx, n.thread.ID)
	})
	ev := core.SystemEvent{Type: core.EventThreadStatus, Title: batchTitles(notes), Status: notes[0].next}
	if slices.ContainsFunc(notes, func(n upNote) bool { return n.next != notes[0].next }) {
		ev.Status = ""
	}
	_, err = o.Deliver(ctx, tx, to, Delivery{Text: text, Kind: "system", Priority: "later", Record: core.EventRecord(conv, text, ev, nil)})
	return err
}

// batchReader is the lead of thread parentID and its conversation; the coordinator for "" or a parent
// that ended or went since the threads were grouped (it is locked: it does not end before the message).
func (o *Orchestrator) batchReader(ctx context.Context, tx *core.Tx, parentID string, t core.Thread) (core.Employee, string, error) {
	if parentID != "" {
		parent, err := core.LockThread(ctx, tx, parentID)
		if err == nil && !core.ThreadEnded(parent.Status) {
			lead, err := core.Lead(ctx, tx, parentID)
			return lead, parentID, err
		}
		if ignoreNotFound(err) != nil {
			return core.Employee{}, "", err
		}
	}
	return o.ensureCoordinatorTx(ctx, tx, t.UserID, t.ProjectID)
}

// batchText is the summary: "[Threads · 5] head", then "#12 · title · done" per thread as in a single
// report, with what extra adds.
func batchText(head string, notes []upNote, extra func(upNote) string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Threads · %d] %s", len(notes), head)
	for _, n := range notes[:min(len(notes), batchListed)] {
		fmt.Fprintf(&b, "\n#%d · %s · %s%s", n.thread.No, clipRunes(n.thread.Title, batchTitle), n.next, extra(n))
	}
	if more := len(notes) - batchListed; more > 0 {
		fmt.Fprintf(&b, "\n还有 %d 个没有列出，用 list_threads 查看。", more)
	}
	return b.String()
}

// batchTitles is the event's one line: the numbers (core.EventRecord cuts it).
func batchTitles(notes []upNote) string {
	nos := make([]string, len(notes))
	for i, n := range notes {
		nos[i] = fmt.Sprintf("#%d", n.thread.No)
	}
	return fmt.Sprintf("%d 个任务：%s", len(notes), strings.Join(nos, "、"))
}
