// Package orchestrator decides which employees have sessions and where
// (architecture.md §6, §7.1): the project coordinator (never touches code),
// thread leads and members instantiated from role templates, message routing
// user ↔ coordinator ↔ threads, session open/release/resume/handoff on the
// nodes, thread lifecycle with the running-thread limit, and status reported
// upward to the coordinator. Everything it decides is in PostgreSQL; node
// commands go through the gateway's outbox.
package orchestrator

import (
	"context"
	"errors"
	"log/slog"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/kv"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/office"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/status"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// DefaultModel is the last resort of a Claude session when neither the employee, the project,
// nor the role names a model (CLAUDE.md: claude-opus-5-5).
const DefaultModel = runtimes.ClaudeDefaultModel

// DefaultCodexModel is the last resort of a Codex session: empty, i.e. the Codex CLI picks its
// own default (the node leaves an empty model out of thread/start; app-server rejects model "",
// so this needs a node that does). Never a Claude id: Codex cannot run it.
const DefaultCodexModel = ""

// Errors the REST layer maps to status codes.
var (
	ErrNoNode        = msg.Err("没有可用的节点：请先在“节点”页添加并启动一个节点")
	ErrNotActive     = msg.Err("讨论串不在进行中")
	ErrNotArchived   = msg.Err("讨论串没有归档")
	ErrArchived      = msg.Err("讨论串已归档，取消归档后再继续")
	ErrTooManyImages = msg.Err("一条消息最多 20 个附件")
	ErrNoEmployee    = msg.Err("没有这个员工")
	ErrBadState      = msg.Err("当前状态不允许这个操作")
	ErrNotFound      = core.ErrNotFound
	ErrRoleNotFound  = msg.Err("团队里没有这个岗位")
	ErrPRAwaiting    = msg.Err("讨论串还有等待合并的 PR：请先接受（合并）或拒绝，不能直接标记为完成")
	ErrMerging       = msg.Err("合并队列里还有正在合并的条目，等它们处理完再标记为完成")
)

// Orchestrator is the session and thread engine.
type Orchestrator struct {
	core   *core.Store
	store  *store.Store
	gw     *nodegw.Gateway
	status *status.Engine
	gh     *ghops.GitHub
	office *office.Registry
	log    *slog.Logger

	// Vault opens the sealed env and header values of MCP servers; nil or not Ready: servers with
	// values are left out.
	Vault *credvault.Vault
	// Kick asks the scheduler to look at a project's task queue (set by the engine).
	Kick func(ctx context.Context, projectID string)
	// ThreadEnded runs (after commit) when a thread reaches done/failed/archived: cleanup.
	ThreadEnded func(ctx context.Context, threadID string)
	// EndRuns cancels a thread's sub-agent runs in the transaction that ends it (agentrun; nil = none).
	EndRuns func(ctx context.Context, tx *core.Tx, t core.Thread) error
	// PauseRuns interrupts a thread's working runs when it pauses, ResumeRuns sends them on when it
	// runs again (agentrun; nil = none).
	PauseRuns, ResumeRuns func(ctx context.Context, tx *core.Tx, t core.Thread) error
	// Approvals is consulted for allowed_tools expansion of remembered rules.
	Rules func(ctx context.Context, q core.DB, projectID string, threadID *string, employee string) ([]string, error)
	// RefContext resolves @ reference chips (meta.refs) again into the context block a
	// forwarded message carries to the lead (set by the REST layer, which owns the lookups).
	RefContext func(ctx context.Context, userID, projectID string, chips []map[string]any) string
	// ChatAnswers runs when the user types a message while the employee still has question cards
	// open for the user in this conversation (set by the engine: toolsvc owns questions): waiting
	// calls are released and the returned note ("" = none) tells the employee to close the cards
	// the message answers (close_question).
	ChatAnswers func(ctx context.Context, tx *core.Tx, c core.Conversation, emp core.Employee, userID, content string) (string, error)
	// SessionTitle names a session from its employee's reply (the reply's # heading; set by the
	// engine, nil = never); called after the reply commits.
	SessionTitle func(ctx context.Context, projectID, reply string)
	// SharedFolder is session.open fs for a session of the user's project on a node (nil or a nil
	// result: no shared folder; set by the engine when the console has AGENT_TEAMS_FS_*).
	SharedFolder func(ctx context.Context, q core.DB, userID, nodeID, projectID string) (*protocol.SessionOpenFs, error)
	// Delivered runs for a message folded into another one's first message once it is stamped
	// delivered, as for a session.delivered from the node (set by the engine: a task brief
	// starts its task); nil = nothing.
	Delivered func(ctx context.Context, tx *core.Tx, m core.Message, sessionID string) error
	// RunLost hands a sub-agent run whose session cannot be (re)opened or prepared to the run
	// engine (kind RunLostNoNode / RunLostPrepare; set by the engine, nil = nothing).
	RunLost func(ctx context.Context, tx *core.Tx, run core.AgentRun, kind string) error
	// RunOpened tells the run engine a run's session opened (session.opened without a failed
	// resume; set by the engine, nil = nothing).
	RunOpened func(ctx context.Context, tx *core.Tx, run core.AgentRun) error
	// KV keeps short-lived session marks (modeldown.go; set by the engine, in-process by default).
	KV kv.KV
	// BusyRetry is how long a session.open refused with busy waits before it is sent again
	// (CommandRejected; DefaultBusyRetry).
	BusyRetry time.Duration
}

// New builds the orchestrator.
func New(cs *core.Store, st *store.Store, gw *nodegw.Gateway, se *status.Engine, gh *ghops.GitHub, reg *office.Registry,
	log *slog.Logger) *Orchestrator {
	return &Orchestrator{core: cs, store: st, gw: gw, status: se, gh: gh, office: reg, log: log, BusyRetry: DefaultBusyRetry,
		KV:          kv.NewMemory(),
		Kick:        func(context.Context, string) {},
		ThreadEnded: func(context.Context, string) {},
		Rules:       func(context.Context, core.DB, string, *string, string) ([]string, error) { return nil, nil },
		ChatAnswers: func(context.Context, *core.Tx, core.Conversation, core.Employee, string, string) (string, error) {
			return "", nil
		}}
}

// Core exposes the data layer.
func (o *Orchestrator) Core() *core.Store { return o.core }

// Gateway exposes the node gateway.
func (o *Orchestrator) Gateway() *nodegw.Gateway { return o.gw }

// Status exposes the status engine.
func (o *Orchestrator) Status() *status.Engine { return o.status }

// project loads a project by id (no owner scope: engines act for the owner).
func (o *Orchestrator) project(ctx context.Context, q core.DB, id string) (store.Project, error) {
	userID, err := core.ProjectOwner(ctx, q, id)
	if err != nil {
		return store.Project{}, err
	}
	return o.store.On(q).ProjectOf(ctx, userID, id)
}

// Project exposes project loading to the other engines.
func (o *Orchestrator) Project(ctx context.Context, id string) (store.Project, error) {
	return o.project(ctx, o.core.Pool, id)
}

// touch recomputes an employee's status after the transaction commits.
func (o *Orchestrator) touch(tx *core.Tx, employeeID, cause string) {
	tx.AfterCommit(func(ctx context.Context) {
		o.status.Observe(ctx, employeeID, status.Observation{Kind: status.Touch, Cause: cause})
	})
}

// Touch exposes touch to the other engines.
func (o *Orchestrator) Touch(tx *core.Tx, employeeID, cause string) { o.touch(tx, employeeID, cause) }

// ErrBusyElsewhere reports that a shared member is running a turn in another thread, so moving
// it back right now would close that live session mid-turn.
var ErrBusyElsewhere = errors.New("orchestrator: member in turn in another thread")

// ResumeBlockedTask returns a member's TurnEnded-blocked task (status = 'blocked' and nudges > 0)
// in threadID (matching taskID when non-empty, else the newest one) back to running with nudges
// cleared, moving a shared member back to threadID when it wandered elsewhere while idle.
// When the member is currently running a turn in another thread, it returns ErrBusyElsewhere
// without closing that session or changing the task.
func (o *Orchestrator) ResumeBlockedTask(ctx context.Context, tx *core.Tx, e core.Employee, threadID, taskID string) (bool, error) {
	has, err := core.HasBlockedTask(ctx, tx, e, threadID, taskID)
	if err != nil || !has {
		return false, err
	}
	if err := core.LockProject(ctx, tx, e.ProjectID); err != nil {
		return false, err
	}
	task, err := core.LockBlockedTask(ctx, tx, e, threadID, taskID)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	busy, err := inTurnElsewhere(ctx, tx, e, task.ConversationID)
	if err != nil {
		return false, err
	}
	if busy {
		return false, ErrBusyElsewhere
	}
	if e, err = o.MoveToThread(ctx, tx, e, task.ConversationID); err != nil {
		return false, err
	}
	if task, err = core.UpdateTask(ctx, tx, task, map[string]any{"nudges": 0}); err != nil {
		return false, err
	}
	if task, err = core.SetTaskStatus(ctx, tx, task, "running"); err != nil {
		return false, err
	}
	o.Touch(tx, e.ID, "task:"+task.ID)
	return true, tx.EmitTask(ctx, task)
}

// HasRepo reports whether a project works in a GitHub repository.
func (o *Orchestrator) HasRepo(ctx context.Context, projectID string) bool {
	p, err := o.project(ctx, o.core.Pool, projectID)
	if err != nil {
		return false
	}
	return len(o.Repos(ctx, p)) > 0
}

// ConversationOf is the conversation an employee's messages and cards belong to.
func (o *Orchestrator) ConversationOf(ctx context.Context, tx *core.Tx, e core.Employee) (string, error) {
	return o.conversationOf(ctx, tx, e)
}
