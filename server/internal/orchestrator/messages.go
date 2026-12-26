package orchestrator

import (
	"github.com/touwaeriol/agent-teams/server/internal/blobgc"

	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/status"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func statusTouch(cause string) status.Observation {
	return status.Observation{Kind: status.Touch, Cause: cause}
}

// targetOf is the employee a conversation talks to (coordinator or thread lead).
func (o *Orchestrator) targetOf(ctx context.Context, tx *core.Tx, c core.Conversation) (core.Employee, error) {
	switch c.Kind {
	case "coordinator":
		emp, _, err := o.ensureCoordinatorTx(ctx, tx, c.UserID, deref(c.ProjectID))
		return emp, err
	case "thread":
		return core.Lead(ctx, tx, c.ID)
	}
	return core.Employee{}, core.ErrNotFound
}

// PostUserMessage stores the user's message and delivers it to the conversation's employee.
func (o *Orchestrator) PostUserMessage(ctx context.Context, userID, convID, content string, interrupt bool, meta map[string]any) (core.Message, error) {
	return o.PostUserMessageWith(ctx, UserMessage{UserID: userID, ConvID: convID, Content: content, Interrupt: interrupt, Meta: meta})
}

// TellCoordinator posts text to the project's coordinator as the user's message.
func (o *Orchestrator) TellCoordinator(ctx context.Context, userID, projectID, text string) error {
	_, conv, err := o.EnsureCoordinator(ctx, userID, projectID)
	if err != nil {
		return err
	}
	_, err = o.PostUserMessage(ctx, userID, conv, text, false, nil)
	return err
}

// UserMessage is what the user sends to a conversation.
type UserMessage struct {
	UserID, ConvID, Content string
	Interrupt               bool
	Meta                    map[string]any
	// Images are attachment ids of the conversation's project, in order (images, PDFs and
	// text files: a text file's content is put into the delivered text).
	Images []string
	// Deliver replaces Content in what the employee gets (an expanded custom command); the stored
	// message keeps Content.
	Deliver string
	// Context is appended to the delivered text only (the resolved @ references); the stored
	// message keeps the user's own words.
	Context string
}

// PostUserMessageWith stores the user's message (with any images) and delivers it. The GitHub
// reads a session open needs are made first, outside the transaction (WarmRepos): the delivery
// holds the project row, and every other delivery and event of the project waits for it.
func (o *Orchestrator) PostUserMessageWith(ctx context.Context, in UserMessage) (core.Message, error) {
	userID, convID, content, interrupt, meta := in.UserID, in.ConvID, in.Content, in.Interrupt, in.Meta
	if c, err := core.ConversationOfUser(ctx, o.core.Pool, userID, convID); err == nil && c.ProjectID != nil {
		o.WarmProject(ctx, *c.ProjectID)
	}
	var m core.Message
	err := o.core.InTx(ctx, func(tx *core.Tx) error {
		c, err := core.ConversationOfUser(ctx, tx, userID, convID)
		if err != nil {
			return err
		}
		if err := o.checkThreadOpen(ctx, tx, c); err != nil {
			return err
		}
		emp, err := o.targetOf(ctx, tx, c)
		if err != nil {
			return err
		}
		kind, prio := "chat", "next"
		if interrupt {
			kind, prio = "interrupt", "now"
		}
		images, err := o.messageImages(ctx, tx, c, in.Images)
		if err != nil {
			return err
		}
		if len(images) > 0 {
			meta = withImages(meta, images)
		}
		deliver := content
		if in.Deliver != "" {
			deliver = in.Deliver
		}
		text, files, err := o.inlineTexts(ctx, tx, c, deliver, images)
		if err != nil {
			return err
		}
		rec := &core.NewMessage{ConversationID: c.ID, Role: "user", Author: "user", Kind: kind, Content: content, Meta: meta}
		tag, err := messageTag(ctx, tx, c, rec)
		if err != nil {
			return err
		}
		answered, err := o.ChatAnswers(ctx, tx, c, emp, userID, content)
		if err != nil {
			return err
		}
		if err := core.UserRepliedIn(ctx, tx, c); err != nil {
			return err
		}
		m, err = o.Deliver(ctx, tx, emp, Delivery{Text: text + in.Context + answered + tag, Kind: "user", Priority: prio, Interrupt: interrupt, Record: rec, Attachments: files})
		return err
	})
	return m, err
}

// messageTag gives the coordinator the stored id of each user message ("[message_id: 42]" at
// the end), so forward_to_thread can name the messages it forwards.
func messageTag(ctx context.Context, tx *core.Tx, c core.Conversation, rec *core.NewMessage) (string, error) {
	if c.Kind != "coordinator" {
		return "", nil
	}
	id, err := core.NextMessageID(ctx, tx)
	if err != nil {
		return "", err
	}
	rec.ID = id
	return fmt.Sprintf("\n\n[message_id: %d]", id), nil
}

// messageImages loads the attached images; they must belong to the conversation's project.
func (o *Orchestrator) messageImages(ctx context.Context, tx *core.Tx, c core.Conversation, ids []string) ([]core.AttachmentRef, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > core.MaxMessageImages {
		return nil, ErrTooManyImages
	}
	list, err := core.UseAttachments(ctx, tx, deref(c.ProjectID), ids, o.core.AttachmentTTL)
	if err != nil {
		return nil, err
	}
	out := make([]core.AttachmentRef, len(list))
	for i, a := range list {
		out[i] = a.Ref()
	}
	return out, nil
}

// maxInlineText is the largest attached text file whose content goes into the message (design
// #58 §6.4): bigger ones are not inlined cut (half a file misleads), they travel as files only.
const maxInlineText = 60000

// inlineTexts puts the attached text files of up to maxInlineText bytes into the delivered text
// and returns the attachments that travel as files: all of them (#58: a daemon with
// attachments_v2 also gets the inlined ones as files and lists their paths; fitAttachments
// drops what an older daemon cannot take).
func (o *Orchestrator) inlineTexts(ctx context.Context, tx *core.Tx, c core.Conversation, text string, refs []core.AttachmentRef) (string, []core.AttachmentRef, error) {
	var ids []string
	for _, r := range refs {
		if core.IsInlineText(r.ContentType) && r.Size <= maxInlineText {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == 0 {
		return text, refs, nil
	}
	data, err := core.AttachmentTexts(ctx, tx, o.core.Blobs, deref(c.ProjectID), ids)
	if err != nil {
		return "", nil, err
	}
	var b strings.Builder
	b.WriteString(text)
	for _, r := range refs {
		body, ok := data[r.ID]
		if !ok {
			continue
		}
		fmt.Fprintf(&b, "%s\n```\n%s\n```", inlineHeader(r.Name), string(body))
	}
	return b.String(), refs, nil
}

// inlineHeader starts an attachment's inlined content in a delivered text; legacyFit looks for it
// to tell an old daemon whether a small text file really is in the text.
func inlineHeader(name string) string { return "\n\n[附件：" + name + "]" }

// clipText keeps the first n bytes of s on a rune boundary; the note says it was cut.
func clipText(s string, n int) (string, string) {
	if len(s) <= n {
		return s, ""
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n], fmt.Sprintf("，只取前 %d 字节", n)
}

func withImages(meta map[string]any, images []core.AttachmentRef) map[string]any {
	out := map[string]any{}
	for k, v := range meta {
		out[k] = v
	}
	out["attachments"] = images
	return out
}

// checkThreadOpen makes a thread conversation ready for the user's message: an archived thread
// refuses it (unarchive first), a finished one is reopened so the message wakes the lead.
func (o *Orchestrator) checkThreadOpen(ctx context.Context, tx *core.Tx, c core.Conversation) error {
	if c.Kind != "thread" {
		return nil
	}
	t, err := core.ThreadByID(ctx, tx, c.ID)
	if err != nil || !threadOver(t.Status) {
		return err
	}
	if t, err = core.LockThread(ctx, tx, c.ID); err != nil {
		return err
	}
	return o.reopenForMessage(ctx, tx, t)
}

// reopenForMessage refuses messages to an archived thread and reopens a done or failed one.
func (o *Orchestrator) reopenForMessage(ctx context.Context, tx *core.Tx, t core.Thread) error {
	switch {
	case t.Status == "archived":
		return ErrArchived
	case threadOver(t.Status):
		return o.Reopen(ctx, tx, t, "message")
	}
	return nil
}

// InterruptConversation stops the current turn of the conversation's employee.
func (o *Orchestrator) InterruptConversation(ctx context.Context, userID, convID string) error {
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		c, err := core.ConversationOfUser(ctx, tx, userID, convID)
		if err != nil {
			return err
		}
		emp, err := o.targetOf(ctx, tx, c)
		if err != nil {
			return err
		}
		return o.Interrupt(ctx, tx, emp, "user_stop")
	})
}

// userRepliedInThread is core.UserRepliedIn for the user's words recorded in a thread's conversation
// (whose id is the thread's) by another path than the chat box: forwarded, or said to a member.
func userRepliedInThread(ctx context.Context, tx *core.Tx, t core.Thread) error {
	return core.UserRepliedIn(ctx, tx, core.Conversation{ID: t.ID, UserID: t.UserID, ProjectID: &t.ProjectID})
}

// MessageMember sends the user's words straight to a member (also recorded in the thread conversation).
func (o *Orchestrator) MessageMember(ctx context.Context, t core.Thread, name, content string) (core.Message, error) {
	var m core.Message
	err := o.core.InTx(ctx, func(tx *core.Tx) error {
		cur, err := core.LockThread(ctx, tx, t.ID)
		if err != nil {
			return err
		}
		if err := o.reopenForMessage(ctx, tx, cur); err != nil {
			return err
		}
		emp, err := core.EmployeeByName(ctx, tx, t.ProjectID, &t.ID, name)
		if errors.Is(err, core.ErrNotFound) {
			return ErrNoEmployee
		}
		if err != nil {
			return err
		}
		deliver, cmd, err := composer.ExpandFor(ctx, tx, emp, content)
		if err != nil {
			return err
		}
		meta := map[string]any{"to": name}
		if cmd != nil {
			meta["command"] = cmd
		}
		if deliver == "" {
			deliver = content
		}
		if err := userRepliedInThread(ctx, tx, cur); err != nil {
			return err
		}
		rec := &core.NewMessage{ConversationID: t.ID, Role: "user", Author: "user", Kind: "chat", Content: content, Meta: meta}
		m, err = o.Deliver(ctx, tx, emp, Delivery{Text: "[用户直接对你说] " + deliver, Kind: "user", Priority: "next", Record: rec})
		return err
	})
	return m, err
}

// InterruptMember stops a member's current turn.
func (o *Orchestrator) InterruptMember(ctx context.Context, t core.Thread, name string) error {
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		emp, err := core.EmployeeByName(ctx, tx, t.ProjectID, &t.ID, name)
		if errors.Is(err, core.ErrNotFound) {
			return ErrNoEmployee
		}
		if err != nil {
			return err
		}
		return o.Interrupt(ctx, tx, emp, "user_stop")
	})
}

// RecordReply stores a coordinator/lead reply as a conversation message (tell_user).
func (o *Orchestrator) RecordReply(ctx context.Context, tx *core.Tx, e core.Employee, text string) error {
	_, err := o.recordReply(ctx, tx, e, text, nil)
	return err
}

// RecordSegment stores a paragraph the coordinator/lead finished mid-turn (a non-final text) so
// the chat shows it right away; the reply's other effects wait for the turn's final text.
// segmentID is the node's id of the paragraph ("" when it sent none), kept in meta.segment_id.
func (o *Orchestrator) RecordSegment(ctx context.Context, tx *core.Tx, e core.Employee, text, segmentID string) error {
	_, err := o.postLeader(ctx, tx, e, text, withSegmentID(map[string]any{core.SegmentMeta: true}, segmentID))
	return err
}

// RecordTurnReply stores a turn's final text. It usually repeats the turn's last paragraph, already
// shown as a segment (the same segment id, or else the same text): that message becomes the reply
// instead of a second copy.
func (o *Orchestrator) RecordTurnReply(ctx context.Context, tx *core.Tx, e core.Employee, text, segmentID string) error {
	text = strings.TrimSpace(text)
	conv, err := o.conversationOf(ctx, tx, e)
	if err != nil || text == "" {
		return err
	}
	promoted, err := core.PromoteSegment(ctx, tx, conv, e.Name, text, segmentID)
	if err != nil {
		return err
	}
	if promoted {
		return o.replied(ctx, tx, e, text)
	}
	_, err = o.recordReply(ctx, tx, e, text, withSegmentID(nil, segmentID))
	return err
}

// withSegmentID adds meta.segment_id when the node named the paragraph.
func withSegmentID(meta map[string]any, segmentID string) map[string]any {
	if segmentID == "" {
		return meta
	}
	if meta == nil {
		meta = map[string]any{}
	}
	meta[core.SegmentIDMeta] = segmentID
	return meta
}

// PostReply is RecordReply returning the stored message (zero ID for an empty text): notify_user
// points its system notification at it.
func (o *Orchestrator) PostReply(ctx context.Context, tx *core.Tx, e core.Employee, text string) (core.Message, error) {
	return o.recordReply(ctx, tx, e, text, nil)
}

// RecordFinalReport stores the lead's finish summary as its final report on the thread (a reply
// with meta final_report, which the page shows as such).
func (o *Orchestrator) RecordFinalReport(ctx context.Context, tx *core.Tx, e core.Employee, summary string) error {
	_, err := o.recordReply(ctx, tx, e, summary, map[string]any{"final_report": true})
	return err
}

func (o *Orchestrator) recordReply(ctx context.Context, tx *core.Tx, e core.Employee, text string, meta map[string]any) (core.Message, error) {
	m, err := o.postLeader(ctx, tx, e, text, meta)
	if err != nil || m.ID == 0 {
		return m, err
	}
	return m, o.replied(ctx, tx, e, m.Content)
}

// postLeader stores the employee's words in its conversation and emits them (zero message for an
// empty text).
func (o *Orchestrator) postLeader(ctx context.Context, tx *core.Tx, e core.Employee, text string, meta map[string]any) (core.Message, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return core.Message{}, nil
	}
	conv, err := o.conversationOf(ctx, tx, e)
	if err != nil {
		return core.Message{}, err
	}
	m, err := core.InsertMessage(ctx, tx, core.NewMessage{ConversationID: conv, Role: "leader", Author: e.Name, Content: text, Meta: meta})
	if err != nil {
		return m, err
	}
	return m, tx.EmitMessage(ctx, e.ProjectID, e.WorkThreadID(), m)
}

// replied runs what a reply (not a mid-turn segment) changes besides the chat: the solo session's
// title and the thread's view.
func (o *Orchestrator) replied(ctx context.Context, tx *core.Tx, e core.Employee, text string) error {
	if e.Spec.Solo && o.SessionTitle != nil {
		tx.AfterCommit(func(ctx context.Context) { o.SessionTitle(ctx, e.ProjectID, text) })
	}
	if e.WorkThreadID() != nil {
		return tx.EmitThread(ctx, *e.WorkThreadID())
	}
	return nil
}

// Pause interrupts every turn of a thread (§7.1 paused). Project members do not work in threads
// any more (sub-agent runs do, docs/v2/subagents.md): they are left alone.
func (o *Orchestrator) Pause(ctx context.Context, tx *core.Tx, t core.Thread, reason string) error {
	emps, err := core.ThreadParticipants(ctx, tx, t.ID)
	if err != nil {
		return err
	}
	for _, e := range emps {
		if e.ProjectMember() {
			continue
		}
		if err := o.Interrupt(ctx, tx, e, "thread_paused"); err != nil {
			return err
		}
	}
	if o.PauseRuns != nil {
		if err := o.PauseRuns(ctx, tx, t); err != nil {
			return err
		}
	}
	return o.setStatus(ctx, tx, t, "paused", reason)
}

// Resume puts a paused thread back to running (or queued when no slot is free).
func (o *Orchestrator) Resume(ctx context.Context, tx *core.Tx, t core.Thread) error {
	free, err := o.threadSlotFree(ctx, tx, t.UserID)
	if err != nil {
		return err
	}
	if !free {
		return o.setStatus(ctx, tx, t, "queued", "")
	}
	return o.setStatus(ctx, tx, t, "running", "")
}

// Archive ends a thread and its subthreads (sessions closed, cleanup queued), remembers their status for
// Unarchive and returns the ones that were not archived already. It locks them all, so the caller holds
// their locks (core.LockThreadTree) or none of a thread or the project.
func (o *Orchestrator) Archive(ctx context.Context, tx *core.Tx, threadID string) ([]core.Thread, error) {
	t, subs, err := core.LockThreadTree(ctx, tx, threadID)
	if err != nil || t.Status == "archived" {
		return nil, err
	}
	going := slices.DeleteFunc(append([]core.Thread{t}, subs...), func(t core.Thread) bool { return t.Status == "archived" })
	for _, cur := range going {
		if err := o.archive(ctx, tx, cur); err != nil {
			return nil, err
		}
	}
	return going, nil
}

func (o *Orchestrator) archive(ctx context.Context, tx *core.Tx, t core.Thread) error {
	set := map[string]any{"archived_from": t.Status}
	if t.PRState == "accepting" {
		// The merge stops with the review (delivery.stillMerging): left accepting, the thread could be
		// neither accepted nor completed once it is unarchived.
		set["pr_state"] = "open"
		if err := core.SetThreadPRStates(ctx, tx, t.ID, "open"); err != nil {
			return err
		}
	}
	if err := core.UpdateThread(ctx, tx, t.ID, set); err != nil {
		return err
	}
	return o.setStatus(ctx, tx, t, "archived", "")
}

// Complete is the user closing a thread as done from the page (a finished thread its lead did
// not end, e.g. "I'll close it myself"): the optional summary is kept, the status goes to done,
// which closes every session and cancels open cards (same path as finish), and the coordinator
// is told. A thread whose PR waits for the user's decision (review) or is being merged is
// refused: the user accepts or rejects it. After a reject the PR is back with the lead, and
// the user may still close the thread (the PR stays open on the host).
func (o *Orchestrator) Complete(ctx context.Context, tx *core.Tx, t core.Thread, summary string) error {
	return o.completeAs(ctx, tx, t, summary, completedByUser)
}

// completedByUser is the line the coordinator is told about a thread the user completed.
const completedByUser = "用户在页面上把任务标记为完成。"

// CloseByCoordinator is the coordinator ending a thread as done (close_thread): the same checks
// as Complete, the reason kept as the summary.
func (o *Orchestrator) CloseByCoordinator(ctx context.Context, tx *core.Tx, t core.Thread, reason string) error {
	return o.completeAs(ctx, tx, t, reason, "统筹把任务标记为完成。")
}

// CloseByParent is the parent's lead ending a subthread as done (close_subthread): the same
// checks as Complete, the reason kept as the summary.
func (o *Orchestrator) CloseByParent(ctx context.Context, tx *core.Tx, t core.Thread, parentNo int, reason string) error {
	return o.completeAs(ctx, tx, t, reason, fmt.Sprintf("父任务 #%d 的组长关闭了这个子任务。", parentNo))
}

func (o *Orchestrator) completeAs(ctx context.Context, tx *core.Tx, t core.Thread, summary, line string) error {
	if t.Status == "done" {
		return nil
	}
	if err := completable(ctx, tx, t); err != nil {
		return err
	}
	if summary = strings.TrimSpace(summary); summary != "" {
		if err := core.UpdateThread(ctx, tx, t.ID, map[string]any{"summary": summary}); err != nil {
			return err
		}
		line += "总结：" + clipRunes(strings.SplitN(summary, "\n", 2)[0], 200)
	}
	return o.setStatusLine(ctx, tx, t, "done", "", line)
}

// completable says why a thread cannot be marked done now.
func completable(ctx context.Context, tx *core.Tx, t core.Thread) error {
	if core.ThreadEnded(t.Status) {
		return ErrNotActive
	}
	repos, err := core.ThreadRepos(ctx, tx, t.ID)
	if err != nil {
		return err
	}
	for _, r := range repos {
		awaiting := r.PRState == "accepting" || (t.Status == "review" && r.PRState != "merged" && r.PRState != "closed")
		if r.PRNumber != nil && awaiting {
			return ErrPRAwaiting
		}
	}
	queued, err := core.MergeQueue(ctx, tx, t.ID, true)
	if err == nil && len(queued) > 0 {
		return ErrMerging
	}
	return err
}

// deleteThreadImages removes the images attached to a thread's messages, unless a message
// elsewhere in the project still shows them.
func deleteThreadImages(ctx context.Context, tx *core.Tx, t core.Thread) error {
	// References: messages' meta.attachments, tasks' attachments, session briefs (per conversation)
	// and comments on deliverables (#58).
	var keys []struct{ StorageKey *string }
	err := store.Raw(ctx, tx, `WITH refs AS (
		SELECT m.conversation_id, r->>'id' AS id FROM at_messages m
		JOIN at_conversations c ON c.id = m.conversation_id AND c.project_id = $2,
		LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(m.meta->'attachments') = 'array'
			THEN m.meta->'attachments' ELSE '[]'::jsonb END) r
		UNION ALL
		SELECT k.conversation_id, r->>'id' AS id FROM at_tasks k
		JOIN at_conversations c ON c.id = k.conversation_id AND c.project_id = $2,
		LATERAL jsonb_array_elements(k.attachments) r
		UNION ALL
		SELECT th.id, r->>'id' AS id FROM at_threads th,
		LATERAL jsonb_array_elements(th.brief_attachments) r WHERE th.project_id = $2
		UNION ALL
		-- Comments on deliverables are no conversation's: an attachment one shows is kept (it
		-- expires on its own).
		SELECT '', r->>'id' AS id FROM at_deliverable_comments dc
		JOIN at_deliverables d ON d.id = dc.deliverable_id AND d.project_id = $2,
		LATERAL jsonb_array_elements(dc.attachments) r)
		DELETE FROM at_attachments WHERE project_id = $2
		AND id IN (SELECT id FROM refs WHERE conversation_id = $1)
		AND id NOT IN (SELECT id FROM refs WHERE conversation_id <> $1 AND id IS NOT NULL)
		RETURNING storage_key`, t.ID, t.ProjectID).Scan(&keys).Error
	if err != nil {
		return err
	}
	for _, k := range keys {
		if k.StorageKey != nil {
			if err := blobgc.Enqueue(ctx, tx, *k.StorageKey); err != nil {
				return err
			}
		}
	}
	return nil
}

// UnarchiveStatus is where an archived thread goes back to: a finished thread stays finished,
// one archived while it was still going comes back paused (its sessions were closed).
func UnarchiveStatus(archivedFrom string) string {
	if archivedFrom == "done" || archivedFrom == "failed" {
		return archivedFrom
	}
	return "paused"
}

// Unarchive puts an archived thread back in the list.
func (o *Orchestrator) Unarchive(ctx context.Context, tx *core.Tx, t core.Thread) error {
	if t.Status != "archived" {
		return ErrNotArchived
	}
	var row struct{ ArchivedFrom string }
	if err := tx.Gorm(ctx).Table("at_threads").Select("archived_from").Where("id = ?", t.ID).Take(&row).Error; err != nil {
		return core.MapErr(err)
	}
	from := row.ArchivedFrom
	next := UnarchiveStatus(from)
	set := map[string]any{"archived_from": ""}
	if next == "paused" {
		set["finished_at"] = nil
	}
	if err := core.UpdateThread(ctx, tx, t.ID, set); err != nil {
		return err
	}
	reason := map[bool]string{true: "user", false: ""}[next == "paused"]
	return o.setStatus(ctx, tx, t, next, reason)
}

// DeleteThread removes a thread for good: its sessions are closed, then the thread and
// everything hanging off it (employees, tasks, cards, messages, runs) is deleted; the runs'
// archived conversations are queued for deletion. Deliverables stay in the project library
// without the thread link. purge queues the worktree removal: it runs after the session closes
// are queued (so they reach the nodes first) and before the rows go.
func (o *Orchestrator) DeleteThread(ctx context.Context, tx *core.Tx, t core.Thread, purge func() error) error {
	if err := o.endThreadWork(ctx, tx, t.ID, true); err != nil {
		return err
	}
	if err := purge(); err != nil {
		return err
	}
	if _, err := tx.Emit(ctx, t.ProjectID, nil, core.EvThread, "", map[string]any{"deleted": map[string]any{"id": t.ID, "no": t.No}}); err != nil {
		return err
	}
	tx.NotifyProjectWaiting(t.ProjectID) // its cards and its review go with it
	if err := deleteThreadImages(ctx, tx, t); err != nil {
		return err
	}
	if err := core.QueueThreadRunTranscripts(ctx, tx, t.ID); err != nil {
		return err
	}
	if err := tx.Gorm(ctx).Where("id = ?", t.ID).Delete(&core.Conversation{}).Error; err != nil {
		return err
	}
	if t.Status == "running" || t.Status == "waiting" {
		tx.AfterCommit(func(ctx context.Context) { go o.StartQueued(context.WithoutCancel(ctx), t.UserID) })
	}
	return nil
}
