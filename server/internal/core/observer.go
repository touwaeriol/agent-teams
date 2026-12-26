package core

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// The observer (docs/v2/redesign.md §4): checks a project against its goal and raises findings. It
// only looks and tells; the coordinator arranges.

// Finding statuses.
const (
	FindingOpen     = "open"
	FindingHanded   = "handed"   // the user gave it to the coordinator
	FindingIgnored  = "ignored"  // the user does not want to hear about it: this time (rule) or ever (goal)
	FindingResolved = "resolved" // the problem went away by itself
)

// Finding sources and severities.
const (
	FindingFromRule = "rule"
	FindingFromGoal = "goal"
	FindingNormal   = "normal"
	FindingSerious  = "serious" // notified at once (at most 3 a day and project)
)

// Finding is a row of at_observer_findings.
type Finding struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"-"`
	ThreadNo  *int      `json:"thread_no" gorm:"->"`
	Source    string    `json:"source" enum:"rule,goal" doc:"rule = a rule of the platform; goal = the check against the project goal"`
	Severity  string    `json:"severity" enum:"normal,serious"`
	Title     string    `json:"title"`
	Detail    string    `json:"detail"`
	Status    string    `json:"status" enum:"open,handed,ignored,resolved"`
	DedupeKey string    `json:"-"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	Words
}

// TableName maps Finding to at_observer_findings.
func (Finding) TableName() string { return "at_observer_findings" }

// NewFinding is what RaiseFinding stores; DedupeKey names the problem in the project. Title and
// Detail are the model's, Words a rule's.
type NewFinding struct {
	ProjectID string
	ThreadID  *string
	Source    string
	Severity  string
	DedupeKey string
	Title     string
	Detail    string
	Words     Words
}

// RaiseFinding records a problem once: raised reports a new one, or a resolved one that is back. One
// the user handed over or ignored stays as it is.
func RaiseFinding(ctx context.Context, tx *Tx, n NewFinding) (id string, raised bool, err error) {
	if err := LockProject(ctx, tx, n.ProjectID); err != nil {
		return "", false, err
	}
	var ids []string
	n.Title, n.Detail = n.Words.or(n.Title, n.Detail)
	err = store.Raw(ctx, tx, `INSERT INTO at_observer_findings (id, project_id, thread_id, source, severity, dedupe_key, title, detail, data)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb)
		ON CONFLICT (project_id, dedupe_key) DO UPDATE SET status = 'open', severity = EXCLUDED.severity, title = EXCLUDED.title,
			detail = EXCLUDED.detail, data = EXCLUDED.data, created_at = now(), updated_at = now()
		WHERE at_observer_findings.status = 'resolved' RETURNING id`, NewID("of"), n.ProjectID, n.ThreadID, n.Source,
		orDefault(n.Severity, FindingNormal), n.DedupeKey, n.Title, n.Detail, jsonb(n.Words)).Scan(&ids).Error
	if err != nil || len(ids) == 0 {
		return "", false, err
	}
	return ids[0], true, nil
}

// ResolveFindings ends the source's findings of a project whose problem is gone: the open and handed
// over ones not named in still (dedupe keys). Ignoring a rule's finding is for this one time, so it ends
// too and is raised when it happens again; an ignored one of the goal check stays, never raised again.
func ResolveFindings(ctx context.Context, tx *Tx, projectID, source string, still []string) (int64, error) {
	ends := []string{FindingOpen, FindingHanded}
	if source == FindingFromRule {
		ends = append(ends, FindingIgnored)
	}
	res := tx.Gorm(ctx).Model(&Finding{}).Where("project_id = ? AND source = ? AND status IN ?", projectID, source, ends).Where("NOT (dedupe_key = ANY(?))", store.TextArray(orEmpty(still))).
		Updates(map[string]any{"status": FindingResolved, "updated_at": gorm.Expr("now()")})
	return res.RowsAffected, res.Error
}

// Findings lists a project's findings with these statuses, the serious ones first, then newest first.
func Findings(ctx context.Context, q DB, projectID string, statuses []string, limit int) ([]Finding, error) {
	return find[Finding](q.Gorm(ctx).Table("at_observer_findings f").Select("f.*, "+wordsOf+", t.no AS thread_no").
		Joins("LEFT JOIN at_threads t ON t.id = f.thread_id").Where("f.project_id = ? AND f.status IN ?", projectID, statuses).
		Order("f.severity = 'serious' DESC, f.created_at DESC, f.id DESC").Limit(limit))
}

// MoveFinding changes a finding's status when it is in one of from; ErrConflict when it is not,
// ErrNotFound when the project has no such finding.
func MoveFinding(ctx context.Context, tx *Tx, projectID, id string, from []string, to string) (Finding, error) {
	if err := LockProject(ctx, tx, projectID); err != nil { // before the finding, as RaiseFinding does
		return Finding{}, err
	}
	f, err := take[Finding](tx.Gorm(ctx).Table("at_observer_findings f").Select("f.*, "+wordsOf+", t.no AS thread_no").
		Joins("LEFT JOIN at_threads t ON t.id = f.thread_id").Where("f.project_id = ? AND f.id = ?", projectID, id))
	if err != nil {
		return f, err
	}
	res := tx.Gorm(ctx).Model(&Finding{}).Where("id = ? AND status IN ?", id, from).
		Updates(map[string]any{"status": to, "updated_at": gorm.Expr("now()")})
	if res.Error == nil && res.RowsAffected == 0 {
		return f, ErrConflict
	}
	f.Status = to
	return f, res.Error
}

// Check statuses.
const (
	CheckRunning   = "running"
	CheckCompleted = "completed"
	CheckSkipped   = "skipped" // nothing changed since the last completed one
	CheckFailed    = "failed"
)

// GoalItem is one point of the goal and who works on it.
type GoalItem struct {
	Title   string `json:"title"`
	Threads []int  `json:"threads" doc:"Numbers of the threads that cover it"`
	Status  string `json:"status" enum:"done,active,waiting,review,todo,missing" doc:"missing = no thread covers it"`
}

// ObserverCheck is a row of at_observer_checks: one check of the project against its goal.
type ObserverCheck struct {
	ID         string     `json:"id"`
	ProjectID  string     `json:"-"`
	Trigger    string     `json:"trigger" enum:"daily,milestone"`
	Status     string     `json:"status" enum:"running,completed,skipped,failed"`
	InputsHash string     `json:"-"`
	Items      []GoalItem `json:"items" gorm:"serializer:jsonb"`
	Summary    string     `json:"summary"`
	Error      string     `json:"error"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at"`
	NextTryAt  *time.Time `json:"next_try_at,omitempty" gorm:"-" doc:"latest only: when the project is checked again after this failed check, about; past = as soon as it is its turn. Absent when it did not fail or no check comes (observer off)"`
}

// TableName maps ObserverCheck to at_observer_checks.
func (ObserverCheck) TableName() string { return "at_observer_checks" }

// LatestCheck is the project's newest check with one of these statuses (nil: none).
func LatestCheck(ctx context.Context, q DB, projectID string, statuses ...string) (*ObserverCheck, error) {
	c, err := take[ObserverCheck](q.Gorm(ctx).Where("project_id = ? AND status IN ?", projectID, statuses).Order("created_at DESC, id DESC"))
	if err == ErrNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c.Items = orEmpty(c.Items)
	return &c, nil
}

// SaveCheck stores a check, new or changed.
func SaveCheck(ctx context.Context, tx *Tx, c *ObserverCheck) error {
	c.Items = orEmpty(c.Items)
	return tx.Gorm(ctx).Save(c).Error
}

// LockCheck loads a check FOR UPDATE.
func LockCheck(ctx context.Context, tx *Tx, id string) (ObserverCheck, error) {
	return take[ObserverCheck](tx.Gorm(ctx).Clauses(ForUpdate).Where("id = ?", id))
}

// EmitObserver tells the project's pages to refetch the observer's findings and check.
func (tx *Tx) EmitObserver(ctx context.Context, projectID string) error {
	_, err := tx.Emit(ctx, projectID, nil, EvObserver, "", map[string]any{"project_id": projectID})
	return err
}
