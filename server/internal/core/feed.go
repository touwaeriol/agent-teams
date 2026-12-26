package core

import (
	"context"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// FeedPushChannel is the fanout channel (under the relayed "user:*" prefix) hinted when a feed row
// with push_at commits, so the notifications job runs at once.
const FeedPushChannel = "user:notify:feed"

var feedClocks sync.Map // *Store → func() time.Time

// SetFeedClock ties AddFeed's timestamps on s to clock (tests with a fake clock).
func SetFeedClock(s *Store, clock func() time.Time) {
	if s != nil && clock != nil {
		feedClocks.Store(s, clock)
	}
}

func feedNow(s *Store) time.Time {
	if s != nil {
		if fn, ok := feedClocks.Load(s); ok {
			return fn.(func() time.Time)()
		}
	}
	return time.Now()
}

// Feed kinds (at_feed.kind).
const (
	FeedThreadOpened  = "thread_opened"
	FeedThreadReview  = "thread_review" // its pull requests wait on the user
	FeedThreadDone    = "thread_done"
	FeedThreadFailed  = "thread_failed"
	FeedStepDone      = "step_done"
	FeedPROpened      = "pr_opened"
	FeedPRMerged      = "pr_merged"
	FeedDeliverable   = "deliverable"
	FeedMilestoneDone = "milestone_done"
	FeedObserver      = "observer_finding"
	FeedDigest        = "digest"
)

// FeedKind is where a kind of feed entry shows besides the project's changes.
type FeedKind struct {
	Inbox bool // listed in the inbox's 动态
	Push  bool // a system notification of its own (the rest waits for the daily digest)
}

// FeedKinds is every kind; one not listed is refused.
var FeedKinds = map[string]FeedKind{
	FeedThreadOpened:  {},
	FeedThreadReview:  {},
	FeedThreadDone:    {Inbox: true},
	FeedThreadFailed:  {Inbox: true},
	FeedStepDone:      {},
	FeedPROpened:      {},
	FeedPRMerged:      {},
	FeedDeliverable:   {},
	FeedMilestoneDone: {Inbox: true, Push: true},
	FeedObserver:      {Inbox: true, Push: true}, // pushed for a serious finding only (NewFeed.PushAt)
	FeedDigest:        {Inbox: true, Push: true},
}

// inboxKinds are the FeedKinds of the inbox.
var inboxKinds = func() []string {
	var out []string
	for k, v := range FeedKinds {
		if v.Inbox {
			out = append(out, k)
		}
	}
	return out
}()

// FeedEntry is a row of at_feed as the pages read it.
type FeedEntry struct {
	ID        int64     `json:"id"`
	ProjectID *string   `json:"project_id" doc:"null: the daily digest, which covers every project"`
	Project   string    `json:"project_name"`
	ThreadNo  *int      `json:"thread_no"`
	Kind      string    `json:"kind" enum:"thread_opened,thread_review,thread_done,thread_failed,step_done,pr_opened,pr_merged,deliverable,milestone_done,observer_finding,digest"`
	Title     string    `json:"title"`
	Detail    string    `json:"detail"`
	URL       string    `json:"url" doc:"Page to open (a path of this site; '' = none)"`
	CreatedAt time.Time `json:"created_at"`
}

// NewFeed is what AddFeed stores.
type NewFeed struct {
	UserID    string
	ProjectID *string
	ThreadID  *string
	Kind      string
	Title     string
	Detail    string
	URL       string
	Data      any
	PushAt    *time.Time // when it is due as a system notification (nil: never)
	PushedAt  *time.Time // already pushed in this transaction (digest)
}

// AddFeed records something that happened, in the transaction it happened in, and tells the
// user's pages once the transaction commits (user event feed, in a transaction of its own so
// at_users is not held across project work). Callers set PushAt when a system notification is
// wanted (coordinator-completed milestones and serious observer findings; user-marked milestones
// leave it nil).
func AddFeed(ctx context.Context, tx *Tx, n NewFeed) error {
	if _, ok := FeedKinds[n.Kind]; !ok {
		return ErrConflict
	}
	now := feedNow(tx.store).UTC()
	n.URL = feedURL(ctx, tx, n)
	row := map[string]any{"user_id": n.UserID, "project_id": n.ProjectID, "thread_id": n.ThreadID, "kind": n.Kind,
		"title": n.Title, "detail": n.Detail, "url": n.URL, "push_at": n.PushAt, "pushed_at": n.PushedAt, "created_at": now}
	if n.Data != nil {
		row["data"] = jsonb(n.Data)
	}
	if err := tx.Gorm(ctx).Table("at_feed").Create(row).Error; err != nil {
		return err
	}
	if n.PushAt != nil && n.PushedAt == nil {
		tx.hint(FeedPushChannel, n.UserID)
	}
	s, userID, payload := tx.store, n.UserID, map[string]any{"project_id": n.ProjectID, "kind": n.Kind}
	tx.AfterCommit(func(ctx context.Context) {
		ctx = context.WithoutCancel(ctx)
		err := s.InTx(ctx, func(tx *Tx) error {
			_, err := tx.EmitUser(ctx, userID, EvFeed, payload)
			return err
		})
		if err != nil {
			slog.WarnContext(ctx, "emit feed event", "user_id", userID, "kind", n.Kind, "err", err)
		}
	})
	return nil
}

// feedURL fills or normalizes the target page of a feed entry so older bundled clients that lack
// newer routes (/projects/:pid/observer) still land on the project overview or inbox.
func feedURL(ctx context.Context, tx *Tx, n NewFeed) string {
	switch n.Kind {
	case FeedDigest:
		return orDefault(n.URL, "/inbox?tab=activity")
	case FeedMilestoneDone:
		if n.URL == "" && n.ProjectID != nil {
			return "/projects/" + *n.ProjectID + "/overview"
		}
	case FeedObserver:
		if n.ProjectID != nil {
			return observerFeedURL(ctx, tx, *n.ProjectID, n)
		}
	}
	return n.URL
}

func observerFeedURL(ctx context.Context, tx *Tx, projectID string, n NewFeed) string {
	overview := "/projects/" + projectID + "/overview"
	obsPrefix := "/projects/" + projectID + "/observer"
	if n.URL != "" && !strings.HasPrefix(n.URL, obsPrefix) {
		return n.URL
	}
	var fid string
	if u, err := url.Parse(n.URL); err == nil {
		fid = u.Query().Get("finding")
	}
	if fid == "" {
		if m, ok := n.Data.(map[string]any); ok {
			if s, _ := m["finding_id"].(string); s != "" {
				fid = s
			} else if s, _ := m["id"].(string); s != "" {
				fid = s
			}
		}
	}
	if fid == "" && n.Title != "" {
		_ = store.QueryRow(ctx, tx, `SELECT COALESCE((SELECT id FROM at_observer_findings
			WHERE project_id = $1 AND title = $2 ORDER BY updated_at DESC, id DESC LIMIT 1), '')`, projectID, n.Title).Scan(&fid)
	}
	if fid != "" {
		return overview + "?finding=" + url.QueryEscape(fid)
	}
	return overview
}

func feed(ctx context.Context, q DB, userID string) *gorm.DB {
	return q.Gorm(ctx).Table("at_feed f").Select("f.*, COALESCE(p.name, '') AS project, t.no AS thread_no").
		Joins("LEFT JOIN at_projects p ON p.id = f.project_id").Joins("LEFT JOIN at_threads t ON t.id = f.thread_id").
		Where("f.user_id = ?", userID)
}

// ProjectChanges lists what happened in the user's project after since, newest first.
func ProjectChanges(ctx context.Context, q DB, userID, projectID string, since time.Time, limit int) ([]FeedEntry, error) {
	return find[FeedEntry](feed(ctx, q, userID).Where("f.project_id = ? AND f.created_at > ?", projectID, since).Order("f.id DESC").Limit(limit))
}

// InboxFeed pages the user's 动态, newest first (before: the id of the last entry seen, 0 = the top).
func InboxFeed(ctx context.Context, q DB, userID string, before int64, limit int) ([]FeedEntry, error) {
	g := feed(ctx, q, userID).Where("f.kind IN ?", inboxKinds)
	if before > 0 {
		g = g.Where("f.id < ?", before)
	}
	return find[FeedEntry](g.Order("f.id DESC").Limit(limit))
}

// FeedSeen is when the user last looked at 动态 (nil: never) and how many entries came after.
func FeedSeen(ctx context.Context, q DB, userID string) (*time.Time, int, error) {
	var at *time.Time
	if err := store.QueryRow(ctx, q, `SELECT feed_seen_at FROM at_users WHERE id = $1`, userID).Scan(&at); err != nil {
		return nil, 0, MapErr(err)
	}
	g := q.Gorm(ctx).Table("at_feed").Where("user_id = ? AND kind IN ?", userID, inboxKinds)
	if at != nil {
		g = g.Where("created_at > ?", *at)
	}
	n, err := count(g)
	return at, n, err
}

// MarkFeedSeen moves the user's 动态 position to at (never back).
func MarkFeedSeen(ctx context.Context, q DB, userID string, at time.Time) error {
	return Changed(q.Gorm(ctx).Table("at_users").Where("id = ?", userID).Update("feed_seen_at", gorm.Expr("GREATEST(feed_seen_at, ?)", at)))
}

// MarkProjectSeen moves the position up to which the owner saw the project's changes to at (never back).
func MarkProjectSeen(ctx context.Context, q DB, userID, projectID string, at time.Time) error {
	return Changed(q.Gorm(ctx).Table("at_projects").Where("id = ? AND user_id = ?", projectID, userID).
		Update("seen_at", gorm.Expr("GREATEST(seen_at, ?)", at)))
}

// ProjectDigest is a project's part of one daily digest.
type ProjectDigest struct {
	At   time.Time `json:"at"`
	Text string    `json:"text"`
}

// DigestData is at_feed.data of a digest entry.
type DigestData struct {
	Projects []DigestPart `json:"projects"`
	Hash     string       `json:"hash,omitempty"`
}

// DigestPart is one project's lines in a digest.
type DigestPart struct {
	ProjectID string `json:"project_id"`
	Text      string `json:"text"`
}

// ProjectDigests lists the project's parts of the latest digests, newest first.
func ProjectDigests(ctx context.Context, q DB, userID, projectID string, limit int) ([]ProjectDigest, error) {
	return rawAll[ProjectDigest](ctx, q, `SELECT f.created_at AS at, p->>'text' AS text
		FROM at_feed f, jsonb_array_elements(f.data->'projects') p
		WHERE f.user_id = $1 AND f.kind = '`+FeedDigest+`' AND p->>'project_id' = $2 ORDER BY f.id DESC LIMIT $3`, userID, projectID, limit)
}
