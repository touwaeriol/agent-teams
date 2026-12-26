// Package observer watches the projects for the user (docs/v2/redesign.md §5): the rule check looks
// at every project without a model, the goal check has a read-only session compare a project with
// its goal. Both only raise findings; the user decides what the coordinator should do about them.
package observer

import (
	"context"
	"log/slog"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/agentrun"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/jobs"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Limits are every threshold of the observer.
type Limits struct {
	Idle        time.Duration // a running task with steps where nothing happened
	NoSteps     time.Duration // a running task without steps
	Waiting     time.Duration // something waits on the user
	Quota       time.Duration // a task paused by a usage limit
	NodeOffline time.Duration // a node with tasks on it is away
	CIFails     int           // the latest commits of a task whose CI failed, in a row
	CIRecent    time.Duration // older CI results do not count

	CheckHour     int           // local hour of the daily goal check
	CheckTimeout  int           // minutes a goal check may run
	ChecksPerUser int           // goal checks of one user at a time
	ChecksRetry   time.Duration // before a failed goal check is tried again
	ChecksTries   int           // sessions one goal check may use up
	SeriousPerDay int           // serious findings of a project pushed in a day
}

// DefaultLimits are the limits in use.
func DefaultLimits() Limits {
	return Limits{Idle: 24 * time.Hour, NoSteps: 2 * time.Hour, Waiting: 24 * time.Hour, Quota: time.Hour, NodeOffline: 30 * time.Minute,
		CIFails: 3, CIRecent: 72 * time.Hour,
		CheckHour: 8, CheckTimeout: 15, ChecksPerUser: 2, ChecksRetry: time.Hour, ChecksTries: 2, SeriousPerDay: 3}
}

// Engine runs both checks.
type Engine struct {
	core *core.Store
	orch *orchestrator.Orchestrator
	runs *agentrun.Engine
	log  *slog.Logger

	Limits Limits
	Now    func() time.Time
}

// New builds the engine and takes the results of the observer's runs.
func New(cs *core.Store, orch *orchestrator.Orchestrator, runs *agentrun.Engine, log *slog.Logger) *Engine {
	e := &Engine{core: cs, orch: orch, runs: runs, log: log, Limits: DefaultLimits(), Now: time.Now}
	runs.Observed = e.observed
	return e
}

// Jobs are the observer's background jobs: two, so that the one that uses a model can be paused alone.
func (e *Engine) Jobs() []jobs.Job {
	return []jobs.Job{
		{Name: "observer-rules", Title: msg.K("观察员：规则检查"), Every: 5 * time.Minute,
			Description: msg.K("找出长时间没推进、没有步骤、等用户太久、CI 反复失败、额度暂停和节点离线的任务，提醒用户；问题消失后自动撤下。不用模型"),
			Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { return e.CheckRules(ctx) }},
		{Name: "observer-goals", Title: msg.K("观察员：对照目标"), Every: 2 * time.Minute,
			Description: msg.K("每天早上和里程碑完成后，起一个只读会话把项目进展和目标对照一遍（会用模型额度）；没有变化就跳过"),
			Run:         func(ctx context.Context, _ jobs.Trigger) (string, error) { return e.CheckGoals(ctx) }},
	}
}

// raise stores a finding; a new one is also news (动态), pushed when serious and the project has
// pushes left today.
func (e *Engine) raise(ctx context.Context, tx *core.Tx, userID string, n core.NewFinding) (bool, error) {
	_, raised, err := core.RaiseFinding(ctx, tx, n)
	if err != nil || !raised {
		return false, err
	}
	var push *time.Time
	if n.Severity == core.FindingSerious {
		if push, err = e.pushAt(ctx, tx, n.ProjectID); err != nil {
			return false, err
		}
	}
	return true, core.AddFeed(ctx, tx, core.NewFeed{UserID: userID, ProjectID: &n.ProjectID, ThreadID: n.ThreadID, Kind: core.FeedObserver,
		Title: n.Title, Detail: n.Detail, URL: core.ProjectPath(n.ProjectID, false, nil) + "/observer", PushAt: push})
}

// pushAt is now while the project had fewer than SeriousPerDay pushes in the last 24 hours, else nil.
func (e *Engine) pushAt(ctx context.Context, tx *core.Tx, projectID string) (*time.Time, error) {
	now := e.Now()
	var pushed int
	err := store.QueryRow(ctx, tx, `SELECT count(*) FROM at_feed WHERE project_id = $1 AND kind = $2 AND push_at IS NOT NULL AND created_at > $3`,
		projectID, core.FeedObserver, now.Add(-24*time.Hour)).Scan(&pushed)
	if err != nil || pushed >= e.Limits.SeriousPerDay {
		return nil, err
	}
	return &now, nil
}
