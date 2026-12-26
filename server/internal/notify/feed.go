package notify

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// MaxObserverPushesPerDay caps immediate observer drift pushes per project and user local day.
const MaxObserverPushesPerDay = 3

// feedRow is a pushable row of at_feed.
type feedRow struct {
	ID          int64
	UserID      string
	ProjectID   *string
	ThreadID    *string
	ThreadNo    *int
	ThreadTitle string
	ProjectName string
	Archived    bool
	Kind        string
	Title       string
	Detail      string
	URL         string
	Data        []byte
}

// Sweep runs one round of immediate feed pushes, DND-ended bundled catch-ups and daily digests.
func (e *Engine) Sweep(ctx context.Context) (string, error) {
	feedSent, err := e.sweepFeed(ctx)
	if err != nil {
		return "", err
	}
	heldSent, err := e.sweepHeld(ctx)
	if err != nil {
		return "", err
	}
	digestSent, err := e.sweepDigests(ctx)
	if err != nil {
		return "", err
	}
	if feedSent == 0 && heldSent == 0 && digestSent == 0 {
		return "", nil
	}
	return fmt.Sprintf("feed=%d held=%d digest=%d", feedSent, heldSent, digestSent), nil
}

const selectFeedRow = `SELECT f.id, f.user_id, f.project_id, f.thread_id, t.no AS thread_no,
	COALESCE(t.title, '') AS thread_title, COALESCE(p.name, '') AS project_name,
	COALESCE(p.archived, false) AS archived, f.kind, f.title, f.detail, f.url, f.data
	FROM at_feed f LEFT JOIN at_projects p ON p.id = f.project_id LEFT JOIN at_threads t ON t.id = f.thread_id`

// sweepFeed pushes fresh at_feed entries (milestone_done, serious observer_finding) or holds them
// until quiet hours end.
func (e *Engine) sweepFeed(ctx context.Context) (int, error) {
	now := e.Now()
	var ids []int64
	err := store.Raw(ctx, e.cs.Pool, `SELECT id FROM at_feed
		WHERE push_at IS NOT NULL AND pushed_at IS NULL AND push_at <= $1 AND COALESCE(data->>'held', '') <> 'true'
		ORDER BY id LIMIT 200`, now).Scan(&ids).Error
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, id := range ids {
		ok, err := e.pushOneFeed(ctx, id, now)
		if err != nil {
			return sent, err
		}
		if ok {
			sent++
		}
	}
	return sent, nil
}

func (e *Engine) pushOneFeed(ctx context.Context, id int64, now time.Time) (bool, error) {
	sent := false
	err := e.cs.InTx(ctx, func(tx *core.Tx) error {
		var rows []feedRow
		err := store.Raw(ctx, tx, selectFeedRow+` WHERE f.id = $1 AND f.push_at IS NOT NULL AND f.pushed_at IS NULL
			AND COALESCE(f.data->>'held', '') <> 'true' FOR UPDATE OF f`, id).Scan(&rows).Error
		if err != nil || len(rows) == 0 {
			return err
		}
		r := rows[0]
		pid := derefStr(r.ProjectID)
		if r.ProjectID != nil && (r.ProjectName == "" || r.Archived) {
			return clearFeedPush(ctx, tx, r.ID)
		}
		prefs, err := e.Prefs(ctx, tx, r.UserID)
		if err != nil {
			return err
		}
		if !feedAllowed(prefs, r.Kind, pid) {
			return clearFeedPush(ctx, tx, r.ID)
		}
		if r.Kind == KindObserver {
			if _, err := store.Exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtext('notify:obs:' || $1))`, pid); err != nil {
				return err
			}
			open, err := findingOpen(ctx, tx, r)
			if err != nil {
				return err
			}
			if !open {
				return clearFeedPush(ctx, tx, r.ID)
			}
			n, err := observerPushedToday(ctx, tx, pid, locOf(prefs.DND.Timezone), now)
			if err != nil {
				return err
			}
			if n >= MaxObserverPushesPerDay {
				return clearFeedPush(ctx, tx, r.ID)
			}
		}
		if until, quiet := prefs.DND.until(now); quiet {
			return holdFeedUntil(ctx, tx, r.ID, until)
		}
		if err := markFeedPushed(ctx, tx, r.ID, now); err != nil {
			return err
		}
		note, err := e.composeFeed(ctx, tx, r)
		if err != nil {
			return err
		}
		if err := emit(ctx, tx, r.UserID, note); err != nil {
			return err
		}
		sent = true
		return e.queueDevices(ctx, tx, r.UserID, deliverArgs{Action: OpSend, Note: note, Sources: []string{feedTag(r.ID)}})
	})
	return sent, err
}

func feedAllowed(p Prefs, kind, projectID string) bool {
	if kind == KindDigest {
		return p.Enabled && p.Digest != nil && p.Digest.Enabled
	}
	return p.allowsFeed(kind, projectID)
}

func clearFeedPush(ctx context.Context, tx *core.Tx, id int64) error {
	_, err := store.Exec(ctx, tx, `UPDATE at_feed SET push_at = NULL WHERE id = $1`, id)
	return err
}

func holdFeedUntil(ctx context.Context, tx *core.Tx, id int64, until time.Time) error {
	_, err := store.Exec(ctx, tx, `UPDATE at_feed SET push_at = $2,
		data = jsonb_set(COALESCE(data, '{}'::jsonb), '{held}', 'true'::jsonb) WHERE id = $1`, id, until)
	return err
}

func markFeedPushed(ctx context.Context, tx *core.Tx, id int64, now time.Time) error {
	_, err := store.Exec(ctx, tx, `UPDATE at_feed SET pushed_at = $2 WHERE id = $1`, id, now)
	return err
}

func dayBounds(now time.Time, loc *time.Location) (time.Time, time.Time) {
	t := now.In(loc)
	y, mo, d := t.Date()
	return time.Date(y, mo, d, 0, 0, 0, 0, loc), time.Date(y, mo, d+1, 0, 0, 0, 0, loc)
}

func observerPushedToday(ctx context.Context, tx *core.Tx, projectID string, loc *time.Location, now time.Time) (int, error) {
	start, end := dayBounds(now, loc)
	var n int
	err := store.QueryRow(ctx, tx, `SELECT count(*) FROM at_feed
		WHERE project_id = $1 AND kind = $2 AND pushed_at >= $3 AND pushed_at < $4`,
		projectID, KindObserver, start, end).Scan(&n)
	return n, err
}

// findingOpen reports whether the observer finding behind r is still open (true when r names none).
func findingOpen(ctx context.Context, tx *core.Tx, r feedRow) (bool, error) {
	fid := findingIDOf(r)
	var statuses []string
	var err error
	switch {
	case fid != "":
		err = store.Raw(ctx, tx, `SELECT status FROM at_observer_findings WHERE id = $1`, fid).Scan(&statuses).Error
	case r.ProjectID != nil && r.Title != "":
		err = store.Raw(ctx, tx, `SELECT status FROM at_observer_findings
			WHERE project_id = $1 AND title = $2 ORDER BY updated_at DESC, id DESC LIMIT 1`, *r.ProjectID, r.Title).Scan(&statuses).Error
	}
	if err != nil || len(statuses) == 0 {
		return true, err
	}
	return statuses[0] == core.FindingOpen, nil
}

func findingIDOf(r feedRow) string {
	if u, err := url.Parse(r.URL); err == nil {
		if fid := u.Query().Get("finding"); fid != "" {
			return fid
		}
	}
	var d struct {
		FindingID string `json:"finding_id"`
		ID        string `json:"id"`
	}
	_ = json.Unmarshal(r.Data, &d)
	return cmp.Or(d.FindingID, d.ID)
}

func feedTag(id int64) string { return fmt.Sprintf("feed:%d", id) }

func (e *Engine) composeFeed(ctx context.Context, tx *core.Tx, r feedRow) (Notification, error) {
	total, err := unreadTotal(ctx, tx, r.UserID)
	if err != nil {
		return Notification{}, err
	}
	if r.Kind == KindDigest {
		return Notification{Op: OpSend, ID: feedTag(r.ID), Tag: "digest", Kind: KindDigest,
			Title: clip(cmp.Or(r.Title, "每日摘要"), titleRunes), Body: clip(r.Detail, bodyRunes),
			URL: cmp.Or(r.URL, "/inbox?tab=activity"), UnreadTotal: total}, nil
	}
	pid := derefStr(r.ProjectID)
	title := clip(r.ProjectName+" · 通知", titleRunes)
	switch r.Kind {
	case KindMilestoneDone:
		title = clip(r.ProjectName+" · 里程碑完成", titleRunes)
	case KindObserver:
		if r.ThreadNo != nil {
			title = clip(strings.TrimSpace(fmt.Sprintf("%s · 值得关注 · #%d %s", r.ProjectName, *r.ThreadNo, r.ThreadTitle)), titleRunes)
		} else {
			title = clip(r.ProjectName+" · 值得关注", titleRunes)
		}
	}
	body := joinLine(r.Title, r.Detail, r.Title)
	target := cmp.Or(r.URL, "/projects/"+pid+"/overview")
	return Notification{Op: OpSend, ID: feedTag(r.ID), Tag: feedTag(r.ID), Kind: r.Kind, Title: title, Body: body,
		URL: target, ProjectID: pid, ThreadNo: r.ThreadNo, UnreadTotal: total}, nil
}

// sweepHeld bundles everything held back by quiet hours into one catch-up notification per user
// once their quiet hours end, skipping handled items and muted projects.
func (e *Engine) sweepHeld(ctx context.Context) (int, error) {
	now := e.Now()
	users, err := store.Strings(ctx, e.cs.Pool, `SELECT DISTINCT user_id FROM (
		SELECT user_id FROM at_notification_items WHERE status = 'suppressed' AND held_until IS NOT NULL AND held_until <= $1
		UNION
		SELECT user_id FROM at_feed WHERE pushed_at IS NULL AND push_at IS NOT NULL AND push_at <= $1 AND data->>'held' = 'true'
	) u`, now)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, userID := range users {
		ok, err := e.releaseUserHeld(ctx, userID, now)
		if err != nil {
			return sent, err
		}
		if ok {
			sent++
		}
	}
	return sent, nil
}

func (e *Engine) releaseUserHeld(ctx context.Context, userID string, now time.Time) (bool, error) {
	sent := false
	err := e.cs.InTx(ctx, func(tx *core.Tx) error {
		if _, err := store.Exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtext('notify:dnd:' || $1))`, userID); err != nil {
			return err
		}
		prefs, err := e.Prefs(ctx, tx, userID)
		if err != nil {
			return err
		}
		if until, quiet := prefs.DND.until(now); quiet {
			return postponeUserHeld(ctx, tx, userID, now, until)
		}
		validItems, err := e.claimHeldItems(ctx, tx, userID, prefs, now)
		if err != nil {
			return err
		}
		validFeed, err := e.claimHeldFeed(ctx, tx, userID, prefs, now)
		if err != nil || len(validItems)+len(validFeed) == 0 {
			return err
		}
		note, sources, err := e.composeHeld(ctx, tx, userID, validItems, validFeed)
		if err != nil {
			return err
		}
		if err := emit(ctx, tx, userID, note); err != nil {
			return err
		}
		sent = true
		return e.queueDevices(ctx, tx, userID, deliverArgs{Action: OpSend, Note: note, Sources: sources})
	})
	return sent, err
}

func postponeUserHeld(ctx context.Context, tx *core.Tx, userID string, now, until time.Time) error {
	if _, err := store.Exec(ctx, tx, `UPDATE at_notification_items SET held_until = $3
		WHERE user_id = $1 AND status = 'suppressed' AND held_until IS NOT NULL AND held_until <= $2`, userID, now, until); err != nil {
		return err
	}
	_, err := store.Exec(ctx, tx, `UPDATE at_feed SET push_at = $3
		WHERE user_id = $1 AND pushed_at IS NULL AND push_at IS NOT NULL AND push_at <= $2 AND data->>'held' = 'true'`, userID, now, until)
	return err
}

func (e *Engine) claimHeldItems(ctx context.Context, tx *core.Tx, userID string, prefs Prefs, now time.Time) ([]openRow, error) {
	type heldItemRow struct {
		ID, ProjectID, CollapseKey, Kind, SourceID, Summary, URL, Status string
		ThreadID                                                         *string
		ThreadNo                                                         *int
		Archived                                                         bool
	}
	var rows []heldItemRow
	err := store.Raw(ctx, tx, `SELECT i.id, i.project_id, i.collapse_key, i.kind, i.source_id, i.summary, i.url, i.status,
		i.thread_id, i.thread_no, p.archived
		FROM at_notification_items i JOIN at_projects p ON p.id = i.project_id
		WHERE i.user_id = $1 AND i.status = 'suppressed' AND i.held_until IS NOT NULL AND i.held_until <= $2
		ORDER BY i.created_at, i.id FOR UPDATE OF i`, userID, now).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	live, err := core.WaitingItems(ctx, tx, userID, "")
	if err != nil {
		return nil, err
	}
	liveSet := make(map[string]bool, len(live))
	for _, w := range live {
		liveSet[w.ID] = true
	}
	silentByProject := map[string]map[string]bool{}
	var resolved, muted, sentIDs []string
	var valid []openRow
	for _, r := range rows {
		stillOpen := liveSet[r.SourceID]
		if !stillOpen && r.Kind == KindAIRequest {
			stillOpen, err = aiRequestOpen(ctx, tx, r.SourceID)
			if err != nil {
				return nil, err
			}
		}
		if r.Archived || !stillOpen {
			resolved = append(resolved, r.ID)
			continue
		}
		silent, ok := silentByProject[r.ProjectID]
		if !ok {
			if silent, err = projectSilentKinds(ctx, tx, r.ProjectID); err != nil {
				return nil, err
			}
			silentByProject[r.ProjectID] = silent
		}
		if silent[r.Kind] || !prefs.Allows(r.Kind, r.ProjectID, now) {
			muted = append(muted, r.ID)
			continue
		}
		sentIDs = append(sentIDs, r.ID)
		valid = append(valid, openRow{
			ID: r.ID, ProjectID: r.ProjectID, CollapseKey: r.CollapseKey, Kind: r.Kind, SourceID: r.SourceID,
			Summary: r.Summary, URL: r.URL, Status: r.Status, ThreadID: r.ThreadID, ThreadNo: r.ThreadNo,
		})
	}
	if err := setItemStatus(ctx, tx, resolved, "resolved", now, nil); err != nil {
		return nil, err
	}
	if err := setItemStatus(ctx, tx, muted, "suppressed", now, nil); err != nil {
		return nil, err
	}
	return valid, setItemStatus(ctx, tx, sentIDs, "sent", now, nil)
}

func aiRequestOpen(ctx context.Context, tx *core.Tx, sourceID string) (bool, error) {
	var open bool
	err := store.QueryRow(ctx, tx, `SELECT EXISTS (
		SELECT 1 FROM at_notification_items i JOIN at_conversations c ON c.id = i.conversation_id
		WHERE i.source_id = $1 AND i.status <> 'resolved'
		AND NOT EXISTS (SELECT 1 FROM at_messages m WHERE m.conversation_id = i.conversation_id AND m.role = 'user'
			AND m.id > substr(i.source_id, 5)::bigint)
		AND NOT EXISTS (SELECT 1 FROM at_threads t WHERE t.id = i.thread_id AND t.status IN ('done', 'failed', 'archived', 'paused'))
	)`, sourceID).Scan(&open)
	return open, err
}

func (e *Engine) claimHeldFeed(ctx context.Context, tx *core.Tx, userID string, prefs Prefs, now time.Time) ([]feedRow, error) {
	var rows []feedRow
	err := store.Raw(ctx, tx, selectFeedRow+` WHERE f.user_id = $1 AND f.pushed_at IS NULL AND f.push_at IS NOT NULL
		AND f.push_at <= $2 AND f.data->>'held' = 'true' ORDER BY f.created_at, f.id FOR UPDATE OF f`, userID, now).Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	loc := locOf(prefs.DND.Timezone)
	obsCounts := map[string]int{}
	var valid []feedRow
	for _, r := range rows {
		pid := derefStr(r.ProjectID)
		if (r.ProjectID != nil && (r.ProjectName == "" || r.Archived)) || !feedAllowed(prefs, r.Kind, pid) {
			if err := clearFeedPush(ctx, tx, r.ID); err != nil {
				return nil, err
			}
			continue
		}
		if r.Kind == KindObserver {
			open, err := findingOpen(ctx, tx, r)
			if err != nil {
				return nil, err
			}
			if !open {
				if err := clearFeedPush(ctx, tx, r.ID); err != nil {
					return nil, err
				}
				continue
			}
			used, seen := obsCounts[pid]
			if !seen {
				if _, err := store.Exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtext('notify:obs:' || $1))`, pid); err != nil {
					return nil, err
				}
				if used, err = observerPushedToday(ctx, tx, pid, loc, now); err != nil {
					return nil, err
				}
			}
			if used >= MaxObserverPushesPerDay {
				if err := clearFeedPush(ctx, tx, r.ID); err != nil {
					return nil, err
				}
				continue
			}
			obsCounts[pid] = used + 1
		}
		if err := markFeedPushed(ctx, tx, r.ID, now); err != nil {
			return nil, err
		}
		valid = append(valid, r)
	}
	return valid, nil
}

func (e *Engine) composeHeld(ctx context.Context, tx *core.Tx, userID string, items []openRow, feeds []feedRow) (Notification, []string, error) {
	sources := make([]string, 0, len(items)+len(feeds))
	for _, it := range items {
		sources = append(sources, it.SourceID)
	}
	for _, f := range feeds {
		sources = append(sources, feedTag(f.ID))
	}
	if len(feeds) == 0 && sameCollapseKey(items) {
		var shown []openRow
		err := store.Raw(ctx, tx, `SELECT id, project_id, collapse_key, kind, source_id, summary, url, status, thread_id, thread_no
			FROM at_notification_items WHERE user_id = $1 AND collapse_key = $2 AND status = 'sent'
			ORDER BY created_at, id`, userID, items[0].CollapseKey).Scan(&shown).Error
		if err != nil {
			return Notification{}, nil, err
		}
		if len(shown) == 0 {
			shown = items
		}
		n, err := e.compose(ctx, tx, userID, items[0].CollapseKey, shown)
		return n, sources, err
	}
	if len(items) == 0 && len(feeds) == 1 {
		n, err := e.composeFeed(ctx, tx, feeds[0])
		return n, sources, err
	}
	total, err := unreadTotal(ctx, tx, userID)
	if err != nil {
		return Notification{}, nil, err
	}
	pid, pname := singleProjectOf(ctx, tx, items, feeds)
	title := "免打扰期间的通知"
	if pname != "" {
		title = clip(pname+" · 免打扰期间的通知", titleRunes)
	}
	body, kind := heldSummary(items, feeds)
	target := heldTargetURL(pid, items, feeds)
	return Notification{Op: OpSend, ID: core.NewID("ntf"), Tag: "dnd", Kind: kind, Title: title, Body: body,
		URL: target, ProjectID: pid, UnreadTotal: total}, sources, nil
}

func sameCollapseKey(items []openRow) bool {
	if len(items) == 0 {
		return false
	}
	for _, it := range items[1:] {
		if it.CollapseKey != items[0].CollapseKey {
			return false
		}
	}
	return true
}

func singleProjectOf(ctx context.Context, tx *core.Tx, items []openRow, feeds []feedRow) (string, string) {
	pid := ""
	for _, it := range items {
		if pid != "" && pid != it.ProjectID {
			return "", ""
		}
		pid = it.ProjectID
	}
	for _, f := range feeds {
		fp := derefStr(f.ProjectID)
		if fp == "" || pid != "" && pid != fp {
			return "", ""
		}
		pid = fp
	}
	if pid == "" {
		return "", ""
	}
	var name string
	_ = store.QueryRow(ctx, tx, `SELECT COALESCE((SELECT name FROM at_projects WHERE id = $1), '')`, pid).Scan(&name)
	return pid, name
}

func heldSummary(items []openRow, feeds []feedRow) (string, string) {
	var ms, obs, dig int
	for _, f := range feeds {
		switch f.Kind {
		case KindMilestoneDone:
			ms++
		case KindObserver:
			obs++
		case KindDigest:
			dig++
		}
	}
	var parts []string
	if len(items) > 0 {
		parts = append(parts, fmt.Sprintf("%d 项等你处理", len(items)))
	}
	if ms > 0 {
		parts = append(parts, fmt.Sprintf("%d 个里程碑完成", ms))
	}
	if obs > 0 {
		parts = append(parts, fmt.Sprintf("%d 项值得关注", obs))
	}
	if dig > 0 {
		parts = append(parts, "1 份每日摘要")
	}
	lead, kind := "", KindQuestion
	if len(items) > 0 {
		last := items[len(items)-1]
		lead, kind = cmp.Or(last.Summary, waitFallback[last.Kind]), last.Kind
	} else if len(feeds) > 0 {
		last := feeds[len(feeds)-1]
		lead, kind = joinLine(last.Title, last.Detail, last.Title), last.Kind
	}
	return joinLine(strings.Join(parts, "、"), lead, strings.Join(parts, "、")), kind
}

func heldTargetURL(singlePID string, items []openRow, _ []feedRow) string {
	if len(items) > 0 {
		if singlePID != "" {
			return "/projects/" + singlePID + "/overview"
		}
		return "/inbox"
	}
	if singlePID != "" {
		return "/projects/" + singlePID + "/overview"
	}
	return "/inbox?tab=activity"
}

func derefStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
