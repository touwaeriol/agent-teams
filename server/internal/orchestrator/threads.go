package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/roles"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// DefaultMaxRunningThreads applies when at_settings.platform has no value; 0 means no limit.
const DefaultMaxRunningThreads = 0

// RoleCount names a member role a thread uses; Count is ignored (members are project staff).
type RoleCount struct {
	Role  string `json:"role"`
	Count int    `json:"count" minimum:"1"`
}

// ThreadRequest opens a thread.
type ThreadRequest struct {
	UserID    string
	ProjectID string
	Title     string
	Brief     string
	Roles     []RoleCount // REST: member roles the thread uses (counts ignored; nil = all)
	OnlyRoles []string    // open_thread(roles): member roles the lead may assign to (nil = all)
	Repos     []RepoFocus // open_thread(repos): repositories to work in, with optional explicit bases
	OpenedBy  string      // coordinator | user | lead (open_subthread)
	// SourceMessageID is the user's project-chat message the thread is opened for (nil: none).
	SourceMessageID *int64
	ForwardedBrief  bool // the brief is the user's forwarded messages
	// ParentID makes the thread a subthread of that thread (open_subthread; nil: top level).
	ParentID *string
	// Solo opens a session's thread (OpenSession): its only employee is this role as a writing
	// lead (Solo set); the project gets no members.
	Solo *store.Role
	// SoloMode / SoloEffort: the permission mode and effort picked on the new-session page, kept
	// on the session's employee like a pick made in the session.
	SoloMode, SoloEffort string
	// Branch overrides the thread branch name ("" = thread/<no>-<slug>).
	Branch string
	// Attachments are attachment ids of the project going with a session's first message
	// (Solo only; checked by the caller: ready, of the project).
	Attachments []string
	// Lead is the agent and model of the lead's first session (open_thread lead_agent / lead_model,
	// #143); ErrAgentNotInRole when the lead role has no such agent.
	Lead AgentChoice
	// Goal is what the thread is for in one sentence ("" = the title says it); MilestoneID the
	// project milestone it belongs to (nil: none).
	Goal        string
	MilestoneID *string
}

// OpenThread creates a thread (queued), its employees, then starts queued threads within the limit.
func (o *Orchestrator) OpenThread(ctx context.Context, req ThreadRequest) (core.Thread, error) {
	var t core.Thread
	err := o.core.InTx(ctx, func(tx *core.Tx) error {
		var err error
		t, err = o.OpenThreadTx(ctx, tx, req)
		return err
	})
	if err != nil {
		return t, err
	}
	o.StartQueued(ctx, req.UserID)
	return core.ThreadByID(ctx, o.core.Pool, t.ID)
}

// OpenThreadTx creates the thread and its lead inside tx; the caller starts queued threads after the commit (StartQueued).
func (o *Orchestrator) OpenThreadTx(ctx context.Context, tx *core.Tx, req ThreadRequest) (core.Thread, error) {
	p, err := o.store.On(tx).ProjectOf(ctx, req.UserID, req.ProjectID)
	if err != nil {
		return core.Thread{}, err
	}
	if err := disabledRole(p.RolesDisabled, onlyRoles(req)...); err != nil {
		return core.Thread{}, err
	}
	roles, err := o.threadRoles(ctx, tx, req)
	if err != nil {
		return core.Thread{}, err
	}
	var brief []core.AttachmentRef
	if req.Solo != nil && len(req.Attachments) > 0 {
		list, err := core.UseAttachments(ctx, tx, p.ID, req.Attachments, o.core.AttachmentTTL)
		if err != nil {
			return core.Thread{}, err
		}
		for _, a := range list {
			brief = append(brief, a.Ref())
		}
	}
	t, err := core.CreateThread(ctx, tx, core.NewThread{BriefAttachments: brief, ProjectID: p.ID, UserID: p.UserID, Title: req.Title,
		Brief: req.Brief, AutoApprove: p.AutoApprove, OpenedBy: req.OpenedBy, Roles: roles, OnlyRoles: onlyRoles(req),
		SourceMessageID: req.SourceMessageID, ForwardedBrief: req.ForwardedBrief, ParentID: req.ParentID, Branch: req.Branch,
		Goal: req.Goal, MilestoneID: req.MilestoneID})
	if err != nil {
		return t, err
	}
	if req.Solo != nil {
		// A session's brief is the user's first message, kept as written.
		if _, err := applyFocus(ctx, tx, p, t.ID, req.Repos); err != nil {
			return t, err
		}
	} else if t, err = o.focusThread(ctx, tx, p, t, req.Repos); err != nil {
		return t, err
	}
	if _, err := core.InstantiateThread(ctx, tx, t, o.hairFor); err != nil {
		return t, err
	}
	if err := o.pinLead(ctx, tx, t, req.Lead, p.LeadPick); err != nil {
		return t, err
	}
	if req.Solo != nil && (req.SoloMode != "" || req.SoloEffort != "") {
		if err := tx.Gorm(ctx).Table("at_employees").Where("thread_id = ? AND tier = 'lead'", t.ID).
			Updates(map[string]any{"session_mode": req.SoloMode, "session_effort": req.SoloEffort}).Error; err != nil {
			return t, err
		}
	}
	return t, tx.EmitThread(ctx, t.ID)
}

// pinLead gives the new thread's lead the agent and model chosen for it, else the project's
// lead_pick (auto: no pin, the role's enabled agents by load); the pick's effort unless the choice
// names one.
func (o *Orchestrator) pinLead(ctx context.Context, tx *core.Tx, t core.Thread, c AgentChoice, pick store.AgentPick) error {
	if !c.Set() && pick.Agent == "" {
		return nil
	}
	lead, err := core.Lead(ctx, tx, t.ID)
	if err != nil || lead.Spec.Solo {
		return err
	}
	if c.Set() {
		c.Effort = firstNonEmpty(c.Effort, pick.Effort)
		return PinNew(ctx, tx, lead, c)
	}
	return pinLeadPick(ctx, tx, lead, choiceOf(pick))
}

// focusThread records open_thread's repositories and explicit bases and names them in the brief.
func (o *Orchestrator) focusThread(ctx context.Context, tx *core.Tx, p store.Project, t core.Thread, focus []RepoFocus) (core.Thread, error) {
	line, err := applyFocus(ctx, tx, p, t.ID, focus)
	if err != nil || line == "" {
		return t, err
	}
	t.Brief = strings.TrimSpace(t.Brief + "\n\n" + line)
	return t, core.UpdateThread(ctx, tx, t.ID, map[string]any{"brief": t.Brief})
}

// threadRoles snapshots the user's lead and member templates; only the requested role names are
// checked.
func (o *Orchestrator) threadRoles(ctx context.Context, q core.DB, req ThreadRequest) ([]store.Role, error) {
	if req.Solo != nil {
		return []store.Role{*req.Solo}, nil
	}
	all, err := o.userRoles(ctx, q, req.UserID)
	if err != nil {
		return nil, err
	}
	if err := unknownRoles(all, onlyRoles(req)); err != nil {
		return nil, err
	}
	var out []store.Role
	hasLead := false
	for _, r := range all {
		if r.Tier == "coordinator" {
			continue
		}
		hasLead = hasLead || r.Tier == "lead"
		out = append(out, r)
	}
	if !hasLead {
		out = append([]store.Role{defaultLead()}, out...)
	}
	return out, nil
}

// onlyRoles are the member roles the thread's lead may assign to (nil: all): open_thread(roles)
// and the roles named by the REST counts.
func onlyRoles(req ThreadRequest) []string {
	out := slices.Clone(req.OnlyRoles)
	for _, rc := range req.Roles {
		if !slices.Contains(out, rc.Role) {
			out = append(out, rc.Role)
		}
	}
	return out
}

func unknownRoles(all []store.Role, names []string) error {
	known := map[string]bool{}
	for _, r := range all {
		known[r.Role] = true
	}
	for _, role := range names {
		if !known[role] {
			return fmt.Errorf("%w：%s", ErrRoleNotFound, role)
		}
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func defaultLead() store.Role {
	return tierDefault(store.Role{Tier: "lead", Role: "lead", Title: "组长", Runtime: runtimes.Claude, NodeIDs: []string{}})
}

func defaultCoordinator() store.Role {
	return tierDefault(store.Role{Tier: "coordinator", Role: "coordinator", Title: "项目统筹", Runtime: runtimes.Claude, NodeIDs: []string{}})
}

// tierDefault gives a built-in role its tier's profile (the coordinator platform_only, the lead read_only).
func tierDefault(r store.Role) store.Role {
	p := roles.TierDefaults(r.Tier)
	r.ReadOnly, r.PlatformOnly = ptr(p.ReadOnly), ptr(p.PlatformOnly)
	return r
}

func (o *Orchestrator) hairFor(i int) *string {
	hairs := hairPalette(o)
	if len(hairs) == 0 {
		return nil
	}
	h := hairs[i%len(hairs)]
	return &h
}

// maxRunning is the user's running-thread limit (0 = no limit).
func (o *Orchestrator) maxRunning(ctx context.Context, q core.DB, userID string) int {
	u, err := o.store.On(q).UserByID(ctx, userID)
	if err == nil && u.MaxRunningThreads != nil {
		return *u.MaxRunningThreads
	}
	var platform struct {
		MaxRunningThreads *int `json:"max_running_threads"`
	}
	if found, err := o.store.On(q).Setting(ctx, "platform", &platform); err == nil && found && platform.MaxRunningThreads != nil {
		return *platform.MaxRunningThreads
	}
	return DefaultMaxRunningThreads
}

// threadSlotFree reports whether the user may run one more thread.
func (o *Orchestrator) threadSlotFree(ctx context.Context, q core.DB, userID string) (bool, error) {
	limit := o.maxRunning(ctx, q, userID)
	if limit <= 0 {
		return true, nil
	}
	running, err := core.RunningThreadCount(ctx, q, userID)
	return running < limit, err
}

// StartAllQueued starts every user's queued threads within their limits (server start: threads
// that queued under an older, tighter limit run without waiting for the next thread event).
func (o *Orchestrator) StartAllQueued(ctx context.Context) {
	users, err := core.QueuedThreadUsers(ctx, o.core.Pool)
	o.logErr("list users with queued threads", err)
	for _, u := range users {
		o.StartQueued(ctx, u)
	}
}

// StartQueued starts the user's queued threads in creation order while slots are free.
func (o *Orchestrator) StartQueued(ctx context.Context, userID string) {
	for {
		free, err := o.threadSlotFree(ctx, o.core.Pool, userID)
		if err != nil || !free {
			o.logErr("count running threads", err)
			return
		}
		queued, err := core.QueuedThreads(ctx, o.core.Pool, userID)
		if err != nil || len(queued) == 0 {
			o.logErr("list queued threads", err)
			return
		}
		if err := o.start(ctx, queued[0]); err != nil {
			o.log.Warn("start thread failed", "thread_id", queued[0].ID, "err", err)
			return
		}
	}
}

// start marks the thread running and briefs the lead. Thread branches are created later, per
// repository, when the thread first delivers something there.
func (o *Orchestrator) start(ctx context.Context, t core.Thread) error {
	p, err := o.project(ctx, o.core.Pool, t.ProjectID)
	if err != nil {
		return err
	}
	o.WarmRepos(ctx, p)
	return o.core.InTx(ctx, func(tx *core.Tx) error {
		cur, err := core.LockThread(ctx, tx, t.ID)
		if err != nil || cur.Status != "queued" {
			return err
		}
		if err := o.setStatus(ctx, tx, cur, "running", ""); err != nil || cur.StartedAt != nil {
			return err
		}
		lead, err := core.Lead(ctx, tx, t.ID)
		if err != nil {
			return err
		}
		if cur.Solo() {
			return o.startSolo(ctx, tx, cur, lead)
		}
		files, err := briefFiles(ctx, tx, cur)
		if err != nil {
			return err
		}
		src, err := core.SourceMessage(ctx, tx, cur)
		if err != nil {
			return err
		}
		// Starting the thread is a use of the brief's attachments (retention restarts).
		if err := core.TouchAttachments(ctx, tx, cur.ProjectID, refIDs(files), o.core.AttachmentTTL); err != nil {
			return err
		}
		// The text files open_subthread gave are inlined now: the stored brief keeps the lead's words.
		given, err := briefGiven(ctx, tx, cur)
		if err != nil {
			return err
		}
		if cur.Brief, _, err = o.inlineTexts(ctx, tx, core.Conversation{ProjectID: &cur.ProjectID}, cur.Brief, given); err != nil {
			return err
		}
		if src != nil {
			// Inline the source message's small text files into the quoted message, as a normal
			// post or a forward would, so the lead sees them (they also travel as files).
			quoted := *src
			if quoted.Content, _, err = o.inlineTexts(ctx, tx, core.Conversation{ProjectID: &cur.ProjectID}, src.Content, core.AttachmentsOf(*src)); err != nil {
				return err
			}
			src = &quoted
		}
		_, err = o.Deliver(ctx, tx, lead, Delivery{Text: briefText(cur, p, src), Kind: "user", Priority: "next", Attachments: files,
			Event: &core.SystemEvent{Type: core.EventBrief, Title: fmt.Sprintf("#%d %s", cur.No, cur.Title), Ref: &core.SystemEventRef{ThreadNo: cur.No}}})
		return err
	})
}

func briefText(t core.Thread, p store.Project, src *core.Message) string {
	text := fmt.Sprintf("[Thread #%d · %s]\n%s\n\n任务分支：%s", t.No, t.Title, t.Brief, t.Branch)
	if p.HasRepos() {
		text += fmt.Sprintf("（只在有改动的仓库里创建，默认从各仓库的默认分支切出）\n项目仓库：%s", strings.Join(repoNames(p), "、"))
	}
	if src != nil && strings.TrimSpace(src.Content) != "" {
		text += "\n\n触发这个任务的用户原话（附带的图片和文件随本消息一起发给你）：\n" + src.Content
	}
	return text + "\n\n" + receiptAsk
}

// receiptAsk asks the lead for the receipt (tell_user) before it starts working.
const receiptAsk = "请先用 tell_user 给用户发一条简短回执（3～8 行：你对任务的理解、打算怎么拆分、预计需要用户决定什么），发完继续调研和派活，不要结束本轮。"

// notifyStatuses are the transitions reported to the coordinator (threads.md).
var notifyStatuses = map[string]bool{"waiting": true, "review": true, "done": true, "failed": true}

// shouldNotify reports whether a transition goes to the coordinator. A thread that waits only
// on approval cards (it flips running ↔ waiting on every tool approval) is not reported: the
// user sees the cards directly, the coordinator cannot decide them, and each report would cost
// the coordinator a turn.
func (o *Orchestrator) shouldNotify(ctx context.Context, tx *core.Tx, t core.Thread, next string) bool {
	if !notifyStatuses[next] {
		return false
	}
	if next != "waiting" {
		return true
	}
	c, err := core.ThreadCountsOf(ctx, tx, t)
	return err != nil || c.QuestionsOpen > 0
}

// setStatus changes a thread's status, emits it, reports upward and frees slots.
func (o *Orchestrator) setStatus(ctx context.Context, tx *core.Tx, t core.Thread, next, reason string) error {
	return o.setStatusLine(ctx, tx, t, next, reason, "")
}

// setStatusLine is setStatus with the line the coordinator is told ("" = the lead's latest message).
func (o *Orchestrator) setStatusLine(ctx context.Context, tx *core.Tx, t core.Thread, next, reason, line string) error {
	report, err := o.changeStatus(ctx, tx, t, next, reason)
	if err != nil || !report {
		return err
	}
	// Reporting upward must never block the status change itself (e.g. no node for the coordinator).
	err = tx.Savepoint(ctx, func(sub *core.Tx) error { return o.notifyCoordinator(ctx, sub, t, next, line) })
	switch {
	case err == nil:
	case store.IsRetryable(err):
		// A deadlock victim (40P01): this transaction already holds the project row (its events) and
		// the thread's rows, and the other side (e.g. a node message updating the coordinator's
		// session, then emitting) waits for one of them, so trying again here would close the same
		// cycle. The note is sent once this transaction has committed, in a transaction of its own.
		o.log.Info("notify coordinator after commit", "thread_id", t.ID, "status", next, "err", err)
		tx.AfterCommit(func(ctx context.Context) { o.notifyAfterCommit(ctx, t, next, line) })
	default:
		o.log.Warn("notify coordinator", "thread_id", t.ID, "status", next, "err", err)
	}
	return nil
}

// changeStatus is setStatus without the report; it says whether one is due.
func (o *Orchestrator) changeStatus(ctx context.Context, tx *core.Tx, t core.Thread, next, reason string) (bool, error) {
	if t.Status == next {
		return false, nil
	}
	if err := core.LockProject(ctx, tx, t.ProjectID); err != nil {
		return false, err
	}
	if _, err := core.SetThreadStatus(ctx, tx, t.ID, next, reason); err != nil {
		return false, err
	}
	if err := tx.EmitThread(ctx, t.ID); err != nil {
		return false, err
	}
	if t.Status == "archived" {
		// Unarchive only puts the thread back in the list: no session starts, no cleanup
		// runs again and the coordinator is not told about a status it already heard of.
		return false, nil
	}
	if err := o.afterStatus(ctx, tx, t, next); err != nil {
		return false, err
	}
	// A session has no coordinator to report to: the user watches it directly.
	return !t.Solo() && o.shouldNotify(ctx, tx, t, next), nil
}

// notifyAfterCommit is notifyCoordinator in a transaction of its own. It does not end with the
// caller's context (an HTTP request or a node message that is already done).
func (o *Orchestrator) notifyAfterCommit(ctx context.Context, t core.Thread, next, line string) {
	ctx = context.WithoutCancel(ctx)
	if err := o.inTxRetry(ctx, func(tx *core.Tx) error { return o.notifyCoordinator(ctx, tx, t, next, line) }); err != nil {
		o.log.Warn("notify coordinator", "thread_id", t.ID, "status", next, "err", err)
	}
}

// inTxRetry runs fn in a transaction, again (up to 3 tries) while it is a deadlock victim or a
// serialization failure.
func (o *Orchestrator) inTxRetry(ctx context.Context, fn func(tx *core.Tx) error) error {
	var err error
	for range 3 {
		if err = o.core.InTx(ctx, fn); !store.IsRetryable(err) {
			break
		}
	}
	return err
}

// SetStatus exposes setStatus to the other engines.
func (o *Orchestrator) SetStatus(ctx context.Context, tx *core.Tx, t core.Thread, next, reason string) error {
	return o.setStatus(ctx, tx, t, next, reason)
}

// RefreshThread moves a thread between running and waiting after one of its cards opened or closed.
func (o *Orchestrator) RefreshThread(ctx context.Context, tx *core.Tx, threadID *string) error {
	if threadID == nil {
		return nil
	}
	next, err := core.RefreshWaiting(ctx, tx, *threadID)
	if err != nil {
		return err
	}
	if next == "" {
		return tx.EmitThread(ctx, *threadID)
	}
	t, err := core.ThreadByID(ctx, tx, *threadID)
	if err != nil {
		return err
	}
	return o.setStatus(ctx, tx, t, next, "")
}

// stopsAsking are the statuses in which a thread's lead no longer waits for the user's reply.
var stopsAsking = []string{"done", "failed", "archived", "paused"}

func (o *Orchestrator) afterStatus(ctx context.Context, tx *core.Tx, t core.Thread, next string) error {
	freesSlot := (t.Status == "running" || t.Status == "waiting") && next != "running" && next != "waiting"
	if freesSlot {
		tx.AfterCommit(func(ctx context.Context) { go o.StartQueued(context.WithoutCancel(ctx), t.UserID) })
	}
	if slices.Contains(stopsAsking, next) {
		tx.NotifyProjectWaiting(t.ProjectID) // its notify_user requests are withdrawn (notify reconcile)
	}
	switch next {
	case "done", "failed", "archived":
		if o.EndRuns != nil { // before the thread's sessions close, so each run ends cancelled
			if err := o.EndRuns(ctx, tx, t); err != nil {
				return err
			}
		}
		if err := o.EndThreadWork(ctx, tx, t.ID); err != nil {
			return err
		}
		if err := core.EndLeadSchedules(ctx, tx, t.ID); err != nil {
			return err
		}
		return o.ThreadEnded(ctx, tx, t.ID)
	case "running":
		if o.ResumeRuns != nil {
			if err := o.ResumeRuns(ctx, tx, t); err != nil {
				return err
			}
		}
		if t.Status != "waiting" { // an answered card is not the user resuming the thread
			if err := o.reviveLead(ctx, tx, t.ID); err != nil {
				return err
			}
		}
		tx.AfterCommit(func(ctx context.Context) { o.Kick(ctx, t.ProjectID) })
	}
	return nil
}

// EndThreadWork stops everything a finished (done, failed, archived) or deleted thread still
// has going: its merge_branch merges are cancelled, every session of its employees and runs is
// closed on its node (parked ones too, which frees their slots), the tool calls they were in are
// cancelled, the thread's open cards and questions are cancelled and its usage-limit waits are dropped.
func (o *Orchestrator) EndThreadWork(ctx context.Context, tx *core.Tx, threadID string) error {
	return o.endThreadWork(ctx, tx, threadID, false)
}

func (o *Orchestrator) endThreadWork(ctx context.Context, tx *core.Tx, threadID string, deleting bool) error {
	t, tErr := core.ThreadByID(ctx, tx, threadID)
	merges, err := core.CancelActiveMerges(ctx, tx, threadID, "thread ended")
	if err != nil {
		return err
	}
	for _, m := range merges {
		if deleting || tErr != nil {
			break
		}
		if err := tx.EmitMerge(ctx, t, m); err != nil {
			return err
		}
	}
	// Before the sessions: one that ends with an open request for help would set the thread going again.
	if err := o.cancelOpenCards(ctx, tx, tx.Gorm(ctx).Where("thread_id = ?", threadID), "system:thread_ended"); err != nil {
		return err
	}
	sessions, err := core.ThreadLiveSessions(ctx, tx, threadID)
	if err != nil {
		return err
	}
	if err := o.closeAll(ctx, tx, sessions, "thread_done"); err != nil {
		return err
	}
	held, err := core.DropThreadHolds(ctx, tx, threadID)
	if err != nil {
		return err
	}
	for _, id := range held {
		o.touch(tx, id, "session.hold_dropped")
	}
	return tx.Gorm(ctx).Exec(`DELETE FROM at_rate_limit_waits WHERE thread_id = ?`, threadID).Error
}

// CleanEndedThreads ends the work left behind in threads that already ended or were archived.
func (o *Orchestrator) CleanEndedThreads(ctx context.Context) {
	var rows []struct{ ID, ProjectID string }
	err := store.Raw(ctx, o.core.Pool, `SELECT th.id, th.project_id FROM at_threads th
		WHERE th.status IN ('done','failed','archived')
		AND (EXISTS (SELECT 1 FROM at_merge_queue q WHERE q.thread_id = th.id AND q.status IN ('queued','merging'))
			OR EXISTS (SELECT 1 FROM at_agent_sessions s LEFT JOIN at_employees e ON e.id = s.employee_id
				WHERE s.state <> 'closed' AND (s.thread_id = th.id OR e.thread_id = th.id)))`).
		Scan(&rows).Error
	o.logErr("list ended threads with leaked work", err)
	for _, r := range rows {
		// It may be a deadlock victim (e.g. against a merge queue step on the same entries).
		o.logErr("clean ended thread", o.inTxRetry(ctx, func(tx *core.Tx) error {
			if err := core.LockProject(ctx, tx, r.ProjectID); err != nil {
				return err
			}
			if err := o.EndThreadWork(ctx, tx, r.ID); err != nil {
				return err
			}
			return core.EndLeadSchedules(ctx, tx, r.ID)
		}))
	}
	if len(rows) > 0 {
		o.log.Info("cleaned leaked work in ended threads", "threads", len(rows))
	}
}

// closeAll closes sessions and cancels the tool calls they were waiting on.
func (o *Orchestrator) closeAll(ctx context.Context, tx *core.Tx, sessions []core.AgentSession, reason string) error {
	ids := make([]string, 0, len(sessions))
	for _, s := range sessions {
		if err := o.closeSession(ctx, tx, s, reason); err != nil {
			return err
		}
		ids = append(ids, s.ID)
	}
	if len(ids) == 0 {
		return nil
	}
	return tx.Gorm(ctx).Table("at_tool_calls").Where("session_id IN ? AND status IN ('running','waiting')", ids).
		Updates(map[string]any{"status": "cancelled", "finished_at": gorm.Expr("now()")}).Error
}

// cancelOpenCards cancels the open questions and approval cards that scope selects.
func (o *Orchestrator) cancelOpenCards(ctx context.Context, tx *core.Tx, scope *gorm.DB, decidedBy string) error {
	var open []core.Question
	if err := scope.Model(&core.Question{}).Where("status = 'open'").Find(&open).Error; err != nil {
		return err
	}
	for _, q := range open {
		closed, err := core.CloseQuestion(ctx, tx, q, "cancelled", nil, decidedBy)
		if errors.Is(err, core.ErrConflict) {
			continue
		}
		if err != nil {
			return err
		}
		if err := tx.EmitQuestion(ctx, closed); err != nil {
			return err
		}
	}
	return nil
}

// ProjectArchived stops a project's work: its going threads are paused, every session of
// the project (coordinator included) is closed, their cards cancelled and usage-limit waits
// dropped. Nothing starts again on unarchive; the next message wakes whoever it is for.
func (o *Orchestrator) ProjectArchived(ctx context.Context, tx *core.Tx, projectID string) error {
	var going []core.Thread
	if err := tx.Gorm(ctx).Clauses(core.ForNoKeyUpdate).Where("project_id = ? AND status IN ('running','waiting','queued')", projectID).Order("id").
		Find(&going).Error; err != nil {
		return err
	}
	for _, t := range going {
		if err := o.Pause(ctx, tx, t, "project_archived"); err != nil {
			return err
		}
	}
	return o.closeProjectSessions(ctx, tx, projectID, "employee_removed")
}

// closeProjectSessions closes every session of a project and cancels what they waited on.
func (o *Orchestrator) closeProjectSessions(ctx context.Context, tx *core.Tx, projectID, reason string) error {
	live, err := core.ProjectLiveSessions(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if err := o.closeAll(ctx, tx, live, reason); err != nil {
		return err
	}
	ids := make([]string, len(live))
	for i, s := range live {
		ids[i] = s.ID
	}
	if len(ids) > 0 {
		if err := o.cancelOpenCards(ctx, tx, tx.Gorm(ctx).Where("session_id IN ?", ids), "system:project_archived"); err != nil {
			return err
		}
	}
	return tx.Gorm(ctx).Exec(`DELETE FROM at_rate_limit_waits WHERE project_id = ?`, projectID).Error
}

// ProjectDeleting closes a project's sessions before its rows go.
func (o *Orchestrator) ProjectDeleting(ctx context.Context, tx *core.Tx, projectID string) error {
	return o.closeProjectSessions(ctx, tx, projectID, "employee_removed")
}

// ReportUp tells the coordinator (a subthread's parent lead) about the thread without a status
// change: "[Thread #12 · title · tag] line".
func (o *Orchestrator) ReportUp(ctx context.Context, tx *core.Tx, t core.Thread, tag, line string) error {
	if t.Solo() {
		return nil
	}
	return o.notifyCoordinator(ctx, tx, t, tag, line)
}

// notifyCoordinator posts "[Thread #12 · title · review] <lead's latest>" to the coordinator; a
// subthread's report goes to its parent's lead instead while the parent has not ended.
func (o *Orchestrator) notifyCoordinator(ctx context.Context, tx *core.Tx, t core.Thread, next, line string) error {
	if line == "" && next == "done" {
		line = summaryLine(ctx, tx, t.ID)
	}
	if line == "" {
		line = o.leadLine(ctx, tx, t.ID)
	}
	if next == "done" {
		line = mergedLine(ctx, tx, t.ID) + line
	}
	if sent, err := o.notifyParent(ctx, tx, t, next, line); err != nil || sent {
		return err
	}
	coord, conv, err := o.ensureCoordinatorTx(ctx, tx, t.UserID, t.ProjectID)
	if err != nil {
		return err
	}
	text := fmt.Sprintf("[Thread #%d · %s · %s] %s", t.No, t.Title, next, line)
	ev := core.SystemEvent{Type: core.EventThreadStatus, Title: fmt.Sprintf("#%d %s", t.No, t.Title), Status: next,
		Ref: &core.SystemEventRef{ThreadNo: t.No}}
	rec := core.EventRecord(conv, text, ev, map[string]any{"thread_no": t.No})
	_, err = o.Deliver(ctx, tx, coord, Delivery{Text: text, Kind: "system", Priority: "later", Record: rec})
	return err
}

// reportsTo is the parent whose lead hears about a subthread; nil for a top-level thread or a parent that
// has ended: the coordinator does.
func reportsTo(ctx context.Context, q core.DB, t core.Thread) (*core.Thread, error) {
	if t.ParentID == nil {
		return nil, nil
	}
	parent, err := core.ThreadByID(ctx, q, *t.ParentID)
	if errors.Is(err, core.ErrNotFound) || err == nil && core.ThreadEnded(parent.Status) {
		return nil, nil
	}
	return &parent, err
}

// notifyParent posts "[Subthread #13 · title · done] <line>" to the parent thread's lead (in the
// parent's conversation too); sent=false for a top-level thread or a parent that has ended.
func (o *Orchestrator) notifyParent(ctx context.Context, tx *core.Tx, t core.Thread, next, line string) (bool, error) {
	parent, err := reportsTo(ctx, tx, t)
	if err != nil || parent == nil {
		return false, err
	}
	lead, err := core.Lead(ctx, tx, parent.ID)
	if err != nil {
		return false, err
	}
	text := fmt.Sprintf("[Subthread #%d · %s · %s] %s", t.No, t.Title, next, line)
	relay := map[string]any{"dir": "in", "kind": "report", "peer": "thread", "no": t.No, "title": t.Title, "status": next}
	rec := &core.NewMessage{ConversationID: parent.ID, Role: "system", Author: "platform", Kind: "relay", Content: line,
		Meta: map[string]any{"relay": relay}}
	_, err = o.Deliver(ctx, tx, lead, Delivery{Text: text, Kind: "system", Priority: "later", Record: rec})
	return err == nil, err
}

// mergedLine says that the thread's PRs are merged ("" when not): the lead wrote its line before the
// user accepted, so it may still say that the PR waits.
func mergedLine(ctx context.Context, q core.DB, threadID string) string {
	if t, err := core.ThreadByID(ctx, q, threadID); err != nil || t.PRState != "merged" {
		return ""
	}
	return "（PR 已合并）"
}

// summaryLine is the first line of the thread's summary (finish), "" when it has none.
func summaryLine(ctx context.Context, q core.DB, threadID string) string {
	var summary string
	_ = q.Gorm(ctx).Table("at_threads").Select("summary").Where("id = ?", threadID).Scan(&summary).Error
	return firstLine(summary)
}

// leadLine is the first line of the lead's latest reply.
func (o *Orchestrator) leadLine(ctx context.Context, q core.DB, threadID string) string {
	var m core.Message
	_ = q.Gorm(ctx).Select("content").Where("conversation_id = ? AND role = 'leader'", threadID).Order("id DESC").
		Take(&m).Error
	return firstLine(m.Content)
}

func firstLine(text string) string {
	line := strings.SplitN(strings.TrimSpace(text), "\n", 2)[0]
	r := []rune(line)
	if len(r) > 200 {
		line = string(r[:200]) + "…"
	}
	return line
}

// EnsureCoordinator returns the project's coordinator and its conversation, creating both
// (no session yet: it opens with the first message).
func (o *Orchestrator) EnsureCoordinator(ctx context.Context, userID, projectID string) (core.Employee, string, error) {
	// Read first: only a project that has none yet, or one not pinned to its coordinator_pick yet
	// (from before #151), needs the write path (and its project row lock).
	if emp, conv, err := core.CoordinatorOf(ctx, o.core.Pool, projectID); err != nil && !errors.Is(err, core.ErrNotFound) || err == nil && emp.PinAgent != nil {
		return emp, conv, err
	}
	var emp core.Employee
	var conv string
	err := o.core.InTx(ctx, func(tx *core.Tx) error {
		var err error
		emp, conv, err = o.ensureCoordinatorTx(ctx, tx, userID, projectID)
		return err
	})
	return emp, conv, err
}

// PostToCoordinator delivers a platform-written message (a scheduled task) to the project
// coordinator: the coordinator's session gets it as the user's (Delivery kind user), the chat
// stores it as the system event ev with meta.
func (o *Orchestrator) PostToCoordinator(ctx context.Context, userID, projectID, content string, ev core.SystemEvent, meta map[string]any) (core.Message, error) {
	var m core.Message
	err := o.core.InTx(ctx, func(tx *core.Tx) error {
		var err error
		m, err = o.PostToCoordinatorTx(ctx, tx, userID, projectID, content, "next", ev, meta)
		return err
	})
	return m, err
}

// PostToCoordinatorTx is PostToCoordinator inside the caller's transaction, at the given
// delivery priority (next joins a running turn, later waits for it to end).
func (o *Orchestrator) PostToCoordinatorTx(ctx context.Context, tx *core.Tx, userID, projectID, content, priority string,
	ev core.SystemEvent, meta map[string]any) (core.Message, error) {
	tx.AfterCommit(func(ctx context.Context) { o.WarmProject(ctx, projectID) })
	emp, conv, err := o.ensureCoordinatorTx(ctx, tx, userID, projectID)
	if err != nil {
		return core.Message{}, err
	}
	rec := core.EventRecord(conv, content, ev, systemPost(emp, meta))
	return o.Deliver(ctx, tx, emp, Delivery{Text: content, Kind: "user", Priority: priority, Record: rec})
}

// PostToLead delivers a platform-written message (a scheduled task) to a thread's lead, its
// session getting it as the user's; the thread chat stores it as the system event ev.
func (o *Orchestrator) PostToLead(ctx context.Context, tx *core.Tx, t core.Thread, content, priority string, ev core.SystemEvent,
	meta map[string]any) (core.Message, error) {
	lead, err := core.Lead(ctx, tx, t.ID)
	if err != nil {
		return core.Message{}, err
	}
	rec := core.EventRecord(t.ID, content, ev, systemPost(lead, meta))
	return o.Deliver(ctx, tx, lead, Delivery{Text: content, Kind: "user", Priority: priority, Record: rec})
}

// systemPost marks a platform post (system_post, kept for the rows and queries from before system
// events) addressed to e (meta.to, which the recap quotes).
func systemPost(e core.Employee, meta map[string]any) map[string]any {
	marked := map[string]any{core.SystemPostMeta: true, "to": e.Name}
	for k, v := range meta {
		marked[k] = v
	}
	return marked
}

// EnsureCoordinatorTx is ensureCoordinatorTx for the other engines.
func (o *Orchestrator) EnsureCoordinatorTx(ctx context.Context, tx *core.Tx, userID, projectID string) (core.Employee, string, error) {
	return o.ensureCoordinatorTx(ctx, tx, userID, projectID)
}

func (o *Orchestrator) ensureCoordinatorTx(ctx context.Context, tx *core.Tx, userID, projectID string) (core.Employee, string, error) {
	if emp, conv, err := core.CoordinatorOf(ctx, tx, projectID); err != nil && !errors.Is(err, core.ErrNotFound) || err == nil && emp.PinAgent != nil {
		return emp, conv, err
	}
	if err := core.LockProject(ctx, tx, projectID); err != nil {
		return core.Employee{}, "", err
	}
	conv, err := core.EnsureCoordinatorConversation(ctx, tx, userID, projectID)
	if err != nil {
		return core.Employee{}, "", err
	}
	emp, err := core.Coordinator(ctx, tx, projectID)
	if err == nil {
		if emp.PinAgent == nil {
			err = o.pinCoordinator(ctx, tx, &emp) // one from before coordinator_pick (#151)
		}
		return emp, conv, err
	}
	if !errors.Is(err, core.ErrNotFound) {
		return emp, conv, err
	}
	role, err := o.coordinatorRole(ctx, tx, userID)
	if err != nil {
		return emp, conv, err
	}
	emp, err = core.InsertEmployee(ctx, tx, core.NewEmployee{ProjectID: projectID, Name: "coordinator", Role: role,
		InstanceNo: 1, Look: role.Look})
	if err == nil {
		err = o.pinCoordinator(ctx, tx, &emp)
	}
	return emp, conv, err
}

// pinCoordinator pins the coordinator (one from before #151, or new) to its project's
// coordinator_pick under the project lock (e is reloaded). A pick its role copy cannot take (an
// agent since removed) is not run behind the user's back: the coordinator takes its role's first
// enabled agent and the project's coordinator_pick says so (project event).
func (o *Orchestrator) pinCoordinator(ctx context.Context, tx *core.Tx, e *core.Employee) error {
	if err := core.LockProject(ctx, tx, e.ProjectID); err != nil {
		return err
	}
	cur, err := core.EmployeeByID(ctx, tx, e.ID)
	if err != nil || cur.PinAgent != nil {
		*e = cur
		return err
	}
	p, err := o.project(ctx, tx, e.ProjectID)
	if err != nil {
		return err
	}
	err = PinNew(ctx, tx, cur, choiceOf(p.CoordinatorPick))
	if pickBroken(err) {
		err = o.repickCoordinator(ctx, tx, cur, p)
	}
	if err != nil {
		return err
	}
	*e, err = core.EmployeeByID(ctx, tx, e.ID)
	return err
}

// repickCoordinator pins the coordinator to its role's first enabled agent and writes it back as
// the project's coordinator_pick (none enabled: no pin, nothing to say).
func (o *Orchestrator) repickCoordinator(ctx context.Context, tx *core.Tx, e core.Employee, p store.Project) error {
	a, err := choiceAgent(e, "")
	if errors.Is(err, ErrAgentNotInRole) {
		return nil
	}
	pick := store.AgentPick{Agent: a.ID, Effort: p.CoordinatorPick.Effort}
	if err := PinNew(ctx, tx, e, choiceOf(pick)); err != nil {
		return err
	}
	return setCoordinatorPick(ctx, tx, e, pick, p.UserID)
}

// MemberRoles lists the project owner's member role templates that thread t may spawn: those of
// OnlyRoles the project does not switch off (roles_disabled).
func (o *Orchestrator) MemberRoles(ctx context.Context, q core.DB, t core.Thread) ([]store.Role, error) {
	p, err := o.project(ctx, q, t.ProjectID)
	if err != nil {
		return nil, err
	}
	all, err := o.userRoles(ctx, q, p.UserID)
	if err != nil {
		return nil, err
	}
	var out []store.Role
	for _, r := range all {
		allowed := len(t.OnlyRoles) == 0 || slices.Contains(t.OnlyRoles, r.Role)
		if r.Tier == "member" && allowed && !slices.Contains(p.RolesDisabled, r.Role) {
			out = append(out, r)
		}
	}
	return out, nil
}

// CheckRoleOn refuses (ErrRoleDisabled) a role the project switched off, named by any of names.
func (o *Orchestrator) CheckRoleOn(ctx context.Context, q core.DB, projectID string, names ...string) error {
	p, err := o.project(ctx, q, projectID)
	if err != nil {
		return err
	}
	return disabledRole(p.RolesDisabled, names...)
}

// disabledRole is ErrRoleDisabled naming the first of names that is switched off, nil for none.
func disabledRole(off []string, names ...string) error {
	i := slices.IndexFunc(names, func(n string) bool { return slices.Contains(off, n) })
	if i < 0 {
		return nil
	}
	return fmt.Errorf("%w：%s", ErrRoleDisabled, names[i])
}

// userRoles are the user's templates, or the platform defaults when there are none yet.
func (o *Orchestrator) userRoles(ctx context.Context, q core.DB, userID string) ([]store.Role, error) {
	all, err := o.store.On(q).Roles(ctx, userID)
	if err != nil || len(all) > 0 {
		return all, err
	}
	return roles.Defaults(roles.DefaultLooks()), nil
}

func (o *Orchestrator) coordinatorRole(ctx context.Context, q core.DB, userID string) (store.Role, error) {
	list, err := o.userRoles(ctx, q, userID)
	if err != nil {
		return store.Role{}, err
	}
	for _, r := range list {
		if r.Tier == "coordinator" {
			return r, nil
		}
	}
	return defaultCoordinator(), nil
}

// handoffSummary is the first message of a fresh session that replaces a lost one (§6.2).
func (o *Orchestrator) handoffSummary(ctx context.Context, tx *core.Tx, e core.Employee) (string, error) {
	return o.recap(ctx, tx, e, fmt.Sprintf("[会话恢复] 你之前的会话记录无法恢复（换了节点，或节点上的会话记录丢失），平台开了新会话让你继续担任 %s（%s）。"+
		"下面是平台整理的现状和最近的对话，请接着之前的工作继续，不要从头再来，也不要向用户重复已经说过的话：\n", e.Name, e.Role))
}

// recap is intro followed by the platform's recap of the employee's work: its thread's plan, its
// open questions, the recent conversation and the node's digest of its last session.
func (o *Orchestrator) recap(ctx context.Context, tx *core.Tx, e core.Employee, intro string) (string, error) {
	var b strings.Builder
	b.WriteString(intro)
	if e.WorkThreadID() != nil {
		if err := o.threadDigest(ctx, tx, &b, e); err != nil {
			return "", err
		}
	}
	if err := openQuestionsDigest(ctx, tx, &b, e); err != nil {
		return "", err
	}
	conv, err := o.conversationOf(ctx, tx, e)
	if err != nil {
		return "", err
	}
	if err := recentDigest(ctx, tx, &b, e, conv); err != nil {
		return "", err
	}
	digest, err := core.LatestSessionDigest(ctx, tx, e.ID)
	if err != nil {
		return "", err
	}
	if digest != "" {
		b.WriteString("\n下面是节点从你上一个会话的记录里整理出的工作现场（文件路径相对工作目录）：\n" + digest + "\n")
	}
	return b.String(), nil
}

// recapMessages is how many recent messages the recap quotes.
const recapMessages = 20

// recentDigest quotes the employee's recent conversation (delivered messages and its replies).
func recentDigest(ctx context.Context, tx *core.Tx, b *strings.Builder, e core.Employee, conv string) error {
	// System events (#105) are quoted as the notes they were (平台：<full text>): addressed to the
	// employee (meta.to; scheduled posts carry it too), only a scheduled post now reads 平台, not 用户.
	rows, err := store.Query(ctx, tx, `SELECT role, author, content FROM (SELECT id, role, author, content FROM at_messages
		WHERE conversation_id = $1 AND kind IN ('chat','note','interrupt','event')
		AND ((role = 'leader' AND author = $2) OR (delivered_at IS NOT NULL AND (role = 'user' OR meta->>'to' = $2)))
		ORDER BY id DESC LIMIT $3) x ORDER BY id`, conv, e.Name, recapMessages)
	if err != nil {
		return err
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var role, author, content string
		if err := rows.Scan(&role, &author, &content); err != nil {
			return err
		}
		lines = append(lines, fmt.Sprintf("- %s：%s", speaker(role, author, e.Name), clip(content, 600)))
	}
	if len(lines) > 0 {
		b.WriteString("\n最近的对话（旧→新）：\n" + strings.Join(lines, "\n") + "\n")
	}
	return rows.Err()
}

func speaker(role, author, self string) string {
	switch {
	case role == "user":
		return "用户"
	case role == "leader" && author == self:
		return "你"
	}
	return "平台"
}

// openQuestionsDigest lists the employee's questions still waiting for an answer.
func openQuestionsDigest(ctx context.Context, tx *core.Tx, b *strings.Builder, e core.Employee) error {
	asked, err := openRequests(ctx, tx, e, `kind <> 'approval' AND status = 'open'`)
	if err != nil || len(asked) == 0 {
		return err
	}
	b.WriteString("你提出、还没有回答的问题（回答会以消息送达，不要重复提问）：" + strings.Join(asked, "；") + "\n")
	return nil
}

func (o *Orchestrator) threadDigest(ctx context.Context, tx *core.Tx, b *strings.Builder, e core.Employee) error {
	plan, err := core.MainTasks(ctx, tx, *e.WorkThreadID())
	if err != nil {
		return err
	}
	b.WriteString("步骤：\n")
	for _, m := range plan {
		fmt.Fprintf(b, "- [%s] %s\n", m.Status, m.Title)
	}
	if e.Tier == "lead" {
		if err := tasksDigest(ctx, tx, b, *e.WorkThreadID()); err != nil {
			return err
		}
	}
	return nil
}

// tasksDigest lists the thread's tasks for the lead's recap.
func tasksDigest(ctx context.Context, tx *core.Tx, b *strings.Builder, threadID string) error {
	var tasks []struct{ ID, Who, Status, Instruction string }
	err := tx.Gorm(ctx).Table("at_tasks").
		Select("id, COALESCE(NULLIF(claimed_by, ''), assignee) AS who, status, instruction").
		Where("thread_id = ?", threadID).Order("created_at, id").Find(&tasks).Error
	if err != nil {
		return err
	}
	lines := make([]string, 0, len(tasks))
	for _, t := range tasks {
		lines = append(lines, fmt.Sprintf("- %s %s [%s] %s", t.ID, t.Who, t.Status, clip(t.Instruction, 200)))
	}
	if len(lines) > 0 {
		b.WriteString("旧任务：\n" + strings.Join(lines, "\n") + "\n")
	}
	return nil
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// hairPalette is the built-in hair colours (instance hair when the role has none).
func hairPalette(_ *Orchestrator) []string {
	return roles.DefaultLooks().Hair
}

func (o *Orchestrator) logErr(what string, err error) {
	if err != nil {
		o.log.Warn(what, "err", err)
	}
}
