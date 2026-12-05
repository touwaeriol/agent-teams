package scheduler

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/composer"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Errors for tool and REST callers.
var (
	ErrUnknownAssignee = errors.New("没有这个岗位或成员")
	ErrUnknownMain     = errors.New("计划里没有这个主任务（先 update_plan）")
	ErrUnknownDep      = errors.New("依赖的任务不存在")
	ErrDepCycle        = errors.New("依赖成环：这个依赖本身（直接或间接）在等这个任务")
	ErrDepEnded        = msg.Err("依赖的任务已失败或已取消，等它的任务永远不会开始（先重试它，或改依赖别的任务）")
	ErrTaskState       = msg.Err("任务当前状态不允许这个操作")
	ErrRoleExcluded    = errors.New("这个讨论串不用这个岗位（开讨论串时限定了岗位）")
	ErrBadBinding      = errors.New("任务绑定的 agent 或模型不可用")
)

// Assignment creates a small task.
type Assignment struct {
	Thread      core.Thread
	Assignee    string // role name (pool) or instance name (named)
	Instruction string
	Main        string // plan step title or id ("" = none)
	DependsOn   []string
	DepWait     string // core.DepWaitSubmitted or "" / core.DepWaitDone (as core.NewTask)
	Kind        string
	Parent      string
	CreatedBy   string
	Priority    int
	// ReservedFor keeps the task for that member for ReserveFor (rework of its own work).
	ReservedFor string
	// Attachments go with every brief of the task (assign_task attachments, checked by the caller).
	Attachments []core.AttachmentRef
	// Bind is the agent and model the task binds (checked against the role here); Group and
	// TargetBranch are stored as given (#93).
	Bind         core.TaskBinding
	Group        string
	TargetBranch string
}

// Assign validates and stores a task, then asks for a scheduling pass.
func (s *Scheduler) Assign(ctx context.Context, tx *core.Tx, a Assignment) (core.Task, bool, error) {
	e, named, err := resolveAssignee(ctx, tx, a.Thread, a.Assignee)
	if err != nil {
		return core.Task{}, false, err
	}
	if err := checkPoolBinding(ctx, tx, a.Thread, e, named, a.Bind); err != nil {
		return core.Task{}, false, err
	}
	if err := s.checkGroup(ctx, tx, a, e, named); err != nil {
		return core.Task{}, false, err
	}
	role := e.Role
	mainID, err := resolveMain(ctx, tx, a.Thread.ID, a.Main)
	if err != nil {
		return core.Task{}, false, err
	}
	if err := checkDeps(ctx, tx, a.Thread.ID, a.DependsOn); err != nil {
		return core.Task{}, false, err
	}
	task, err := core.InsertTask(ctx, tx, core.NewTask{Thread: a.Thread, MainTaskID: mainID, Assignee: a.Assignee, Role: role,
		Kind: a.Kind, Instruction: a.Instruction, DependsOn: a.DependsOn, DepWait: a.DepWait, Parent: a.Parent,
		Priority: a.Priority, CreatedBy: a.CreatedBy, Attachments: a.Attachments, Bind: a.Bind, Group: a.Group, TargetBranch: a.TargetBranch})
	if err != nil {
		return task, false, err
	}
	if a.ReservedFor != "" {
		if task, err = s.Reserve(ctx, tx, task, a.ReservedFor); err != nil {
			return task, false, err
		}
	}
	if err := tx.EmitTask(ctx, task); err != nil {
		return task, false, err
	}
	if err := s.tickMain(ctx, tx, task); err != nil {
		return task, false, err
	}
	s.kickAfter(tx, a.Thread.ProjectID)
	return task, !named, nil
}

// resolveAssignee returns the member the assignee names, or a member of the role it names, and
// whether it names one instance: a role or an instance of the thread's team (project members, the
// thread's legacy members), within the roles the thread was opened with.
func resolveAssignee(ctx context.Context, tx *core.Tx, t core.Thread, assignee string) (core.Employee, bool, error) {
	every := t
	every.OnlyRoles = nil // a role outside OnlyRoles is refused below with its own reason
	emps, err := core.ThreadTeam(ctx, tx, every)
	if err != nil {
		return core.Employee{}, false, err
	}
	for _, e := range emps {
		if e.Tier != "member" || (e.Name != assignee && e.Role != assignee) {
			continue
		}
		if len(t.OnlyRoles) > 0 && !slices.Contains(t.OnlyRoles, e.Role) {
			return e, false, fmt.Errorf("%w：%s（可用：%s）", ErrRoleExcluded, e.Role, strings.Join(t.OnlyRoles, "、"))
		}
		return e, e.Name == assignee, nil
	}
	return core.Employee{}, false, fmt.Errorf("%w：%s", ErrUnknownAssignee, assignee)
}

// checkBinding refuses a task binding no enabled agent of the member's role allows (assign_task
// agent, model; #93), listing the role's agents, and a model id of a bad format.
func checkBinding(e core.Employee, b core.TaskBinding) error {
	if !b.Set() {
		return nil
	}
	if b.Model != "" && !composer.ValidModel(b.Model) {
		return fmt.Errorf("%w：%s", ErrBadBinding, composer.ModelFormatProblem)
	}
	if len(store.MatchAgents(e.Agents(), b.Agent, b.Model)) > 0 {
		return nil
	}
	var have []string
	for _, a := range e.Agents() {
		have = append(have, a.ID+"（"+a.Runtime+"）")
	}
	want := strings.TrimSpace(b.Agent + " " + b.Model)
	return fmt.Errorf("%w：岗位 %s 没有能运行 %s 的启用方案（它的方案：%s）", ErrBadBinding, e.Role, want, strings.Join(have, "、"))
}

// checkPoolBinding is checkBinding for the named member, or for a task of the role's pool for
// any member of the role (members keep their own copy of the role, which may lack the agent).
func checkPoolBinding(ctx context.Context, tx *core.Tx, t core.Thread, e core.Employee, named bool, b core.TaskBinding) error {
	err := checkBinding(e, b)
	if err == nil || named {
		return err
	}
	team, terr := core.ThreadTeam(ctx, tx, t)
	if terr != nil {
		return terr
	}
	for _, m := range team {
		if m.Tier == "member" && m.Role == e.Role && checkBinding(m, b) == nil {
			return nil
		}
	}
	return err
}

func resolveMain(ctx context.Context, tx *core.Tx, threadID, main string) (*string, error) {
	if main == "" {
		return nil, nil
	}
	m, err := core.MainTaskByTitle(ctx, tx, threadID, main)
	if errors.Is(err, core.ErrNotFound) {
		return nil, fmt.Errorf("%w：%s", ErrUnknownMain, main)
	}
	if err != nil {
		return nil, err
	}
	return &m.ID, nil
}

// checkDeps refuses dependencies that do not exist, and failed or cancelled ones: a pending task
// waits for every dependency to be done, so it would never start (architecture.md §7.3).
func checkDeps(ctx context.Context, tx *core.Tx, threadID string, deps []string) error {
	for _, d := range deps {
		dep, err := core.TaskByID(ctx, tx, threadID, d)
		if err != nil {
			return fmt.Errorf("%w：%s", ErrUnknownDep, d)
		}
		if dep.Status == "failed" || dep.Status == "cancelled" {
			return fmt.Errorf("%w：%s（%s）", ErrDepEnded, d, dep.Status)
		}
	}
	return nil
}

// SetDeps replaces the dependencies of a pending task (set_task_deps): checked like assign_task's
// and refused when one waits on the task itself; the task is claimable at once when they are all met.
// A task already started (not finished) may only drop dependencies: the way to release a branch
// that carried an upstream since cancelled, once its commits are reverted (delivery.ErrUpstreamOpen).
func (s *Scheduler) SetDeps(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task, deps []string) (core.Task, error) {
	if task.Finished() {
		return task, fmt.Errorf("%w：%s 已经是 %s，不能再改依赖", ErrTaskState, task.ID, task.Status)
	}
	if task.Status != "pending" && slices.ContainsFunc(deps, func(d string) bool { return !slices.Contains(task.DependsOn, d) }) {
		return task, fmt.Errorf("%w：%s 是 %s，已开工的任务只能删依赖、不能加", ErrTaskState, task.ID, task.Status)
	}
	if isGateTask(task) {
		return task, fmt.Errorf("%w：%s 是平台开的%s关，依赖由平台维护", ErrTaskState, task.ID, gateName(task))
	}
	if err := checkDeps(ctx, tx, th.ID, deps); err != nil {
		return task, err
	}
	if err := checkCycle(ctx, tx, task, deps); err != nil {
		return task, err
	}
	task, err := core.SetTaskDeps(ctx, tx, task, deps)
	if err != nil {
		return task, err
	}
	s.kickAfter(tx, th.ProjectID)
	return task, tx.EmitTask(ctx, task)
}

// checkCycle refuses a dependency that is the task itself or waits on it.
func checkCycle(ctx context.Context, tx *core.Tx, task core.Task, deps []string) error {
	down, err := core.OpenDownstream(ctx, tx, task.ConversationID, task.ID)
	if err != nil {
		return err
	}
	for _, d := range deps {
		if d == task.ID || slices.ContainsFunc(down, func(t core.Task) bool { return t.ID == d }) {
			return fmt.Errorf("%w：%s", ErrDepCycle, d)
		}
	}
	return nil
}

// Cancel cancels a task; a member working on it is told to stop.
func (s *Scheduler) Cancel(ctx context.Context, tx *core.Tx, task core.Task, reason string) (core.Task, error) {
	if task.Finished() {
		return task, ErrTaskState
	}
	worker := task.ClaimedBy
	if task.SyncPending > 0 || task.CompactID != "" {
		worker = "" // its brief never went out: nothing to stop
	}
	task, err := s.finish(ctx, tx, task, "cancelled")
	if err != nil {
		return task, err
	}
	if err := s.cancelGroupWork(ctx, tx, task, worker); err != nil || worker == "" {
		return task, err
	}
	th, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return task, err
	}
	return task, s.tellMember(ctx, tx, th, worker, fmt.Sprintf("[Task %s · cancelled] %s 请停止这个任务。", task.ID, reason), "now")
}

// Retry puts a failed or blocked task back into the pool.
func (s *Scheduler) Retry(ctx context.Context, tx *core.Tx, task core.Task) (core.Task, error) {
	if !slices.Contains([]string{"failed", "blocked", "cancelled"}, task.Status) || task.Kind == "meeting" {
		return task, ErrTaskState // a meeting task ends with its meeting: start a new meeting instead
	}
	if err := checkGroupRetry(task); err != nil {
		return task, err
	}
	if err := panelRetry(ctx, tx, task); err != nil {
		return task, err
	}
	if err := checkDeps(ctx, tx, task.ConversationID, task.DependsOn); err != nil {
		return task, err
	}
	task, err := core.RequeueTask(ctx, tx, task, map[string]any{"claimed_by": "", "attempt": 0,
		"nudges": 0, "finished_at": nil, "claimed_at": nil})
	if err != nil {
		return task, err
	}
	if err := s.kickTaskAfter(ctx, tx, task); err != nil {
		return task, err
	}
	return task, tx.EmitTask(ctx, task)
}

// TaskDelivered marks a claimed task running once its brief reached the member's session, and
// counts the brief in that session (clear_after_tasks, shared-members.md §5).
func (s *Scheduler) TaskDelivered(ctx context.Context, tx *core.Tx, m core.Message, sessionID string) error {
	taskID, _ := m.Meta["task_id"].(string)
	if taskID == "" {
		return nil
	}
	task, err := core.LockTask(ctx, tx, m.ConversationID, taskID)
	if err != nil || task.Status != "claimed" {
		return ignoreMissing(err)
	}
	if task, err = s.setStatus(ctx, tx, task, "running"); err != nil {
		return err
	}
	if err := s.TaskStarted(ctx, tx, task); err != nil {
		return err
	}
	return briefDelivered(ctx, tx, task, sessionID)
}

// BlockAfterNudges is how many ended turns with a running task still open (and no active wake-up
// scheduled on it) mark the task blocked and notify the lead (§7.3).
const BlockAfterNudges = 3

// nudgeText reminds a member whose turn ended with the task still open (§7.3); nudgeScheduleHint
// is appended on the second reminder before the task becomes blocked.
const (
	nudgeText         = "[平台提醒] 任务 %s 还没有完成：如果已经做完，请调用 complete_task(task_id=\"%s\", summary=…)；没做完请继续。"
	nudgeScheduleHint = "等待时请用 schedule_create 设唤醒后再结束回合。"
)

// TurnEnded nudges twice (adding a schedule_create hint on the second), then on the
// BlockAfterNudges-th ended turn marks the task blocked and tells the lead. While an active
// one-off wake-up is bound to the task or the member has an open blocking card on it, no nudge
// is counted or sent, nor while the task is a meeting task of a meeting that gathers or talks
// (waitingOnPurpose). A turn the runtime ended with an error goes to TurnFailed instead.
func (s *Scheduler) TurnEnded(ctx context.Context, tx *core.Tx, sc core.SessionContext) error {
	e := sc.Employee
	task, ok, err := s.runningTask(ctx, tx, sc)
	if err != nil || !ok {
		return err
	}
	if err := s.autoPush(ctx, tx, e, task); err != nil {
		return err
	}
	if waiting, err := waitingOnPurpose(ctx, tx, e, task); err != nil || waiting {
		return err
	}
	task, err = core.UpdateTask(ctx, tx, task, map[string]any{"nudges": task.Nudges + 1})
	if err != nil {
		return err
	}
	if task.Nudges < BlockAfterNudges {
		text := fmt.Sprintf(nudgeText, task.ID, task.ID)
		if task.Nudges > 1 {
			text += nudgeScheduleHint
		}
		_, err := s.orch.Deliver(ctx, tx, e, orchestrator.Delivery{Text: text, Kind: "system", Priority: "later"})
		return err
	}
	task, err = s.setStatus(ctx, tx, task, "blocked")
	if err != nil {
		return err
	}
	th, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return err
	}
	return s.notifyLead(ctx, tx, th, fmt.Sprintf("[Task %s · %s · 需要关注] 累计 %d 次回合结束都没有调用 complete_task，任务已标为 blocked。",
		task.ID, e.Name, task.Nudges))
}

// runningTask is the member's running task an ended turn of sc concerns (ok false: not a member,
// or no running task). A project member's ended turn may free it for a task of another thread
// (shared-members.md §4.1): a pass follows.
func (s *Scheduler) runningTask(ctx context.Context, tx *core.Tx, sc core.SessionContext) (core.Task, bool, error) {
	e := sc.Employee
	if e.Tier != "member" {
		return core.Task{}, false, nil
	}
	if e.ProjectMember() {
		s.kickAfter(tx, e.ProjectID)
	}
	task, err := core.SessionTask(ctx, tx, sc)
	if err != nil || task.Status != "running" {
		return task, false, ignoreMissing(err)
	}
	return task, true, nil
}

// waitingOnPurpose: an active wake-up bound to the task, an open blocking card on it, or a meeting
// that gathers or talks (#93 §5.5) explains the member's ended turn: nothing is counted.
func waitingOnPurpose(ctx context.Context, tx *core.Tx, e core.Employee, task core.Task) (bool, error) {
	if woken, err := core.HasTaskWakeup(ctx, tx, e.ID, task); err != nil || woken {
		return woken, err
	}
	if waiting, err := core.HasTaskBlockingCard(ctx, tx, e.Name, task); err != nil || waiting {
		return waiting, err
	}
	return core.InLiveMeeting(ctx, tx, task)
}

// ResumeBlocked returns a member's TurnEnded-blocked task to running and resets nudges when the
// member resumes activity (a new turn or a tool call).
func (s *Scheduler) ResumeBlocked(ctx context.Context, tx *core.Tx, sc core.SessionContext) error {
	tid := core.SessionThread(sc)
	if tid == nil {
		return nil
	}
	_, err := s.orch.ResumeBlockedTask(ctx, tx, sc.Employee, *tid, "")
	if errors.Is(err, orchestrator.ErrBusyElsewhere) {
		return nil
	}
	return err
}

// autoPush pushes the member's committed work at the end of a turn, at most once per
// AutoPushEvery; review / decision tasks have nothing to push. A member without a node yet is
// skipped (nothing on any node to lose).
func (s *Scheduler) autoPush(ctx context.Context, tx *core.Tx, e core.Employee, task core.Task) error {
	if isGateTask(task) || e.NodeID == nil || !s.orch.HasRepo(ctx, e.ProjectID) || !s.pushDue(e.ID) {
		return nil
	}
	t, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return err
	}
	if err := tx.Savepoint(ctx, func(sub *core.Tx) error { return s.pushWork(ctx, sub, e, t, task) }); err != nil {
		s.log.Warn("auto push", "employee", e.Name, "err", err)
	}
	return nil
}

func (s *Scheduler) pushDue(employeeID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if last, ok := s.lastPush[employeeID]; ok && time.Since(last) < s.AutoPushEvery {
		return false
	}
	s.lastPush[employeeID] = time.Now()
	return true
}

// SessionLost returns the employee's running task to the pool (crash) with an attempt counted.
func (s *Scheduler) SessionLost(ctx context.Context, tx *core.Tx, sc core.SessionContext) error {
	task, err := core.SessionTask(ctx, tx, sc)
	if err != nil {
		return ignoreMissing(err)
	}
	_, err = s.release(ctx, tx, task, sc.Employee.Name, sc.Employee.Name+" 的会话崩溃了")
	return err
}

// release returns the task of a member whose session is gone to the pool with an attempt counted
// (failOrRetry; failed after MaxAttempts), as it is now; a group candidate fails instead
// (loseGroupWork; the zero task).
func (s *Scheduler) release(ctx context.Context, tx *core.Tx, task core.Task, who, reason string) (core.Task, error) {
	if core.GroupWork(task) {
		return core.Task{}, s.loseGroupWork(ctx, tx, task, who)
	}
	return s.failOrRetry(ctx, tx, task, reason)
}
