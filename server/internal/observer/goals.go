package observer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// What starts a goal check (at_observer_checks.trigger).
const (
	triggerDaily     = "daily"
	triggerMilestone = "milestone"
)

// candidate is a project whose goal check is on and has something to compare.
type candidate struct {
	ID, UserID  string
	Timezone    string
	Since       time.Time  // when it could first compare (observer_since), its first task there too
	MilestoneAt *time.Time // when its latest milestone was completed
}

// candidates are the projects to check against their goal, or projectID alone when it is one.
func (e *Engine) candidates(ctx context.Context, projectID string) ([]candidate, error) {
	var list []candidate
	return list, store.Raw(ctx, e.core.Pool, `SELECT p.id, p.user_id, COALESCE(n.dnd->>'timezone', '') AS timezone,
			GREATEST(p.observer_since, (SELECT min(t.created_at) FROM at_threads t WHERE t.project_id = p.id)) AS since,
			(SELECT max(m.done_at) FROM at_milestones m WHERE m.project_id = p.id AND m.status = 'done') AS milestone_at
		FROM at_projects p JOIN at_users u ON u.id = p.user_id AND u.active
		LEFT JOIN at_user_notification_prefs n ON n.user_id = p.user_id
		WHERE p.observer AND NOT p.archived AND p.kind <> 'session' AND btrim(p.goal) <> '' AND ($1 = '' OR p.id = $1)
			AND EXISTS (SELECT 1 FROM at_threads t WHERE t.project_id = p.id) ORDER BY p.created_at`, projectID).Scan(&list).Error
}

// CheckGoals ends the checks that should not go on and starts the due ones. A project that fails
// is logged and tried again at the next round.
func (e *Engine) CheckGoals(ctx context.Context) (string, error) {
	if err := e.stopStale(ctx); err != nil {
		return "", err
	}
	list, err := e.candidates(ctx, "")
	if err != nil {
		return "", err
	}
	counts := map[string]int{}
	for _, c := range list {
		did, err := e.checkProject(ctx, c)
		if err != nil {
			e.log.Warn("observer goal check", "project_id", c.ID, "err", err)
			continue
		}
		counts[did]++
	}
	var parts []string
	for _, s := range []struct{ status, label string }{{core.CheckRunning, "开始"}, {core.CheckSkipped, "没变化跳过"}, {core.CheckFailed, "没能开始"}} {
		if n := counts[s.status]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d 个", s.label, n))
		}
	}
	return strings.Join(parts, "，"), nil
}

// stopStale ends the observer's runs whose project was archived or switched the observer off, and
// those their timeout did not end (a lost job).
func (e *Engine) stopStale(ctx context.Context) error {
	var runs []struct{ ID, UserID string }
	err := store.Raw(ctx, e.core.Pool, `SELECT r.id, r.user_id FROM at_agent_runs r JOIN at_projects p ON p.id = r.project_id
		WHERE r.parent_kind = 'observer' AND r.status = ANY($1) AND (p.archived OR NOT p.observer OR r.timeout_at < $2)`,
		store.TextArray(core.RunOpen), e.Now().Add(-time.Duration(e.Limits.CheckTimeout)*time.Minute)).Scan(&runs).Error
	if err != nil {
		return err
	}
	for _, r := range runs {
		if err := e.core.InTx(ctx, func(tx *core.Tx) error {
			return e.runs.CancelObserver(ctx, tx, r.UserID, r.ID, "检查已停止")
		}); err != nil {
			return err
		}
	}
	return nil
}

// checkProject starts, skips or fails the project's check when one is due; the status it left the
// check in ("" when none is due or the user has enough going).
func (e *Engine) checkProject(ctx context.Context, c candidate) (string, error) {
	last, err := core.LatestCheck(ctx, e.core.Pool, c.ID, core.CheckRunning, core.CheckCompleted, core.CheckSkipped, core.CheckFailed)
	if err != nil {
		return "", err
	}
	check, at, err := e.next(ctx, c, last)
	if err != nil || at.IsZero() || at.After(e.Now()) {
		return "", err
	}
	p, err := e.orch.Project(ctx, c.ID)
	if err != nil {
		return "", err
	}
	text, err := material(ctx, e.core.Pool, p)
	if err != nil {
		return "", err
	}
	check.InputsHash = hashOf(text)
	prev, err := core.LatestCheck(ctx, e.core.Pool, c.ID, core.CheckCompleted)
	if err != nil {
		return "", err
	}
	if prev != nil && prev.InputsHash == check.InputsHash {
		return core.CheckSkipped, e.end(ctx, check, core.CheckSkipped, "")
	}
	if free, err := e.mayStart(ctx, c.UserID); err != nil || !free {
		return "", err
	}
	findings, err := goalFindings(ctx, e.core.Pool, c.ID)
	if err != nil {
		return "", err
	}
	err = e.start(ctx, p, check, text+lastItems(prev)+known(findings))
	var none *orchestrator.NoNodeError
	if errors.As(err, &none) || errors.Is(err, orchestrator.ErrNoNode) {
		return core.CheckFailed, e.end(ctx, check, core.CheckFailed, "没有可用的节点或额度，稍后再试")
	}
	return core.CheckRunning, err
}

// NextTry is when the project's latest check, which failed, is made again: past when it only waits its
// turn, nil when it did not fail or none comes after it (switched off, archived).
func (e *Engine) NextTry(ctx context.Context, projectID string, last *core.ObserverCheck) (*time.Time, error) {
	if last == nil || last.Status != core.CheckFailed {
		return nil, nil
	}
	list, err := e.candidates(ctx, projectID)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	_, at, err := e.next(ctx, list[0], last)
	return &at, err
}

// next is the project's next check after last and when it is due.
func (e *Engine) next(ctx context.Context, c candidate, last *core.ObserverCheck) (core.ObserverCheck, time.Time, error) {
	tried := 0
	if last != nil && last.Status == core.CheckFailed {
		err := store.QueryRow(ctx, e.core.Pool, `SELECT count(*) FROM at_agent_runs WHERE parent_kind = 'observer' AND parent_id = $1`, last.ID).Scan(&tried)
		if err != nil {
			return core.ObserverCheck{}, time.Time{}, err
		}
	}
	check, at := e.schedule(c, last, tried)
	return check, at, nil
}

// schedule is the rule of next: one check for each morning and each completed milestone after Since,
// so that a new project or one just switched on waits for the next morning. A failed one
// is tried again, as the same check, after ChecksRetry while it has sessions left (tried: those it
// used). The time is zero while last is running.
func (e *Engine) schedule(c candidate, last *core.ObserverCheck, tried int) (core.ObserverCheck, time.Time) {
	now := e.Now()
	morning := e.morning(c.Timezone, now)
	fresh := core.ObserverCheck{ID: core.NewID("oc"), ProjectID: c.ID, Trigger: triggerDaily, CreatedAt: now}
	tomorrow := morning.AddDate(0, 0, 1)
	since := morning
	if c.Since.After(morning) {
		since = tomorrow
	}
	if m := c.MilestoneAt; m != nil && m.After(morning) && m.After(c.Since) {
		since, fresh.Trigger = *c.MilestoneAt, triggerMilestone
	}
	if last == nil {
		return fresh, since
	}
	if last.Status == core.CheckRunning {
		return core.ObserverCheck{}, time.Time{}
	}
	if last.CreatedAt.Before(since) {
		return fresh, since
	}
	if last.Status == core.CheckFailed && last.FinishedAt != nil && tried < e.Limits.ChecksTries {
		if at := last.FinishedAt.Add(e.Limits.ChecksRetry); at.Before(tomorrow) {
			return *last, at
		}
	}
	fresh.Trigger = triggerDaily
	return fresh, tomorrow
}

// defaultZone is the time zone of a user who never saved notification settings (notify.DefaultPrefs).
const defaultZone = "Asia/Shanghai"

// morning is the latest CheckHour o'clock in the user's time zone.
func (e *Engine) morning(zone string, now time.Time) time.Time {
	loc, err := time.LoadLocation(zone)
	if err != nil || zone == "" {
		if loc, err = time.LoadLocation(defaultZone); err != nil {
			loc = time.UTC
		}
	}
	t := now.In(loc)
	at := time.Date(t.Year(), t.Month(), t.Day(), e.Limits.CheckHour, 0, 0, 0, loc)
	if at.After(now) {
		at = at.AddDate(0, 0, -1)
	}
	return at
}

// mayStart: the user has less than ChecksPerUser checks going.
func (e *Engine) mayStart(ctx context.Context, userID string) (bool, error) {
	var going int
	err := store.QueryRow(ctx, e.core.Pool, `SELECT count(*) FROM at_agent_runs WHERE user_id = $1 AND parent_kind = 'observer' AND status = ANY($2)`,
		userID, store.TextArray(core.RunOpen)).Scan(&going)
	return going < e.Limits.ChecksPerUser, err
}

// start stores the check as running and opens its session, in one transaction: with no node for it
// (*orchestrator.NoNodeError) nothing is left behind.
func (e *Engine) start(ctx context.Context, p store.Project, check core.ObserverCheck, text string) error {
	spec, err := e.orch.ObserverSpec(ctx, e.core.Pool, p, prompt)
	if err != nil {
		return err
	}
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		if err := core.LockProject(ctx, tx, p.ID); err != nil {
			return err
		}
		check.Status, check.Error, check.FinishedAt = core.CheckRunning, "", nil
		if err := core.SaveCheck(ctx, tx, &check); err != nil {
			return err
		}
		if _, err := e.runs.Observe(ctx, tx, core.NewAgentRun{ProjectID: p.ID, UserID: p.UserID, ParentID: check.ID, DefKind: core.RunDefRole,
			DefName: core.ObserverHandle, Spec: spec, Title: "对照目标", Instruction: text, ReadOnly: true, OutputSchema: resultSchema,
			TimeoutMin: e.Limits.CheckTimeout}); err != nil {
			return err
		}
		return tx.EmitObserver(ctx, p.ID)
	})
}

// end stores a check that made no session.
func (e *Engine) end(ctx context.Context, check core.ObserverCheck, status, why string) error {
	now := e.Now()
	check.Status, check.Error, check.FinishedAt = status, why, &now
	return e.core.InTx(ctx, func(tx *core.Tx) error {
		if err := core.SaveCheck(ctx, tx, &check); err != nil {
			return err
		}
		return tx.EmitObserver(ctx, check.ProjectID)
	})
}

// lastItems are the points of the last check, so that this one keeps their names.
func lastItems(prev *core.ObserverCheck) string {
	if prev == nil || len(prev.Items) == 0 {
		return ""
	}
	titles := make([]string, len(prev.Items))
	for i, it := range prev.Items {
		titles[i] = "- " + it.Title
	}
	return "\n\n# 上次的要点\n" + strings.Join(titles, "\n")
}
