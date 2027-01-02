package orchapi

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
	"github.com/touwaeriol/agent-teams/server/internal/httpapi"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

type tidInput struct {
	TID string `path:"tid" maxLength:"64"`
}

type newThreadInput struct {
	PID            string `path:"pid" maxLength:"64"`
	IdempotencyKey string `header:"Idempotency-Key" maxLength:"128"`
	Body           struct {
		Title string                   `json:"title" minLength:"1" maxLength:"200"`
		Brief string                   `json:"brief,omitempty" maxLength:"50000"`
		Roles []orchestrator.RoleCount `json:"roles,omitempty" doc:"Restricts the thread to these member roles: the lead may assign tasks only to them (platform review, decision and fix tasks are exempt). Changed meaning: this used to override per-thread headcounts; members are project staff now, so count is ignored. Omitted = every role."`
	}
}

type threadOutput struct{ Body core.ThreadView }

type threadsInput struct {
	PID    string `path:"pid" maxLength:"64"`
	Status string `query:"status" doc:"Comma separated statuses"`
	Group  string `query:"group" enum:"waiting,active,done,"`
	// MilestoneID keeps one milestone's threads (noMilestone: those of none).
	MilestoneID string `query:"milestone_id" maxLength:"64" doc:"Only the threads of this milestone; none = those that belong to no milestone"`
}

type threadsOutput struct{ Body []core.ThreadView }

type threadByNoInput struct {
	PID string `path:"pid" maxLength:"64"`
	No  int    `path:"no" minimum:"1"`
}

// ThreadDetail is ThreadView plus what ?include= asked for (Mobile, api.md §3.12).
type ThreadDetail struct {
	core.ThreadView
	Messages  []core.MessageView  `json:"messages,omitempty"`
	Questions []core.QuestionView `json:"questions,omitempty"`
}

type getThreadInput struct {
	TID     string `path:"tid" maxLength:"64"`
	Include string `query:"include" doc:"messages,questions"`
}

type threadDetailOutput struct{ Body ThreadDetail }

type patchThreadInput struct {
	TID  string `path:"tid" maxLength:"64"`
	Body struct {
		Title       *string `json:"title,omitempty" minLength:"1" maxLength:"200"`
		Status      *string `json:"status,omitempty" enum:"paused,running,archived"`
		AutoApprove *bool   `json:"auto_approve,omitempty" doc:"Allow everything in this thread (needs sandbox isolation)"`
		Pinned      *bool   `json:"pinned,omitempty" doc:"Pin the thread to the top of its group, or unpin it"`
		Goal        *string `json:"goal,omitempty" maxLength:"300" doc:"What it is for, in one sentence; '' = the title says it. A change is told to the lead; refused (409 bad_state) once the thread ended"`
		MilestoneID *string `json:"milestone_id,omitempty" maxLength:"64" doc:"The milestone it belongs to; '' = none"`
	}
}

type mainTasksOutput struct{ Body []core.MainTaskView }

type patchMainInput struct {
	TID  string `path:"tid" maxLength:"64"`
	MID  string `path:"mid" maxLength:"64"`
	Body struct {
		Status string `json:"status" enum:"todo,doing,done"`
	}
}

type membersOutput struct{ Body []core.EmployeeBrief }

type memberInput struct {
	TID  string `path:"tid" maxLength:"64"`
	Name string `path:"name" maxLength:"64"`
}

type memberMessageInput struct {
	TID  string `path:"tid" maxLength:"64"`
	Name string `path:"name" maxLength:"64"`
	Body struct {
		Content string `json:"content" minLength:"1" maxLength:"100000"`
	}
}

type pageInput struct {
	TID    string `path:"tid" maxLength:"64"`
	Before string `query:"before"`
	Limit  int    `query:"limit" minimum:"0" maximum:"200"`
}

type activityInput struct {
	TID    string `path:"tid" maxLength:"64"`
	Before string `query:"before"`
	Limit  int    `query:"limit" minimum:"0" maximum:"200"`
	Actor  string `query:"actor" maxLength:"64" doc:"Only this employee's or sub-agent's (handle) activity"`
}

// MailPage is a page of thread mail (newest first).
type MailPage struct {
	Items      []core.MailView `json:"items"`
	NextCursor *string         `json:"next_cursor"`
}

type mailOutput struct{ Body MailPage }

// ActivityPage is a page of thread activity (newest first).
type ActivityPage struct {
	Items      []core.Activity `json:"items"`
	NextCursor *string         `json:"next_cursor"`
}

type activityOutput struct{ Body ActivityPage }

type mergeOutput struct{ Body []core.MergeEntryView }

type checksOutput struct{ Body []core.CheckView }

type openPRInput struct {
	TID  string `path:"tid" maxLength:"64"`
	Body struct {
		Title string `json:"title,omitempty" maxLength:"256"`
		Body  string `json:"body,omitempty" maxLength:"60000"`
		Force bool   `json:"force,omitempty" doc:"Open even if some plan steps are not done"`
	}
}

type completeInput struct {
	TID  string `path:"tid" maxLength:"64"`
	Body *struct {
		Summary string `json:"summary,omitempty" maxLength:"20000" doc:"Optional summary kept on the thread"`
	} `required:"false"`
}

type rejectInput struct {
	TID  string `path:"tid" maxLength:"64"`
	Body struct {
		Reason string `json:"reason" minLength:"1" maxLength:"20000"`
	}
}

// Usage is GET /api/threads/{tid}/usage.
type Usage struct {
	CostUSDEst *float64        `json:"cost_usd_est"`
	Tokens     UsageTokens     `json:"tokens"`
	ByEmployee []EmployeeUsage `json:"by_employee"`
}

// UsageTokens sums token usage.
type UsageTokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
}

// EmployeeUsage is one employee's share.
type EmployeeUsage struct {
	Employee   string      `json:"employee"`
	CostUSDEst *float64    `json:"cost_usd_est"`
	Tokens     UsageTokens `json:"tokens"`
}

type usageOutput struct{ Body Usage }

func (a *API) registerThreads(api huma.API) {
	t := "threads"
	huma.Register(api, op("create-thread", "POST", "/api/projects/{pid}/threads", t, status(201),
		summary("Open a thread directly (skipping the coordinator)")), a.createThread)
	huma.Register(api, op("list-threads", "GET", "/api/projects/{pid}/threads", t), a.listThreads)
	huma.Register(api, op("get-project-thread", "GET", "/api/projects/{pid}/threads/{no}", t,
		summary("One thread of a project by its number (a page opened at a thread's address need not wait for the list)")), a.getThreadByNo)
	huma.Register(api, op("get-thread", "GET", "/api/threads/{tid}", t), a.getThread)
	huma.Register(api, op("update-thread", "PATCH", "/api/threads/{tid}", t), a.updateThread)
	huma.Register(api, op("archive-thread", "POST", "/api/threads/{tid}/archive", t,
		summary("Archive a thread: it ends (sessions closed, checkouts cleaned) and leaves the main list")), a.archiveThread)
	huma.Register(api, op("complete-thread", "POST", "/api/threads/{tid}/complete", t,
		summary("Mark a thread done (the user closes it): sessions closed, coordinator told; refused while a PR waits for accept or reject")), a.completeThread)
	huma.Register(api, op("reopen-thread", "POST", "/api/threads/{tid}/reopen", t,
		summary("Reopen a done or failed thread: back to running (queued at the limit), the next message wakes the lead with its old conversation; archived threads are unarchived first")), a.reopenThread)
	huma.Register(api, op("unarchive-thread", "POST", "/api/threads/{tid}/unarchive", t,
		summary("Put an archived thread back: finished threads stay finished, others come back paused")), a.unarchiveThread)
	huma.Register(api, op("delete-thread", "DELETE", "/api/threads/{tid}", t, status(204),
		summary("Delete a thread: sessions closed, checkouts purged on the nodes, its records removed; deliverables stay in the library")), a.deleteThread)
	huma.Register(api, op("list-main-tasks", "GET", "/api/threads/{tid}/main-tasks", t), a.listMain)
	huma.Register(api, op("update-main-task", "PATCH", "/api/threads/{tid}/main-tasks/{mid}", t), a.updateMain)
	huma.Register(api, op("list-members", "GET", "/api/threads/{tid}/members", t), a.listMembers)
	huma.Register(api, op("interrupt-member", "POST", "/api/threads/{tid}/members/{name}/interrupt", t, status(202)), a.interruptMember)
	huma.Register(api, op("message-member", "POST", "/api/threads/{tid}/members/{name}/message", t, status(202)), a.messageMember)
	huma.Register(api, op("list-mail", "GET", "/api/threads/{tid}/mail", t), a.listMail)
	huma.Register(api, op("list-activity", "GET", "/api/threads/{tid}/activity", t), a.listActivity)
	huma.Register(api, op("list-merge-queue", "GET", "/api/threads/{tid}/merge-queue", t), a.listMerge)
	huma.Register(api, op("list-checks", "GET", "/api/threads/{tid}/checks", t), a.listChecks)
	huma.Register(api, op("open-pr", "POST", "/api/threads/{tid}/open-pr", t), a.openPR)
	huma.Register(api, op("accept-thread", "POST", "/api/threads/{tid}/accept", t), a.accept)
	huma.Register(api, op("reject-thread", "POST", "/api/threads/{tid}/reject", t), a.reject)
	huma.Register(api, op("thread-usage", "GET", "/api/threads/{tid}/usage", t), a.usage)
	a.registerThreadBatch(api)
	a.registerThreadMenu(api)
}

func (a *API) createThread(ctx context.Context, in *newThreadInput) (*threadOutput, error) {
	u, p, err := a.project(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	v, err := idempotent(ctx, a, u.ID, "thread:"+p.ID, in.IdempotencyKey, func() (core.ThreadView, error) {
		t, err := a.e.Orch.OpenThread(ctx, orchestrator.ThreadRequest{UserID: u.ID, ProjectID: p.ID, Title: strings.TrimSpace(in.Body.Title),
			Brief: in.Body.Brief, Roles: in.Body.Roles, OpenedBy: "user"})
		if err != nil {
			return core.ThreadView{}, err
		}
		return a.threadView(ctx, t)
	})
	if err != nil {
		return nil, fail(err, "没有这个项目")
	}
	return &threadOutput{Body: v}, nil
}

var groups = map[string][]string{
	"waiting": {"waiting", "review"},
	"active":  {"queued", "running", "waiting", "review", "paused"},
	"done":    {"done", "failed", "archived"},
}

// noMilestone is the milestone_id that asks for the threads of no milestone.
const noMilestone = "none"

func (a *API) listThreads(ctx context.Context, in *threadsInput) (*threadsOutput, error) {
	_, p, err := a.project(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	statuses := groups[in.Group]
	if in.Status != "" {
		statuses = strings.Split(in.Status, ",")
	}
	threads, err := core.Threads(ctx, a.e.Core.Pool, p.ID, statuses)
	if err != nil {
		return nil, err
	}
	if in.MilestoneID != "" {
		want := in.MilestoneID
		if want == noMilestone {
			want = ""
		}
		threads = slices.DeleteFunc(threads, func(t core.Thread) bool { return deref(t.MilestoneID) != want })
	}
	views, err := a.listViews(ctx, threads)
	return &threadsOutput{Body: views}, err
}

func (a *API) getThreadByNo(ctx context.Context, in *threadByNoInput) (*threadOutput, error) {
	_, p, err := a.project(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	t, err := core.ThreadByNo(ctx, a.e.Core.Pool, p.ID, in.No)
	if err != nil {
		return nil, fail(err, "没有这个任务")
	}
	v, err := a.threadView(ctx, t)
	return &threadOutput{Body: v}, err
}

func (a *API) getThread(ctx context.Context, in *getThreadInput) (*threadDetailOutput, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	v, err := a.threadView(ctx, t)
	if err != nil {
		return nil, err
	}
	d := ThreadDetail{ThreadView: v}
	if strings.Contains(in.Include, "messages") {
		if d.Messages, err = a.recentMessages(ctx, t.ID); err != nil {
			return nil, err
		}
	}
	if strings.Contains(in.Include, "questions") {
		qs, err := core.ConversationQuestions(ctx, a.e.Core.Pool, t.ID, "open")
		if err != nil {
			return nil, err
		}
		if d.Questions, err = a.questionViews(ctx, qs); err != nil {
			return nil, err
		}
	}
	return &threadDetailOutput{Body: d}, nil
}

func (a *API) recentMessages(ctx context.Context, convID string) ([]core.MessageView, error) {
	msgs, err := core.Messages(ctx, a.e.Core.Pool, convID, 0, 30)
	out := make([]core.MessageView, 0, len(msgs))
	if err != nil {
		return out, err
	}
	for _, m := range msgs {
		out = append(out, core.MessageViewOf(m))
	}
	return out, core.MarkExpiredMessages(ctx, a.e.Core.Pool, out)
}

func (a *API) updateThread(ctx context.Context, in *patchThreadInput) (*threadOutput, error) {
	u, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	if in.Body.Goal != nil || deref(in.Body.Status) == "running" {
		a.e.Orch.WarmProject(ctx, t.ProjectID) // telling the lead, or resuming, may open its session
	}
	err = a.e.Core.InTx(ctx, func(tx *core.Tx) error { return a.patchThread(ctx, tx, u.ID, t, in) })
	if err != nil {
		return nil, fail(err, "没有这个任务")
	}
	t, err = core.ThreadByID(ctx, a.e.Core.Pool, t.ID)
	if err != nil {
		return nil, err
	}
	v, err := a.threadView(ctx, t)
	return &threadOutput{Body: v}, err
}

func (a *API) patchThread(ctx context.Context, tx *core.Tx, userID string, t core.Thread, in *patchThreadInput) error {
	if in.Body.Status != nil && *in.Body.Status == "archived" { // reaches its subthreads: locked before the first event
		if _, _, err := core.LockThreadTree(ctx, tx, t.ID); err != nil {
			return err
		}
	}
	if in.Body.Title != nil {
		if err := core.UpdateThread(ctx, tx, t.ID, map[string]any{"title": strings.TrimSpace(*in.Body.Title)}); err != nil {
			return err
		}
		if err := tx.EmitThread(ctx, t.ID); err != nil {
			return err
		}
	}
	if in.Body.Goal != nil {
		if err := a.setGoal(ctx, tx, userID, t.ID, *in.Body.Goal); err != nil {
			return err
		}
	}
	if in.Body.MilestoneID != nil {
		if err := placeThread(ctx, tx, t, *in.Body.MilestoneID); err != nil {
			return err
		}
	}
	if in.Body.Pinned != nil && *in.Body.Pinned != (t.PinnedAt != nil) {
		if err := core.SetThreadPinned(ctx, tx, t.ID, *in.Body.Pinned); err != nil {
			return err
		}
		if err := tx.EmitThread(ctx, t.ID); err != nil {
			return err
		}
	}
	if in.Body.AutoApprove != nil && *in.Body.AutoApprove != t.AutoApprove {
		if err := a.e.Approvals.SetThreadAutoApprove(ctx, tx, t, *in.Body.AutoApprove); err != nil {
			return err
		}
		auditTx(ctx, tx, userID, "thread_auto_approve", t.ID, map[string]any{"on": *in.Body.AutoApprove})
	}
	if in.Body.Status == nil {
		return nil
	}
	cur, err := core.LockThread(ctx, tx, t.ID)
	if err != nil {
		return err
	}
	return a.changeStatus(ctx, tx, cur, *in.Body.Status)
}

// setGoal changes what the thread is for and tells its lead when that says something else now.
func (a *API) setGoal(ctx context.Context, tx *core.Tx, userID, threadID, goal string) error {
	was, err := core.LockThread(ctx, tx, threadID)
	if err != nil {
		return err
	}
	if core.ThreadEnded(was.Status) {
		return httpapi.Failf(http.StatusConflict, "bad_state", "任务现在是 {status}，不能改目标", "status", was.Status)
	}
	now := was
	if now.Goal = strings.Join(strings.Fields(goal), " "); now.Goal == was.Goal {
		return nil
	}
	if err := core.UpdateThread(ctx, tx, was.ID, map[string]any{"goal": now.Goal}); err != nil {
		return err
	}
	auditTx(ctx, tx, userID, "thread_goal", was.ID, map[string]any{"from": was.Goal, "to": now.Goal})
	if err := a.e.Orch.UserChangedGoal(ctx, tx, now, was.GoalOrTitle()); err != nil {
		return err
	}
	return tx.EmitThread(ctx, was.ID)
}

// placeThread moves the thread to a milestone ("" = none).
func placeThread(ctx context.Context, tx *core.Tx, t core.Thread, milestone string) error {
	// Locked before the milestone is looked up and referenced: its delete holds the project.
	if err := core.LockThreads(ctx, tx, "id = ?", t.ID); err != nil {
		return err
	}
	if err := core.LockProject(ctx, tx, t.ProjectID); err != nil {
		return err
	}
	set := map[string]any{"milestone_id": nil}
	if milestone != "" {
		m, err := core.MilestoneByRef(ctx, tx, t.ProjectID, milestone)
		if err != nil {
			return err
		}
		set["milestone_id"] = m.ID
	}
	if err := core.UpdateThread(ctx, tx, t.ID, set); err != nil {
		return err
	}
	return tx.EmitThread(ctx, t.ID)
}

func (a *API) changeStatus(ctx context.Context, tx *core.Tx, t core.Thread, next string) error {
	switch {
	case next == t.Status:
		return nil
	case next == "paused" && (t.Status == "running" || t.Status == "waiting" || t.Status == "queued"):
		return a.e.Orch.Pause(ctx, tx, t, "user")
	case next == "running" && t.Status == "paused":
		return a.e.Orch.Resume(ctx, tx, t)
	case next == "archived":
		_, err := a.e.Orch.Archive(ctx, tx, t.ID)
		return err
	}
	return httpapi.Failf(http.StatusConflict, "bad_state", "任务现在是 {status}，不能改成 {next}", "status", t.Status, "next", next)
}

func (a *API) archiveThread(ctx context.Context, in *tidInput) (*threadOutput, error) {
	return a.lifecycle(ctx, in.TID, "thread_archive", func(ctx context.Context, tx *core.Tx, t core.Thread) error {
		_, err := a.e.Orch.Archive(ctx, tx, t.ID)
		return err
	})
}

func (a *API) completeThread(ctx context.Context, in *completeInput) (*threadOutput, error) {
	summary := ""
	if in.Body != nil {
		summary = in.Body.Summary
	}
	return a.lifecycle(ctx, in.TID, "thread_complete", func(ctx context.Context, tx *core.Tx, t core.Thread) error {
		return a.e.Orch.Complete(ctx, tx, t, summary)
	})
}

func (a *API) reopenThread(ctx context.Context, in *tidInput) (*threadOutput, error) {
	return a.lifecycle(ctx, in.TID, "thread_reopen", func(ctx context.Context, tx *core.Tx, t core.Thread) error {
		return a.e.Orch.Reopen(ctx, tx, t, "user")
	})
}

func (a *API) unarchiveThread(ctx context.Context, in *tidInput) (*threadOutput, error) {
	return a.lifecycle(ctx, in.TID, "thread_unarchive", a.e.Orch.Unarchive)
}

// lifecycle runs one status change under the lock of the thread and its subthreads (Archive reaches
// them), audits it and returns the thread.
func (a *API) lifecycle(ctx context.Context, tid, action string, change func(context.Context, *core.Tx, core.Thread) error) (*threadOutput, error) {
	u, t, err := a.thread(ctx, tid)
	if err != nil {
		return nil, err
	}
	err = a.e.Core.InTx(ctx, func(tx *core.Tx) error {
		cur, _, err := core.LockThreadTree(ctx, tx, t.ID)
		if err != nil {
			return err
		}
		auditTx(ctx, tx, u.ID, action, t.ID, map[string]any{"from": cur.Status})
		return change(ctx, tx, cur)
	})
	if err != nil {
		return nil, fail(err, "没有这个任务")
	}
	if t, err = core.ThreadByID(ctx, a.e.Core.Pool, t.ID); err != nil {
		return nil, err
	}
	v, err := a.threadView(ctx, t)
	return &threadOutput{Body: v}, err
}

func (a *API) deleteThread(ctx context.Context, in *tidInput) (*struct{}, error) {
	u, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	err = a.e.Core.InTx(ctx, func(tx *core.Tx) error {
		cur, err := core.LockThreadForDelete(ctx, tx, t.ID)
		if err != nil {
			return err
		}
		auditTx(ctx, tx, u.ID, "thread_delete", t.ID, map[string]any{"no": cur.No, "title": cur.Title, "status": cur.Status})
		return a.e.Orch.DeleteThread(ctx, tx, cur, func() error { return a.e.Delivery.PurgeThread(ctx, tx, cur) })
	})
	return nil, fail(err, "没有这个任务")
}

func auditTx(ctx context.Context, tx *core.Tx, userID, action, target string, detail map[string]any) {
	_ = tx.Gorm(ctx).Table("at_audit_log").Create(map[string]any{"user_id": userID, "actor": "user:" + userID,
		"action": action, "target_type": "thread", "target_id": target, "detail": store.Param(detail)}).Error
}

func (a *API) listMain(ctx context.Context, in *tidInput) (*mainTasksOutput, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	views, err := core.MainTaskViews(ctx, a.e.Core.Pool, t.ID)
	return &mainTasksOutput{Body: views}, err
}

func (a *API) updateMain(ctx context.Context, in *patchMainInput) (*mainTasksOutput, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	err = a.e.Core.InTx(ctx, func(tx *core.Tx) error {
		if err := core.SetMainTaskStatus(ctx, tx, t.ID, in.MID, in.Body.Status, false); err != nil {
			return err
		}
		if err := tx.EmitMainTasks(ctx, t); err != nil {
			return err
		}
		return tx.EmitThread(ctx, t.ID)
	})
	if err != nil {
		return nil, fail(err, "没有这个步骤")
	}
	views, err := core.MainTaskViews(ctx, a.e.Core.Pool, t.ID)
	return &mainTasksOutput{Body: views}, err
}

func (a *API) listMembers(ctx context.Context, in *tidInput) (*membersOutput, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	briefs, err := a.e.Core.EmployeeBriefs(ctx, a.e.Core.Pool, t.ProjectID, &t.ID)
	return &membersOutput{Body: briefs}, err
}

func (a *API) interruptMember(ctx context.Context, in *memberInput) (*struct{}, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	return nil, fail(a.e.Orch.InterruptMember(ctx, t, in.Name), "没有这个员工")
}

func (a *API) messageMember(ctx context.Context, in *memberMessageInput) (*messageOutput, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	m, err := a.e.Orch.MessageMember(ctx, t, in.Name, strings.TrimSpace(in.Body.Content))
	if err != nil {
		return nil, fail(err, "没有这个员工")
	}
	return &messageOutput{Body: core.MessageViewOf(m)}, nil
}

func (a *API) listMail(ctx context.Context, in *pageInput) (*mailOutput, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	limit := pageLimit(in.Limit, 50)
	mail, err := core.MailPage(ctx, a.e.Core.Pool, t.ID, parseCursor(in.Before), limit)
	if err != nil {
		return nil, err
	}
	page := MailPage{Items: make([]core.MailView, 0, len(mail))}
	for _, m := range mail {
		page.Items = append(page.Items, core.MailViewOf(m))
	}
	if len(mail) > 0 {
		page.NextCursor = cursorOf(mail[len(mail)-1].ID, len(mail) == limit)
	}
	return &mailOutput{Body: page}, nil
}

func (a *API) listActivity(ctx context.Context, in *activityInput) (*activityOutput, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	limit := pageLimit(in.Limit, 50)
	acts, err := core.ActorActivity(ctx, a.e.Core.Pool, t.ID, in.Actor, parseCursor(in.Before), limit)
	if err != nil {
		return nil, err
	}
	page := ActivityPage{Items: acts}
	if len(acts) > 0 {
		page.NextCursor = cursorOf(acts[len(acts)-1].ID, len(acts) == limit)
	}
	return &activityOutput{Body: page}, nil
}

func (a *API) listMerge(ctx context.Context, in *tidInput) (*mergeOutput, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	entries, err := core.MergeQueue(ctx, a.e.Core.Pool, t.ID, false)
	out := make([]core.MergeEntryView, 0, len(entries))
	for _, m := range entries {
		out = append(out, core.MergeViewOf(m, t.No))
	}
	return &mergeOutput{Body: out}, err
}

func (a *API) listChecks(ctx context.Context, in *tidInput) (*checksOutput, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	return &checksOutput{Body: a.e.Delivery.PRChecks(ctx, t)}, nil
}

func (a *API) openPR(ctx context.Context, in *openPRInput) (*threadOutput, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	t, err = a.e.Delivery.OpenPR(ctx, t.ID, delivery.PRRequest{Title: in.Body.Title, Body: in.Body.Body, Force: in.Body.Force, By: "user"})
	if err != nil {
		return nil, fail(err, "没有这个任务")
	}
	v, err := a.threadView(ctx, t)
	return &threadOutput{Body: v}, err
}

func (a *API) accept(ctx context.Context, in *tidInput) (*threadOutput, error) {
	u, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	if _, err := a.e.Delivery.Accept(ctx, u.ID, t.ID); err != nil {
		return nil, fail(err, "没有这个任务")
	}
	t, err = core.ThreadByID(ctx, a.e.Core.Pool, t.ID)
	if err != nil {
		return nil, err
	}
	v, err := a.threadView(ctx, t)
	return &threadOutput{Body: v}, err
}

func (a *API) reject(ctx context.Context, in *rejectInput) (*threadOutput, error) {
	u, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	t, err = a.e.Delivery.Reject(ctx, u.ID, t.ID, in.Body.Reason)
	if err != nil {
		return nil, fail(err, "没有这个任务")
	}
	v, err := a.threadView(ctx, t)
	return &threadOutput{Body: v}, err
}

func (a *API) usage(ctx context.Context, in *tidInput) (*usageOutput, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	rows, err := store.Query(ctx, a.e.Core.Pool, `SELECT COALESCE(e.name, r.handle) AS name, sum(u.cost_usd)::float8, COALESCE(sum(u.input_tokens),0)::bigint,
		COALESCE(sum(u.output_tokens),0)::bigint, COALESCE(sum(u.cache_read_tokens),0)::bigint, COALESCE(sum(u.cache_write_tokens),0)::bigint
		FROM at_usage u JOIN at_agent_sessions s ON s.id = u.session_id LEFT JOIN at_employees e ON e.id = s.employee_id
		LEFT JOIN at_agent_runs r ON r.id = s.run_id
		WHERE u.thread_id = $1 GROUP BY 1 ORDER BY 1`, t.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := Usage{ByEmployee: []EmployeeUsage{}}
	for rows.Next() {
		var eu EmployeeUsage
		if err := rows.Scan(&eu.Employee, &eu.CostUSDEst, &eu.Tokens.Input, &eu.Tokens.Output, &eu.Tokens.CacheRead, &eu.Tokens.CacheWrite); err != nil {
			return nil, err
		}
		out.add(eu)
	}
	return &usageOutput{Body: out}, rows.Err()
}

func (u *Usage) add(eu EmployeeUsage) {
	u.ByEmployee = append(u.ByEmployee, eu)
	u.Tokens.Input += eu.Tokens.Input
	u.Tokens.Output += eu.Tokens.Output
	u.Tokens.CacheRead += eu.Tokens.CacheRead
	u.Tokens.CacheWrite += eu.Tokens.CacheWrite
	if eu.CostUSDEst != nil {
		total := *eu.CostUSDEst
		if u.CostUSDEst != nil {
			total += *u.CostUSDEst
		}
		u.CostUSDEst = &total
	}
}
