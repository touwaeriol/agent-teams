package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// NewDeliverable is what InsertDeliverable stores.
type NewDeliverable struct {
	ProjectID   string
	ThreadID    *string
	Kind        string
	Title       string
	URL         string
	Detail      map[string]any
	PublishedBy string
}

// InsertDeliverable stores a deliverable and records its feed entry in the same transaction.
func InsertDeliverable(ctx context.Context, tx *Tx, n NewDeliverable) (Deliverable, error) {
	if err := LockProject(ctx, tx, n.ProjectID); err != nil {
		return Deliverable{}, err
	}
	if n.Detail == nil {
		n.Detail = map[string]any{}
	}
	detail, _ := json.Marshal(n.Detail)
	d, err := rawOne[Deliverable](ctx, tx, `INSERT INTO at_deliverables AS d (id, project_id, thread_id, kind, title, url,
		detail, published_by) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING `+deliverableCols,
		NewID("dl"), n.ProjectID, n.ThreadID, n.Kind, n.Title, n.URL, detail, n.PublishedBy)
	if err != nil {
		return d, err
	}
	return d, recordDeliverableFeed(ctx, tx, d, 0)
}

// DeliverableByID loads a deliverable of a user.
func DeliverableByID(ctx context.Context, q DB, userID, id string) (Deliverable, error) {
	return take[Deliverable](deliverables(ctx, q).Joins("JOIN at_projects p ON p.id = d.project_id").
		Where("d.id = ? AND p.user_id = ?", id, userID))
}

// DeliverableFilter narrows Deliverables.
type DeliverableFilter struct {
	Kind     string
	ThreadID string
	Q        string
	Before   string
	Limit    int
	// NoImages leaves out hosted lone images (render "image"): screenshots are not deliverables
	// any more, the ones published before stay stored but are not listed to agents.
	NoImages bool
	// IDs keeps only these deliverables (still within the project); empty means no id filter.
	IDs []string
}

// notImageDeliverable (SQL on alias d) leaves out hosted lone images: screenshots stopped being
// deliverables, the ones published before stay stored but are not counted or listed to agents.
const notImageDeliverable = "NOT COALESCE(d.detail->>'hosted' = 'true' AND d.detail->>'render' = 'image', false)"

// Deliverables pages a project's deliverables newest first (cursor = id of the last item).
func Deliverables(ctx context.Context, q DB, projectID string, f DeliverableFilter) ([]Deliverable, error) {
	g := deliverables(ctx, q).Where("d.project_id = ?", projectID)
	if f.Kind != "" {
		g = g.Where("d.kind = ?", f.Kind)
	}
	if f.ThreadID != "" {
		g = g.Where("d.thread_id = ?", f.ThreadID)
	}
	if f.Q != "" {
		g = g.Where("d.title ILIKE '%' || ? || '%' OR d.detail->>'summary' ILIKE '%' || ? || '%'", f.Q, f.Q)
	}
	if f.Before != "" {
		g = g.Where("d.id < ?", f.Before)
	}
	if f.NoImages {
		g = g.Where(notImageDeliverable)
	}
	if len(f.IDs) > 0 {
		g = g.Where("d.id IN ?", f.IDs)
	}
	return find[Deliverable](g.Order("d.id DESC").Limit(f.Limit))
}

// UpdateDeliverable changes title/detail; publishing a new version records a feed entry.
func UpdateDeliverable(ctx context.Context, tx *Tx, id string, title *string, detail map[string]any) (Deliverable, error) {
	prevVer := 0
	if detail != nil {
		if old, err := take[Deliverable](deliverables(ctx, tx).Where("d.id = ?", id)); err == nil {
			prevVer = deliverableVersion(old.Detail)
		}
	}
	var raw []byte
	if detail != nil {
		raw, _ = json.Marshal(detail)
	}
	d, err := rawOne[Deliverable](ctx, tx, `UPDATE at_deliverables AS d SET title = COALESCE($2, d.title),
		detail = COALESCE($3::jsonb, d.detail), updated_at = now() WHERE d.id = $1 RETURNING `+deliverableCols, id, title, raw)
	if err != nil || detail == nil {
		return d, err
	}
	return d, recordDeliverableFeed(ctx, tx, d, prevVer)
}

func recordDeliverableFeed(ctx context.Context, tx *Tx, d Deliverable, prevVer int) error {
	hosted, _ := d.Detail["hosted"].(bool)
	render, _ := d.Detail["render"].(string)
	if hosted && render == "image" {
		return nil
	}
	ver := deliverableVersion(d.Detail)
	if ver <= prevVer {
		return nil
	}
	var p struct{ UserID, Kind string }
	if err := store.Raw(ctx, tx, `SELECT user_id, kind FROM at_projects WHERE id = $1`, d.ProjectID).Scan(&p).Error; err != nil || p.UserID == "" || p.Kind == store.KindSession {
		return err
	}
	no, err := threadNoOf(ctx, tx, d.ThreadID)
	if err != nil {
		return err
	}
	title := msg.T("发布交付物「{title}」", "title", d.Title)
	if ver > 1 {
		title = msg.T("「{title}」发布了第 {n} 版", "title", d.Title, "n", ver)
	}
	if no != nil {
		title = msg.T("#{no} {what}", "no", *no, "what", title)
	}
	url := fmt.Sprintf("/projects/%s/deliverables/%s", d.ProjectID, d.ID)
	if !hosted && d.Kind != "design" {
		url = fmt.Sprintf("/projects/%s/deliverables", d.ProjectID)
		if no != nil {
			url = ProjectPath(d.ProjectID, false, no)
		}
	}
	return AddFeed(ctx, tx, NewFeed{UserID: p.UserID, ProjectID: &d.ProjectID, ThreadID: d.ThreadID, Kind: FeedDeliverable,
		Words: titled(title), Detail: d.Kind, URL: url, Data: map[string]any{"deliverable_id": d.ID, "version": ver}})
}

func deliverableVersion(detail map[string]any) int {
	switch v := detail["version"].(type) {
	case int:
		if v > 0 {
			return v
		}
	case float64:
		if v >= 1 {
			return int(v)
		}
	case json.Number:
		if n, err := strconv.Atoi(v.String()); err == nil && n > 0 {
			return n
		}
	case string:
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return 1
}

// DeleteDeliverable removes a deliverable.
func DeleteDeliverable(ctx context.Context, tx *Tx, id string) error {
	return Changed(tx.Gorm(ctx).Where("id = ?", id).Delete(&Deliverable{}))
}

// DeliverableView renders a deliverable.
func DeliverableViewOf(ctx context.Context, q DB, d Deliverable) (DeliverableView, error) {
	no, err := threadNoOf(ctx, q, d.ThreadID)
	return DeliverableViewWith(d, no), err
}

// DeliverableViewWith renders a deliverable whose thread number is known.
func DeliverableViewWith(d Deliverable, threadNo *int) DeliverableView {
	return DeliverableView{ID: d.ID, ProjectID: d.ProjectID, ThreadNo: threadNo, Kind: d.Kind, Title: d.Title, URL: d.URL,
		Detail: d.Detail, PublishedBy: d.PublishedBy, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt}
}

// EmitDeliverable emits a deliverable event.
func (tx *Tx) EmitDeliverable(ctx context.Context, d Deliverable) error {
	v, err := DeliverableViewOf(ctx, tx, d)
	if err != nil {
		return err
	}
	_, err = tx.Emit(ctx, d.ProjectID, d.ThreadID, EvDeliverable, d.PublishedBy, map[string]any{"deliverable": v})
	return err
}

// activeMerge selects queue entries still to process.
const activeMerge = "status IN ('queued','merging','ci_running')"

func deliverables(ctx context.Context, q DB) *gorm.DB {
	return q.Gorm(ctx).Table("at_deliverables d").Select("d.*")
}

// MergeQueue lists a thread's queue (activeOnly = queued/merging/ci_running).
func MergeQueue(ctx context.Context, q DB, threadID string, activeOnly bool) ([]MergeEntry, error) {
	g := q.Gorm(ctx).Where("thread_id = ?", threadID)
	if activeOnly {
		g = g.Where(activeMerge)
	}
	return find[MergeEntry](g.Order("position"))
}

// CancelActiveMerges cancels a thread's queued or in-flight merge entries (the thread ended: its
// tasks are cancelled, so the queue must not merge them or open fixes for them later).
func CancelActiveMerges(ctx context.Context, tx *Tx, threadID, reason string) ([]MergeEntry, error) {
	return rawAll[MergeEntry](ctx, tx, `UPDATE at_merge_queue SET status = 'cancelled', error = $2, updated_at = now()
		WHERE thread_id = $1 AND `+activeMerge+` RETURNING `+mergeCols, threadID, reason)
}

// EmitMerge emits a merge event.
func (tx *Tx) EmitMerge(ctx context.Context, t Thread, m MergeEntry) error {
	_, err := tx.Emit(ctx, t.ProjectID, &t.ID, EvMerge, "", map[string]any{"thread_no": t.No, "entry": MergeViewOf(m, t.No)})
	return err
}

// SaveChecks upserts CI checks of a sha for a queue entry (or a PR head when queueID is nil).
func SaveChecks(ctx context.Context, tx *Tx, projectID string, threadID, queueID *string, sha string, checks []CheckView) error {
	for _, c := range checks {
		if queueID == nil {
			if _, err := store.Exec(ctx, tx, `DELETE FROM at_ci_runs WHERE sha = $1 AND check_name = $2 AND queue_id IS NULL`,
				sha, c.Name); err != nil {
				return err
			}
		}
		_, err := store.Exec(ctx, tx, `INSERT INTO at_ci_runs (project_id, thread_id, queue_id, sha, check_name, status, conclusion, url, summary)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
			ON CONFLICT (sha, check_name, queue_id) DO UPDATE SET status = EXCLUDED.status, conclusion = EXCLUDED.conclusion,
			url = EXCLUDED.url, summary = EXCLUDED.summary, updated_at = now()`,
			projectID, threadID, queueID, sha, c.Name, c.Status, c.Conclusion, c.URL, c.Summary)
		if err != nil {
			return err
		}
	}
	return nil
}

// LatestChecks returns the checks of the thread's most recent sha.
func LatestChecks(ctx context.Context, q DB, threadID string) (string, []CheckView, error) {
	latest, err := take[struct{ Sha string }](q.Gorm(ctx).Table("at_ci_runs").Select("sha").Where("thread_id = ?", threadID).
		Order("updated_at DESC"))
	if err == ErrNotFound {
		return "", []CheckView{}, nil
	}
	if err != nil {
		return "", nil, err
	}
	checks, err := find[CheckView](q.Gorm(ctx).Table("at_ci_runs").
		Select("check_name AS name, status, conclusion, url, summary").
		Where("thread_id = ? AND sha = ?", threadID, latest.Sha).Order("check_name"))
	return latest.Sha, checks, err
}

// NextMergeHandle allocates merge_branch's thread-local mg<n> (shared by the rows of one merge).
func NextMergeHandle(ctx context.Context, tx *Tx, threadID string) (string, error) {
	return nextLocalIDIn(ctx, tx, "at_merge_queue", "thread_id", "handle", "mg", threadID)
}
