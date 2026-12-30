// Package engine assembles the orchestration side of the control plane: node
// gateway, orchestrator, scheduler, tools, approvals, status, delivery and the
// event hub. It routes daemon messages to the engines (nodegw.Handler),
// implements the REST layer's lifecycle hooks (platform.Hooks) and runs the
// background loops.
package engine

import (
	"context"
	"log/slog"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/agentrun"
	"github.com/touwaeriol/agent-teams/server/internal/approvals"
	"github.com/touwaeriol/agent-teams/server/internal/auth"
	"github.com/touwaeriol/agent-teams/server/internal/blobstore"
	"github.com/touwaeriol/agent-teams/server/internal/browserhub"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
	"github.com/touwaeriol/agent-teams/server/internal/events"
	"github.com/touwaeriol/agent-teams/server/internal/fanout"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/github"
	"github.com/touwaeriol/agent-teams/server/internal/gitrelay"
	"github.com/touwaeriol/agent-teams/server/internal/jobs"
	"github.com/touwaeriol/agent-teams/server/internal/kv"
	"github.com/touwaeriol/agent-teams/server/internal/memfiles"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/notify"
	"github.com/touwaeriol/agent-teams/server/internal/observer"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/servergit"
	"github.com/touwaeriol/agent-teams/server/internal/sshgw"
	"github.com/touwaeriol/agent-teams/server/internal/status"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/timers"
	"github.com/touwaeriol/agent-teams/server/internal/titles"
	"github.com/touwaeriol/agent-teams/server/internal/toolsvc"
	"github.com/touwaeriol/agent-teams/server/internal/userfs"
)

// Deps are the foundation objects the engines use.
type Deps struct {
	Store   *store.Store
	KV      kv.KV
	GitHub  *github.Client
	Tokens  *github.Tokens
	Box     *auth.SecretBox
	Log     *slog.Logger
	Gateway nodegw.Config
	// Vault opens remote server credentials and the SSH gateway's keys (nil or not Ready: the SSH
	// gateway answers "unavailable").
	Vault *credvault.Vault
	// Relay serves standalone Git repositories (nil: projects cannot use them).
	Relay *gitrelay.Relay
	// SSH tunes the SSH gateway (zero values: the defaults of remote-servers.md §5.7).
	SSH sshgw.Config
	// Blobs is the object store of attachments and shared files (nil: not configured, new
	// uploads answer 503).
	Blobs blobstore.Store
	// AttachmentTTL is how long an attachment is kept after its last use (0 = 24 h).
	AttachmentTTL time.Duration
	// FS provisions the users' shared folders (nil: not configured, sessions get none).
	FS *userfs.Service
	// Browser configures the employees' browsers; BrowserService is their service (nil: the one of
	// Browser.Dir).
	Browser        browserhub.Config
	BrowserService browsers.Service
	// JobsPoll is how often River looks for due jobs (0 = jobs.DefaultFetchPoll).
	JobsPoll time.Duration
}

// Engine holds every orchestration component.
type Engine struct {
	Store   *store.Store
	KV      kv.KV
	Core    *core.Store
	Fan     *fanout.Hub
	Events  *events.Hub
	Gateway *nodegw.Gateway
	Status  *status.Engine
	Orch    *orchestrator.Orchestrator
	// Runs is the sub-agent run lifecycle (spawn_agent and the run sessions' turns).
	Runs      *agentrun.Engine
	Approvals *approvals.Engine
	Delivery  *delivery.Engine
	Tools     *toolsvc.Service
	Timers    *timers.Runner
	// Jobs are the background jobs (the admin console's 后台任务 page).
	Jobs *jobs.Registry
	// Notify sends the system notifications of what waits on the user (#135).
	Notify *notify.Engine
	// Observer watches the projects by rules and against their goals.
	Observer *observer.Engine
	GH       *ghops.GitHub
	SSH      *sshgw.Gateway
	// ServerGit installs and cleans up repository tokens on remote servers (server_git_access).
	ServerGit *servergit.Service
	FS        *userfs.Service
	// Browsers runs the employees' browsers.
	Browsers *browserhub.Hub
	log      *slog.Logger
	// memory keeps auto memory in the shared folders (nil: rows only).
	memory *memfiles.Syncer
}

// New wires the engines together.
func New(d Deps) (*Engine, error) {
	fan := fanout.New(d.KV, d.Log)
	cs := core.New(d.Store.Pool, fan)
	cs.Blobs = blobstore.Or(d.Blobs)
	cs.AttachmentTTL = d.AttachmentTTL
	gw, err := nodegw.New(d.Store, cs, fan, d.Log, d.Gateway)
	if err != nil {
		return nil, err
	}
	cs.Online = gw.Online
	gh := &ghops.GitHub{Client: d.GitHub, Tokens: d.Tokens, Box: d.Box, Store: d.Store, Relay: d.Relay}
	e := &Engine{Store: d.Store, KV: d.KV, Core: cs, Fan: fan, Events: events.New(cs, fan, d.Log), Gateway: gw, GH: gh, log: d.Log}
	vault := d.Vault
	if vault == nil {
		vault, _ = credvault.New()
	}
	e.SSH = sshgw.New(sshgw.Deps{Store: d.Store, Core: cs, Nodes: gw, Fan: fan, Vault: vault, Log: d.Log, Cfg: d.SSH})
	e.Status = status.New(cs, gw.Online, d.Log)
	e.Orch = orchestrator.New(cs, d.Store, gw, e.Status, gh, d.Log)
	e.Orch.Vault = vault
	if d.KV != nil {
		e.Orch.KV = d.KV
	}
	e.Jobs = jobs.New(cs.Pool, d.Log)
	e.Jobs.FetchPoll = d.JobsPoll
	e.Approvals = approvals.New(cs, e.Orch, gw, d.Log)
	e.Delivery = delivery.New(cs, e.Orch, gh, gw, fan, d.Log)
	if e.Tools, err = toolsvc.New(cs, d.Store, e.Orch, e.Delivery, e.Status, gw, d.Log); err != nil {
		return nil, err
	}
	e.Orch.UseJobs(e.Jobs)
	e.Delivery.UseJobs(e.Jobs)
	e.Timers = timers.New(cs, e.Orch, e.Jobs, d.Log)
	e.Notify = notify.New(cs, d.Store, e.Jobs, vault, d.Log)
	e.Notify.Fan = fan
	cs.Waiting = e.Notify.Sync
	e.Tools.Notify = e.Notify
	e.wireRuns()
	e.Observer = observer.New(cs, e.Orch, e.Runs, d.Log)
	e.Orch.Kick = e.Runs.Kick
	e.Tools.Schedules = e.Timers
	e.Orch.ThreadEnded = e.Delivery.ThreadEnded
	e.Orch.Rules = e.Approvals.Rules
	e.Orch.ChatAnswers = e.Tools.NoteChatReply
	e.Orch.SessionTitle = titles.Namer{Store: d.Store, Events: e.Events, Log: d.Log}.FromReply
	e.Tools.Reviews = e.Approvals
	e.ServerGit = &servergit.Service{Store: d.Store, Run: e.SSH, Tokens: e.Delivery, Box: d.Box, Log: d.Log}
	e.Tools.ServerGit = e.ServerGit
	e.UseSharedFolder(d.FS)
	e.wireBrowsers(d, vault)
	gw.SetHandler(&router{e: e})
	if err := e.Jobs.Build(); err != nil { // every River worker is added by now
		return nil, err
	}
	return e, nil
}

// Start runs the background loops until ctx ends (the scheduled ones are River jobs: e.Jobs).
func (e *Engine) Start(ctx context.Context) {
	if e.memory != nil {
		e.memory.Start(ctx)
	}
	go e.Fan.Run(ctx)
	go e.SSH.Run(ctx)
	go e.Browsers.Run(ctx)
	e.registerJobs(ctx)
	if err := e.Jobs.Start(ctx); err != nil {
		e.log.Error("background jobs not started", "err", err)
	}
	go func() {
		e.Orch.CleanEndedThreads(ctx)
		e.Orch.WarmAll(ctx)
		e.Orch.StartAllQueued(ctx)
		e.Runs.Recover(ctx)
	}()
}

// wireRuns builds the sub-agent run engine and hooks it into the engines it serves: a run's push
// results hand it in, a thread's end cancels its runs and the finish check waits for them. The
// tools (e.Tools.Runs) and the REST layer (block 4, e.Runs) take it from here.
func (e *Engine) wireRuns() {
	e.Runs = agentrun.New(e.Core, e.Orch, e.Jobs, e.log)
	e.Runs.Push = e.Delivery.Push
	e.Runs.DropTrials = e.Delivery.DropTrials
	pushDone := e.Delivery.PushDone
	e.Delivery.PushDone = func(ctx context.Context, tx *core.Tx, meta map[string]any, r *protocol.GitResult) error {
		if agentrun.HandsIn(meta) {
			return e.Runs.PushDone(ctx, tx, meta, r)
		}
		return pushDone(ctx, tx, meta, r)
	}
	e.Delivery.RunBlocker = e.Runs.Blocker
	e.Orch.EndRuns = e.Runs.ThreadEnded
	e.Orch.PauseRuns, e.Orch.ResumeRuns = e.Runs.Pause, e.Runs.Resume
	e.Orch.RunOpened = e.Runs.Opened
	e.Orch.RunLost, e.Orch.RunUnprepared = e.Runs.SessionLost, e.Runs.PrepareFailed
	e.Tools.Runs = e.Runs
	e.Timers.WakeRun = e.Runs.Wake
}

// SSHHooks returns the platform.SSHHooks implementation: the remote server API's callbacks into
// the SSH gateway (cut revoked connections on every replica, push ssh.servers_update).
func (e *Engine) SSHHooks() *SSHHooks { return &SSHHooks{e: e} }

// SSHHooks implements platform.SSHHooks with the SSH gateway.
type SSHHooks struct{ e *Engine }

// CertsRevoked implements platform.SSHHooks.
func (h *SSHHooks) CertsRevoked(ctx context.Context, serials []int64) { h.e.SSH.Revoked(ctx, serials) }

// ServersChanged implements platform.SSHHooks.
func (h *SSHHooks) ServersChanged(ctx context.Context, _ string, projectIDs []string) {
	for _, id := range projectIDs {
		if err := h.e.SSH.ServersChanged(ctx, id); err != nil {
			h.e.log.Warn("ssh servers update", "project_id", id, "err", err)
		}
	}
}

// Hooks returns the platform.Hooks implementation.
func (e *Engine) Hooks() *Hooks { return &Hooks{e: e} }

// Logger is the engine's logger, for the HTTP layer's audit rows.
func (e *Engine) Logger() *slog.Logger { return e.log }
