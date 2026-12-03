package toolsvc

import (
	"context"
	"errors"
	"fmt"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/approvals"
	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/status"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Errors for the REST answer endpoint.
var (
	ErrNotQuestion = errors.New("这是审批卡片，请用 allow / deny / allow_always 回答")
	ErrAnswered    = msg.Err("已经回答过了")
	ErrNotForUser  = msg.Err("这个问题是问组长的")
)

// ask creates a question card. Blocking questions keep the call waiting until answered.
func (s *Service) ask(ctx context.Context, tx *core.Tx, c *call, audience string, spec askSpec) (core.Question, error) {
	text, options, blocking := spec.text, spec.options, spec.blocking
	e := c.emp()
	conv, err := s.orch.ConversationOf(ctx, tx, e)
	if err != nil {
		return core.Question{}, err
	}
	sid := c.sc.Session.ID
	n := core.NewQuestion{ConversationID: conv, ProjectID: e.ProjectID, ThreadID: e.WorkThreadID(), Asker: e.Name, Audience: audience,
		Kind: "question", Text: text, Options: options, Detail: spec.detail, SessionID: &sid, Blocking: blocking}
	if blocking {
		n.CallID = &c.callID
	}
	if c.thread != nil {
		if t, err := core.CurrentTask(ctx, tx, c.thread.ID, e.Name); err == nil {
			n.TaskID = &t.ID
		}
	}
	q, err := core.InsertQuestion(ctx, tx, n)
	if err != nil {
		return q, err
	}
	if err := tx.EmitQuestion(ctx, q); err != nil {
		return q, err
	}
	s.orch.Touch(tx, e.ID, "question.open:"+q.ID)
	return q, nil
}

// askUser: non-blocking for coordinator and lead (answer comes back as a message), blocking for members.
func (s *Service) askUser(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.AskUserInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	spec, err := askSpecOf(in, protocol.Tools[protocol.ToolAskUser].BlocksFor(protocol.Tier(c.emp().Tier)))
	if err != nil {
		return Result{}, err
	}
	blocking := spec.blocking
	q, err := s.ask(ctx, tx, c, "user", spec)
	if err != nil {
		return Result{}, err
	}
	if err := s.refreshThread(ctx, tx, q.ThreadID); err != nil {
		return Result{}, err
	}
	if err := s.notice(ctx, tx, c, q); err != nil {
		return Result{}, err
	}
	if blocking {
		return Result{Wait: true}, nil
	}
	return okJSON(fmt.Sprintf("asked %s; the user's answer reaches you as a \"[Answer to %s] …\" message.", q.ID, q.ID),
		protocol.AskUserResult{QuestionID: protocol.QuestionID(q.ID)}), nil
}

// notice pushes a user notification when the project wants one (notify_on_ask).
func (s *Service) notice(ctx context.Context, tx *core.Tx, c *call, q core.Question) error {
	d, err := core.DeliveryOf(ctx, tx, c.emp().ProjectID)
	if err != nil || !d.NotifyOnAsk {
		return err
	}
	_, err = tx.EmitUser(ctx, c.sc.OwnerID, "notice", map[string]any{"kind": "question", "project_id": c.emp().ProjectID,
		"question": core.QuestionViewOf(q, nil), "text": q.Asker + "：" + q.Text})
	return err
}

// askLead blocks until the lead answers with reply_to.
func (s *Service) askLead(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.AskLeadInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	q, err := s.ask(ctx, tx, c, "lead", askSpec{text: in.Question, detail: map[string]any{}, blocking: true})
	if err != nil {
		return Result{}, err
	}
	task := ""
	if q.TaskID != nil {
		task = " · " + *q.TaskID
	}
	text := fmt.Sprintf("[Question %s from %s%s]\n%s\n(answer with reply_to)", q.ID, c.emp().Name, task, in.Question)
	return Result{Wait: true}, s.toLead(ctx, tx, t, text, "next")
}

// toLead mails the lead a platform text (a member's question), stored as the event its head says.
func (s *Service) toLead(ctx context.Context, tx *core.Tx, t core.Thread, text, priority string) error {
	lead, err := core.Lead(ctx, tx, t.ID)
	if err != nil {
		return err
	}
	ev := core.EventFromText(text)
	_, err = s.orch.Deliver(ctx, tx, lead, orchestrator.Delivery{Text: text, Kind: "mail", Priority: priority, Event: &ev})
	return err
}

// replyTo is the lead answering a member's question.
func (s *Service) replyTo(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.ReplyToInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	q, err := core.LockQuestion(ctx, tx, t.ID, string(in.QuestionID))
	if err != nil {
		return Result{}, refuse("no question %s", in.QuestionID)
	}
	if q.Kind == "approval" {
		return Result{}, refuse("%s is a permission request: decide it with review_permission", q.ID)
	}
	if q.Status != "open" || q.Audience != "lead" {
		return Result{}, refuse("question %s is not waiting for your answer", q.ID)
	}
	files, err := s.useAttachments(ctx, tx, c, in.Attachments)
	if err != nil {
		return Result{}, err
	}
	return okText("answered " + q.ID + carried(files)), s.answer(ctx, tx, q, in.Answer, "employee:"+c.emp().Name, files...)
}

// reviewPermission is the lead deciding a member's permission request (approvals.LeadReview).
func (s *Service) reviewPermission(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.ReviewPermissionInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	text, err := s.Reviews.LeadReview(ctx, tx, c.emp(), t.ID, string(in.RequestID), string(in.Decision), in.Reason)
	if errors.Is(err, approvals.ErrNotReview) || errors.Is(err, approvals.ErrReviewTaken) || errors.Is(err, approvals.ErrBadDecision) {
		return Result{}, refuse("%s：%s", in.RequestID, err.Error())
	}
	return okText(text), err
}

// AnswerQuestion is the user answering a question card (REST): a text answer, or one choice
// per structured question (detail.questions).
func (s *Service) AnswerQuestion(ctx context.Context, user store.User, convID, qid, answer string, choices []AnswerChoice) (core.Question, error) {
	var out core.Question
	err := s.core.InTx(ctx, func(tx *core.Tx) error {
		q, err := core.LockQuestion(ctx, tx, convID, qid)
		if err != nil {
			return err
		}
		switch {
		case q.Kind == "approval":
			return ErrNotQuestion
		case q.Status != "open":
			return ErrAnswered
		case q.Audience != "user":
			return ErrNotForUser
		}
		text, err := s.recordChoices(ctx, tx, q, answer, choices)
		if err != nil {
			return err
		}
		if err := s.answer(ctx, tx, q, text, "user:"+user.ID); err != nil {
			return err
		}
		out, err = core.QuestionByID(ctx, tx, convID, qid)
		return err
	})
	if err == nil {
		s.afterServerGit(ctx, out, "user:"+user.ID)
	}
	return out, err
}

// recordChoices stores a structured card's answers in detail.answers and returns the answer text.
func (s *Service) recordChoices(ctx context.Context, tx *core.Tx, q core.Question, answer string, choices []AnswerChoice) (string, error) {
	qs := structuredQuestions(q)
	if qs == nil {
		if strings.TrimSpace(answer) == "" {
			return "", ErrBadAnswer
		}
		return answer, nil
	}
	text, items, err := structuredAnswer(qs, choices, answer)
	if err != nil {
		return "", err
	}
	return text, core.MergeQuestionDetail(ctx, tx, q, map[string]any{"answers": items})
}

// answer closes the question and gets the answer to the asker: the waiting call's result
// when it is still pending, else a session.send "[Answer to qN] …" (non-blocking fallback).
// Attachments (reply_to) go with the session.send; a waiting call's result cannot carry files,
// so it names them (id, name) for read_attachment, as the stored answer does.
func (s *Service) answer(ctx context.Context, tx *core.Tx, q core.Question, answer, by string, files ...core.AttachmentRef) error {
	plain := answer
	answer += orchestrator.AttachmentList(files)
	closed, err := core.CloseQuestion(ctx, tx, q, "answered", &answer, by)
	if err != nil {
		return err
	}
	if err := tx.EmitQuestion(ctx, closed); err != nil {
		return err
	}
	if err := s.refreshThread(ctx, tx, closed.ThreadID); err != nil {
		return err
	}
	asker, err := core.EmployeeByName(ctx, tx, deref(closed.ProjectID), closed.ThreadID, closed.Asker)
	if err != nil {
		return ignoreMissing(err)
	}
	s.orch.Touch(tx, asker.ID, "question.answered:"+closed.ID)
	if done, err := s.answerCall(ctx, tx, closed, answer, by); err != nil || done {
		return err
	}
	text := fmt.Sprintf("[Answer to %s] %s", closed.ID, answer)
	deliver := text
	if len(files) > 0 {
		if deliver, err = s.orch.DeliveryText(ctx, tx, asker.ProjectID, fmt.Sprintf("[Answer to %s] %s", closed.ID, plain), files); err != nil {
			return err
		}
	}
	ev := core.SystemEvent{Type: core.EventAnswer, Title: closed.ID + " " + closed.Text, Quote: plain,
		Ref: &core.SystemEventRef{QuestionID: closed.ID}}
	rec := answerRecord(closed, asker, text, ev)
	if rec != nil && len(files) > 0 {
		rec.Meta["attachments"] = files
	}
	_, err = s.orch.Deliver(ctx, tx, asker, orchestrator.Delivery{Text: deliver, Kind: "answer", Priority: "next",
		Record: rec, Attachments: files, Event: &ev})
	return err
}

// answerRecord keeps a project member's answer in the question's thread, wherever the member
// works now (nil: the asker's own conversation).
func answerRecord(q core.Question, asker core.Employee, text string, ev core.SystemEvent) *core.NewMessage {
	if !asker.ProjectMember() || q.ThreadID == nil {
		return nil
	}
	return core.EventRecord(*q.ThreadID, text, ev, map[string]any{"to": asker.Name})
}

func (s *Service) answerCall(ctx context.Context, tx *core.Tx, q core.Question, answer, by string) (bool, error) {
	if waiting, err := callWaiting(ctx, tx, q); err != nil || !waiting {
		return false, err
	}
	if serverGitRequest(q) != nil {
		return true, s.serverGitAnswered(ctx, tx, q, answer, by)
	}
	res := okJSON(answer, protocol.AskUserResult{QuestionID: protocol.QuestionID(q.ID), Answer: &answer, Answers: storedAnswers(q)})
	return true, s.Complete(ctx, tx, *q.SessionID, *q.CallID, res)
}

// callWaiting tells whether the blocking call that asked q still waits for its answer.
func callWaiting(ctx context.Context, tx *core.Tx, q core.Question) (bool, error) {
	if q.CallID == nil || q.SessionID == nil {
		return false, nil
	}
	var call struct{ Status string }
	err := core.MapErr(toolCall(ctx, tx, *q.SessionID, *q.CallID).Select("status").Take(&call).Error)
	if err != nil || call.Status != "waiting" {
		return false, ignoreMissing(err)
	}
	return true, nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// sendMessage leaves mail for a teammate ("lead" or a member) and pushes it to a live session.
func (s *Service) sendMessage(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.SendMessageInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if id, ok := meetingTarget(in.To); ok {
		if len(in.Attachments) > 0 {
			return Result{}, refuse("meeting messages carry no attachments: publish the file and name its id")
		}
		return s.say(ctx, tx, c, t, id, in.Text)
	}
	to, err := s.recipient(ctx, tx, t, c.emp(), in.To)
	if err != nil {
		return Result{}, err
	}
	if err := s.groupWall(ctx, tx, t, c.emp(), to.Name); err != nil {
		return Result{}, err
	}
	files, err := s.useAttachments(ctx, tx, c, in.Attachments)
	if err != nil {
		return Result{}, err
	}
	if err := s.mail(ctx, tx, t, c.emp().Name, to.Name, in.Text+orchestrator.AttachmentList(files)); err != nil {
		return Result{}, err
	}
	text := in.Text
	if deliver, _, err := composer.ExpandFor(ctx, tx, to, text); err != nil {
		return Result{}, err
	} else if deliver != "" {
		text = deliver // the recipient's prompt command, expanded
	}
	head, err := mailHeader(ctx, tx, t, to, c.emp().Name, "Message", "留言")
	if err != nil {
		return Result{}, err
	}
	if text, err = s.orch.DeliveryText(ctx, tx, t.ProjectID, text, files); err != nil {
		return Result{}, err
	}
	return okText("sent" + carried(files)), s.pushMail(ctx, tx, to, head+"\n"+text, files, "later", true)
}

// mailHeader opens mail pushed to a teammate. A project member working in another thread (or in
// none) gets it where it is, without switching threads, told which thread it comes from: the mail
// stays in the sender's thread (shared-members.md §6).
func mailHeader(ctx context.Context, tx *core.Tx, t core.Thread, to core.Employee, from, kind, kindZh string) (string, error) {
	if !to.ProjectMember() {
		return fmt.Sprintf("[%s from %s]", kind, from), nil
	}
	th, err := core.WorkThreadOf(ctx, tx, to)
	if err != nil {
		return "", err
	}
	if th != nil && *th == t.ID {
		return fmt.Sprintf("[%s from %s]", kind, from), nil
	}
	return fmt.Sprintf("[#%d · 来自 %s 的%s]", t.No, from, kindZh), nil
}

func (s *Service) recipient(ctx context.Context, tx *core.Tx, t core.Thread, from core.Employee, to string) (core.Employee, error) {
	if to == "lead" {
		return core.Lead(ctx, tx, t.ID)
	}
	if to == from.Name {
		return core.Employee{}, refuse("you cannot message yourself")
	}
	e, err := core.EmployeeByName(ctx, tx, t.ProjectID, &t.ID, to)
	if err != nil {
		return e, refuse("this thread has no %s", to)
	}
	return e, nil
}

func (s *Service) mail(ctx context.Context, tx *core.Tx, t core.Thread, from, to, body string) error {
	m, err := core.InsertMail(ctx, tx, t.ID, from, to, body)
	if err != nil {
		return err
	}
	return tx.EmitMail(ctx, t, m)
}

// pushMail sends mail to a recipient that has had a session (the lead always gets it): a
// parked or closed session wakes up for it. Members that never started read it in their
// first task brief or with read_messages. priority is later for mail (after the recipient's
// turn), next for a meeting's messages (at once when idle; no runtime aborts a turn for it).
// words: the text is someone's words (a message, a broadcast, meeting talk), stored as a plain
// note; else it is the platform's (a meeting opening) and stored as a system event.
func (s *Service) pushMail(ctx context.Context, tx *core.Tx, to core.Employee, text string, files []core.AttachmentRef, priority string,
	words bool) error {
	if to.Tier != "lead" {
		if _, err := core.LatestSession(ctx, tx, to.ID); err != nil {
			return ignoreMissing(err)
		}
	}
	_, err := s.orch.Deliver(ctx, tx, to, orchestrator.Delivery{Text: text, Kind: "mail", Priority: priority, Attachments: files, Words: words})
	return err
}

// broadcast is the lead's message to every member.
func (s *Service) broadcast(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	var in protocol.BroadcastInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if err := s.mail(ctx, tx, t, c.emp().Name, "*", in.Text); err != nil {
		return Result{}, err
	}
	emps, err := core.ThreadParticipants(ctx, tx, t.ID)
	if err != nil {
		return Result{}, err
	}
	for _, e := range emps {
		if e.Tier != "member" {
			continue
		}
		head, err := mailHeader(ctx, tx, t, e, c.emp().Name, "Broadcast", "广播")
		if err != nil {
			return Result{}, err
		}
		if err := s.pushMail(ctx, tx, e, head+"\n"+in.Text, nil, "later", true); err != nil {
			return Result{}, err
		}
	}
	return okText("sent"), nil
}

// readMessages returns the unread mail (direct and broadcast) of the thread the caller works in
// and marks it read; a project member is also told about unread mail addressed to it in the
// project's other threads (read there, when it works there).
func (s *Service) readMessages(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	t, err := requireThread(c)
	if err != nil {
		return Result{}, err
	}
	mail, err := core.UnreadMail(ctx, tx, t.ID, c.emp().Name)
	if err != nil {
		return Result{}, err
	}
	out := protocol.ReadMessagesResult{Messages: []protocol.Mail{}}
	var lines []string
	for _, m := range mail {
		out.Messages = append(out.Messages, protocol.Mail{ID: int(m.ID), Sender: m.Sender, Recipient: m.Recipient, Body: m.Body,
			CreatedAt: m.CreatedAt})
		lines = append(lines, fmt.Sprintf("%s → %s: %s", m.Sender, m.Recipient, m.Body))
	}
	if len(lines) == 0 {
		lines = append(lines, "no unread messages")
	}
	if c.emp().ProjectMember() {
		other, err := core.UnreadElsewhere(ctx, tx, t.ProjectID, t.ID, c.emp().Name)
		if err != nil {
			return Result{}, err
		}
		if note := elsewhereNote(other); note != "" {
			lines = append(lines, note)
		}
	}
	return okJSON(strings.Join(lines, "\n"), out), nil
}

// elsewhereNote mentions unread mail in other threads ("" when none).
func elsewhereNote(other []core.ThreadCount) string {
	if len(other) == 0 {
		return ""
	}
	parts := make([]string, len(other))
	for i, o := range other {
		parts[i] = fmt.Sprintf("#%d: %d", o.No, o.N)
	}
	return "Unread messages to you in other threads: " + strings.Join(parts, ", ") +
		" (they were marked with their thread when pushed to your session; read them with read_messages when you work in that thread)"
}

// setStatus updates the bubble only (§11.3).
func (s *Service) setStatus(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.SetStatusInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	kind := "plain"
	if in.Kind != nil {
		kind = string(*in.Kind)
	}
	id := c.emp().ID
	tx.AfterCommit(func(ctx context.Context) {
		s.status.Observe(ctx, id, status.Observation{Kind: status.SetStatus, Cause: "set_status", Text: in.Text, BubbleKd: kind})
	})
	return okText("ok"), nil
}

// reportProgress records an activity line and, for a member, the progress of its current task
// (the task anchor carries it, shared-members.md §5.2).
func (s *Service) reportProgress(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.ReportProgressInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if err := core.SetTaskProgress(ctx, tx, c.emp(), in.Text); err != nil {
		return Result{}, err
	}
	return okText("ok"), tx.EmitActivity(ctx, c.emp().ProjectID, c.emp().WorkThreadID(), c.emp().Name, msg.Text{Key: in.Text})
}

// publish registers a deliverable link.
func (s *Service) publish(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.PublishDeliverableInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	d, err := s.deliv.Publish(ctx, tx, c.emp().ProjectID, c.emp().WorkThreadID(), in.Kind, in.Title, in.URL, c.emp().Name,
		map[string]any{"by": c.emp().Name})
	if err != nil {
		return Result{}, err
	}
	if err := s.orch.RecordArtifact(ctx, tx, c.emp(), d, 0); err != nil {
		return Result{}, err
	}
	return okJSON("registered deliverable "+d.ID, protocol.PublishDeliverableResult{DeliverableID: d.ID}), nil
}
