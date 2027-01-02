// Package delivery is the path from a member's commits to the base branch
// (architecture.md §8): push jobs on the node, the per-thread merge queue on
// GitHub with trial branches, CI from the Checks API (polling; degrades to
// "off" when the App lacks checks:read), pull requests, acceptance and
// automatic merge, cleanup of worktrees and branches, deliverables and the
// narrowed GitHub credentials handed to nodes (cred.request).
package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"strings"
	"sync"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/fanout"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/jobs"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Errors for tools and REST.
var (
	ErrNoRepo          = ghops.ErrNoRepo
	ErrPRExists        = msg.Err("这个任务已经开过 PR 了")
	ErrNothingToPR     = msg.Err("任务还没有把改动合并进任何仓库的任务分支")
	ErrStandaloneNoPR  = msg.Err("改动所在的是独立 Git 仓库，没有 PR：改动已经在任务分支上，直接调用 finish(summary) 结束任务")
	ErrBaseNeedsRepo   = msg.Err("项目有多个仓库要开 PR，指定 base 时请同时写 repo")
	ErrBaseUnknown     = errors.New("不知道这个仓库的起点分支：项目设置里还没记录，GitHub 暂时也查不到默认分支，稍后再试或在项目设置里填上")
	ErrMergeInProgress = msg.Err("合并队列里还有正在合并的条目，等它们处理完再开 PR")
	ErrPlanOpen        = msg.Err("还有步骤没有完成")
	ErrNoPR            = msg.Err("这个任务还没有 PR")
	ErrNotInReview     = msg.Err("这个任务现在不在等待验收（PR 可能已经合并或关闭，或者任务已经回到进行中），请刷新后再看")
	ErrNotPushed       = errors.New("这个仓库没有可合并的改动")
	ErrBadURL          = msg.Err("交付物链接必须是 http:// 或 https:// 开头的网址")
	ErrPRKind          = msg.Err("PR 由平台在任务上自动跟踪，不是交付物，不能用 kind=pr 发布")
)

// mergeChannel relays merge queue hints between replicas.
const mergeChannel = "merge:all"

// Engine is the delivery engine.
type Engine struct {
	core *core.Store
	orch *orchestrator.Orchestrator
	gh   *ghops.GitHub
	gw   *nodegw.Gateway
	hub  *fanout.Hub
	log  *slog.Logger

	// PollInterval is how often open pull requests are looked at.
	PollInterval time.Duration
	// PushTimeout bounds waiting on a node's git.push job when no git.result arrives (DefaultPushTimeout).
	PushTimeout time.Duration
	// Now overrides the clock in tests (nil = time.Now).
	Now func() time.Time
	// AcceptTimeout bounds a background merge after accept (delivered as pr or auto).
	AcceptTimeout time.Duration
	// ChecksTimeout bounds reading a thread's checks for the page (PRChecks).
	ChecksTimeout time.Duration
	// ChecksTTL is how long a thread's checks are answered from memory (PRChecks).
	ChecksTTL time.Duration
	checks    checksCache
	// FinishEscalate is how long a lead may stay idle after the "可以收尾" reminder before the
	// coordinator is told (DefaultFinishEscalate).
	FinishEscalate time.Duration
	// LeadWaitMax bounds how long a wait for the checks holds the reminder and the report (DefaultLeadWaitMax).
	LeadWaitMax time.Duration
	// StallGrace is how long a lead may stay stopped with the plan open and nothing to wake it
	// before it is reminded, and again before the coordinator is told (DefaultStallGrace).
	StallGrace time.Duration
	jobs       *jobs.Registry // UseJobs
	// accepting holds the threads Accept is merging in the background (delivered as pr or auto).
	accepting sync.Map

	// PushDone runs inside the transaction that recorded a push job's git.result.
	PushDone func(ctx context.Context, tx *core.Tx, meta map[string]any, r *protocol.GitResult) error
	// RunBlocker says why the thread's sub-agent runs hold its end ("" when none does; agentrun).
	RunBlocker func(ctx context.Context, q core.DB, t core.Thread) (string, error)
}

// New builds the engine.
func New(cs *core.Store, orch *orchestrator.Orchestrator, gh *ghops.GitHub, gw *nodegw.Gateway,
	hub *fanout.Hub, log *slog.Logger) *Engine {
	return &Engine{core: cs, orch: orch, gh: gh, gw: gw, hub: hub, log: log,
		PollInterval: 15 * time.Second, PushTimeout: DefaultPushTimeout,
		AcceptTimeout: defaultAcceptTimeout, ChecksTimeout: defaultChecksTimeout, ChecksTTL: defaultChecksTTL, FinishEscalate: DefaultFinishEscalate, StallGrace: DefaultStallGrace,
		PushDone: func(context.Context, *core.Tx, map[string]any, *protocol.GitResult) error { return nil }}
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// reposOf resolves a project's repositories.
func (e *Engine) reposOf(ctx context.Context, projectID string) (store.Project, []ghops.Repo, error) {
	return e.reposIn(ctx, e.core.Pool, projectID)
}

// reposIn is reposOf read on q (orchestrator.ProjectIn).
func (e *Engine) reposIn(ctx context.Context, q core.DB, projectID string) (store.Project, []ghops.Repo, error) {
	p, err := e.orch.ProjectIn(ctx, q, projectID)
	if err != nil {
		return p, nil, err
	}
	repos, err := e.gh.In(q).ReposOf(ctx, p)
	return p, repos, err
}

// repoIn resolves one repository of a project by name.
func (e *Engine) repoIn(ctx context.Context, projectID, slug string) (ghops.Repo, error) {
	_, repos, err := e.reposOf(ctx, projectID)
	if err != nil {
		return ghops.Repo{}, err
	}
	if r, ok := ghops.Find(repos, slug); ok {
		return r, nil
	}
	return ghops.Repo{}, fmt.Errorf("%w：%s", orchestrator.ErrUnknownRepo, slug)
}

// Push queues one git.push per project repository: the member's checkout of that repository to
// thread/<no>/<name> (§8.1). The daemon skips a repository without commits beyond the thread
// branch and the base (unchanged). meta says what to do with the results; it returns the push group.
func (e *Engine) Push(ctx context.Context, tx *core.Tx, emp core.Employee, t core.Thread, meta map[string]any) (string, error) {
	p, repos, err := e.reposIn(ctx, tx, emp.ProjectID)
	if err != nil {
		return "", err
	}
	if emp.NodeID == nil {
		return "", orchestrator.ErrNoNode
	}
	group := core.NewID("pg")
	for _, r := range repos {
		if err := e.pushRepo(ctx, tx, p, emp, t, r, len(repos), withGroup(meta, emp, group, r.Slug)); err != nil {
			return "", err
		}
	}
	return group, nil
}

func withGroup(meta map[string]any, emp core.Employee, group, repo string) map[string]any {
	m := maps.Clone(meta)
	m["purpose"], m[orchestrator.SubjectKey(emp)], m["push_group"], m["repo"], m["node_id"] = "push", emp.ID, group, repo, *emp.NodeID
	return m
}

func (e *Engine) pushRepo(ctx context.Context, tx *core.Tx, p store.Project, emp core.Employee, t core.Thread, r ghops.Repo,
	nRepos int, meta map[string]any) error {
	paths := orchestrator.PathsOf(emp, &t)
	cwd := e.orch.CheckoutCwd(ctx, tx, emp, t, r.Slug, nRepos)
	body := protocol.GitPush{JobID: protocol.JobID(core.NewID("g")), ProjectID: p.ID, Repo: protocol.Repo(r.NodeRepo()), RemoteURL: e.gh.NodeRemote(r),
		Cwd: protocol.RelPath(cwd), Refspec: "HEAD:refs/heads/" + paths.Branch, Employee: orchestrator.PushOwner(emp), ThreadNo: t.No,
		UnchangedAgainst: e.unchangedRefs(ctx, tx, t, r)}
	if emp.IsRun() { // a run's branch is all it leaves: what it did not commit goes too
		body.CommitDirty = new(true)
	}
	_, err := e.gw.Enqueue(ctx, tx, *emp.NodeID, nodegw.Command{Type: protocol.TypeGitPush, Body: body, Meta: meta})
	return err
}

// unchangedRefs are the branches whose commits do not count as the member's work in a repository.
func (e *Engine) unchangedRefs(ctx context.Context, q core.DB, t core.Thread, r ghops.Repo) []string {
	refs := []string{t.Branch}
	if base := e.orch.BaseFor(ctx, q, t, r); base != "" && base != t.Branch {
		refs = append(refs, base)
	}
	return refs
}

// PushOutcome is one repository's result in a push group.
type PushOutcome struct {
	Repo      string
	Done      bool // the job reported back
	OK        bool
	Unchanged bool // no commits to deliver in this repository
	SHA       string
	Autosaved int // uncommitted files the node committed before pushing (commit_dirty)
	Result    protocol.GitResult
}

// PushGroup reads the results of a push group so far (one per repository, in repository order).
func PushGroup(ctx context.Context, q core.DB, nodeID, group string) ([]PushOutcome, error) {
	rows, err := store.Query(ctx, q, `SELECT meta->>'repo', status, result FROM at_node_commands
		WHERE node_id = $1 AND type = $2 AND meta->>'push_group' = $3 ORDER BY seq`, nodeID, protocol.TypeGitPush, group)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushOutcome
	for rows.Next() {
		var o PushOutcome
		var status string
		var raw []byte
		if err := rows.Scan(&o.Repo, &status, &raw); err != nil {
			return nil, err
		}
		out = append(out, outcomeOf(o, status, raw))
	}
	return out, rows.Err()
}

func outcomeOf(o PushOutcome, status string, raw []byte) PushOutcome {
	o.Done = status == "done" || status == "failed"
	if !o.Done || json.Unmarshal(raw, &o.Result) != nil {
		return o
	}
	o.OK = o.Result.Ok
	o.Unchanged = o.Result.Unchanged != nil && *o.Result.Unchanged
	if o.Result.HeadSHA != nil {
		o.SHA = *o.Result.HeadSHA
	}
	if o.Result.Autosaved != nil {
		o.Autosaved = *o.Result.Autosaved
	}
	return o
}

// JobResult records git.result and continues what the job was for.
func (e *Engine) JobResult(ctx context.Context, node store.Node, r *protocol.GitResult) error {
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		typ, meta, err := jobOf(ctx, tx, node.ID, string(r.JobID))
		if err != nil {
			return ignoreMissing(err)
		}
		if err := nodegw.FinishCommand(ctx, tx, node.ID, typ+":"+string(r.JobID), r.Ok, r); err != nil {
			return err
		}
		return e.continueJob(ctx, tx, node, typ, meta, r)
	})
}

func jobOf(ctx context.Context, q core.DB, nodeID, jobID string) (string, map[string]any, error) {
	var typ string
	var meta map[string]any
	err := store.QueryRow(ctx, q, `SELECT type, meta FROM at_node_commands WHERE node_id = $1 AND type LIKE 'git.%'
		AND body->>'job_id' = $2`, nodeID, jobID).Scan(&typ, &meta)
	return typ, meta, core.MapErr(err)
}

func (e *Engine) continueJob(ctx context.Context, tx *core.Tx, node store.Node, typ string, meta map[string]any, r *protocol.GitResult) error {
	switch typ {
	case protocol.TypeGitPush:
		return e.PushDone(ctx, tx, meta, r)
	case protocol.TypeGitPrepare:
		return e.prepared(ctx, tx, node, meta, r)
	case protocol.TypeGitCleanup:
		return e.cleaned(ctx, tx, node, meta, r)
	}
	return nil
}

// prepared reports a failed worktree preparation (a run: to the run engine; an employee: in its
// conversation).
func (e *Engine) prepared(ctx context.Context, tx *core.Tx, node store.Node, meta map[string]any, r *protocol.GitResult) error {
	if r.Ok {
		return nil
	}
	if run := str(meta["run_id"]); run != "" {
		return e.orch.RunPrepareFailed(ctx, tx, run, node.ID, func(name string) msg.Text { return prepareError(name, meta, r) })
	}
	emp, err := core.EmployeeByID(ctx, tx, str(meta["employee_id"]))
	if err != nil {
		return ignoreMissing(err)
	}
	return e.orch.PostError(ctx, tx, emp, prepareError(emp.Name, meta, r))
}

// prepareError explains a failed worktree preparation. A start branch that does not exist is
// the user's to fix (project settings), so it says how instead of showing git's output; a run's
// is the lead's (spawn_agent base).
func prepareError(name string, meta map[string]any, r *protocol.GitResult) msg.Text {
	if code(r) != "base_missing" {
		return msg.T("准备 {name} 的工作目录失败（{code}）：{detail}", "name", name, "code", code(r), "detail", tail(r))
	}
	repo, base := str(meta["repo"]), str(meta["base"])
	if r.Error != nil && strings.Contains(*r.Error, "remote repository is empty") {
		return emptyRepoError(name, repo, str(meta["run_id"]) != "")
	}
	if base == "" {
		return msg.T("准备 {name} 的工作目录失败：仓库 {repo} 没有配置起点分支，任务不知道从哪个分支开始。"+
			"请到项目设置的仓库里填上起点分支（例如 develop），然后发条消息重试（已暂停可点继续）。", "name", name, "repo", repo)
	}
	if str(meta["run_id"]) != "" {
		return msg.T("准备 {name} 的工作目录失败：起点 {base} 在仓库 {repo} 的远端找不到（分支可能被删除或改名了，或者提交还没推送）。"+
			"请组长先推送它，或者换一个 base，再重新 spawn_agent。", "name", name, "base", base, "repo", repo)
	}
	return msg.T("准备 {name} 的工作目录失败：起点分支 {base} 在仓库 {repo} 里不存在（可能被删除或改名了）。"+
		"请到项目设置的仓库里把起点分支改成一个存在的分支，然后发条消息重试（已暂停可点继续）；如果这个任务专门指定了其他分支，请关闭后重新开任务。",
		"name", name, "base", base, "repo", repo)
}

// emptyRepoError: no start branch can exist until someone pushes one.
func emptyRepoError(name, repo string, run bool) msg.Text {
	if run {
		return msg.T("准备 {name} 的工作目录失败：仓库 {repo} 的远端还是空的（没有任何分支）。"+
			"请组长先推送一个分支，再重新 spawn_agent。", "name", name, "repo", repo)
	}
	return msg.T("准备 {name} 的工作目录失败：仓库 {repo} 的远端还是空的（没有任何分支）。"+
		"请先向仓库推送一个初始分支，并在项目设置的仓库里核对起点分支，然后发条消息重试（已暂停可点继续）。", "name", name, "repo", repo)
}

func code(r *protocol.GitResult) string {
	if r.ErrorCode == nil {
		return "error"
	}
	return string(*r.ErrorCode)
}

func tail(r *protocol.GitResult) string {
	switch {
	case r.Error != nil && *r.Error != "":
		return *r.Error
	case r.LogTail != nil:
		return clip(*r.LogTail, 500)
	}
	return ""
}

// PushError explains a failed push job to the member (used by toolsvc).
func PushError(r *protocol.GitResult) string {
	switch code(r) {
	case "workflow_permission":
		return "push refused: the changes touch .github/workflows and the platform token has no workflows permission. Describe the workflow changes in your delivery notes for the user to merge."
	case "rejected_non_ff":
		return "push refused: the remote branch has commits you do not have locally; run git pull --rebase first, then complete."
	case "refspec_not_allowed":
		return "push refused: you may push only to your own member branch."
	case "not_a_repo":
		return "push failed: the working directory has no checkout of this repository (" + tail(r) + ")"
	}
	return "push failed (" + code(r) + "): " + tail(r)
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func ignoreMissing(err error) error {
	if errors.Is(err, core.ErrNotFound) {
		return nil
	}
	return err
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// Publish registers a deliverable (publish_deliverable, REST).
func (e *Engine) Publish(ctx context.Context, tx *core.Tx, projectID string, threadID *string, kind, title, url, by string,
	detail map[string]any) (core.Deliverable, error) {
	if IsPRKind(kind) {
		return core.Deliverable{}, ErrPRKind
	}
	if !WebURL(url) {
		return core.Deliverable{}, ErrBadURL
	}
	d, err := core.InsertDeliverable(ctx, tx, core.NewDeliverable{ProjectID: projectID, ThreadID: threadID,
		Kind: strings.TrimSpace(kind), Title: strings.TrimSpace(title), URL: strings.TrimSpace(url), Detail: detail, PublishedBy: by})
	if err != nil {
		return d, err
	}
	return d, core.DeliverablePublished(ctx, tx, d)
}

// IsPRKind reports whether a deliverable kind names a pull request: pull requests are tracked on
// the thread (at_thread_repos), never published as deliverables.
func IsPRKind(kind string) bool { return strings.EqualFold(strings.TrimSpace(kind), "pr") }

// WebURL reports whether a deliverable link is an absolute http(s) URL; anything else
// (javascript:, data:, relative paths) would run or navigate inside the web app when clicked.
func WebURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http"
}

// Kick asks the merge loop to look at the queues now.
func (e *Engine) Kick(ctx context.Context) { e.hub.Publish(ctx, mergeChannel, "1") }
