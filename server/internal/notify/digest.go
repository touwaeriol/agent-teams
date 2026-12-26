package notify

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// DigestWindow is how long after a user's scheduled digest time the digest may still fire; past
// this window a missed day is skipped rather than sent hours late or replayed the next day.
const DigestWindow = time.Hour

// sweepDigests checks every user with at least one digest-participating project and generates at
// most one combined daily digest per local day when something changed.
func (e *Engine) sweepDigests(ctx context.Context) (int, error) {
	now := e.Now()
	users, err := store.Strings(ctx, e.cs.Pool, `SELECT DISTINCT p.user_id FROM at_projects p
		WHERE p.kind = 'project' AND NOT p.archived AND p.digest`)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, userID := range users {
		due, _, err := e.digestSchedule(ctx, e.cs.Pool, userID, now)
		if err != nil {
			return sent, err
		}
		if !due {
			continue
		}
		ok, err := e.runUserDigest(ctx, userID, now)
		if err != nil {
			return sent, err
		}
		if ok {
			sent++
		}
	}
	return sent, nil
}

// digestSchedule reports whether userID's daily digest is due at now (within DigestWindow and not
// yet evaluated for today's scheduled slot) and returns the baseline timestamp since which changes
// are gathered (never earlier than yesterday's scheduled slot).
func (e *Engine) digestSchedule(ctx context.Context, q core.DB, userID string, now time.Time) (bool, time.Time, error) {
	prefs, err := e.Prefs(ctx, q, userID)
	if err != nil {
		return false, time.Time{}, err
	}
	if !prefs.Enabled || prefs.Digest == nil || !prefs.Digest.Enabled {
		return false, time.Time{}, nil
	}
	mins, ok := minuteOf(prefs.Digest.Time)
	if !ok {
		return false, time.Time{}, nil
	}
	var digestAt *time.Time
	_ = store.QueryRow(ctx, q, `SELECT digest_at FROM at_user_notification_prefs WHERE user_id = $1`, userID).Scan(&digestAt)

	loc := locOf(prefs.DND.Timezone)
	local := now.In(loc)
	y, mo, d := local.Date()
	dueToday := time.Date(y, mo, d, mins/60, mins%60, 0, 0, loc)
	if local.Before(dueToday) || local.Sub(dueToday) >= DigestWindow {
		return false, time.Time{}, nil
	}
	if digestAt != nil && !digestAt.Before(dueToday) {
		return false, time.Time{}, nil
	}
	since := time.Date(y, mo, d-1, mins/60, mins%60, 0, 0, loc)
	if digestAt != nil && digestAt.After(since) {
		since = *digestAt
	}
	return true, since, nil
}

func (e *Engine) runUserDigest(ctx context.Context, userID string, now time.Time) (bool, error) {
	sent := false
	err := e.cs.InTx(ctx, func(tx *core.Tx) error {
		if _, err := store.Exec(ctx, tx, `SELECT pg_advisory_xact_lock(hashtext('notify:digest:' || $1))`, userID); err != nil {
			return err
		}
		due, since, err := e.digestSchedule(ctx, tx, userID, now)
		if err != nil || !due {
			return err
		}
		prefs, err := e.Prefs(ctx, tx, userID)
		if err != nil {
			return err
		}
		built, err := e.buildDigest(ctx, tx, userID, prefs, since, now)
		if err != nil {
			return err
		}
		if err := saveDigestAt(ctx, tx, userID, prefs, now); err != nil || !built.changed {
			return err
		}
		if until, quiet := prefs.DND.until(now); quiet {
			return core.AddFeed(ctx, tx, core.NewFeed{
				UserID: userID, Kind: core.FeedDigest, Title: built.title, Detail: built.body, URL: "/inbox?tab=activity",
				Data: map[string]any{"projects": built.parts, "hash": built.hash, "held": true}, PushAt: &until,
			})
		}
		if err := core.AddFeed(ctx, tx, core.NewFeed{
			UserID: userID, Kind: core.FeedDigest, Title: built.title, Detail: built.body, URL: "/inbox?tab=activity",
			Data: core.DigestData{Projects: built.parts, Hash: built.hash}, PushAt: &now, PushedAt: &now,
		}); err != nil {
			return err
		}
		total, err := unreadTotal(ctx, tx, userID)
		if err != nil {
			return err
		}
		note := Notification{Op: OpSend, ID: core.NewID("ntf"), Tag: "digest", Kind: KindDigest,
			Title: built.title, Body: built.body, URL: "/inbox?tab=activity", UnreadTotal: total}
		if err := emit(ctx, tx, userID, note); err != nil {
			return err
		}
		sent = true
		return e.queueDevices(ctx, tx, userID, deliverArgs{Action: OpSend, Note: note, Sources: []string{"digest"}})
	})
	return sent, err
}

func saveDigestAt(ctx context.Context, tx *core.Tx, userID string, p Prefs, now time.Time) error {
	_, err := store.Exec(ctx, tx, `INSERT INTO at_user_notification_prefs (user_id, enabled, types, dnd, muted_projects, digest, digest_at, updated_at)
		VALUES ($1, $2, $3::jsonb, $4::jsonb, $5::jsonb, $6::jsonb, $7, $7)
		ON CONFLICT (user_id) DO UPDATE SET digest_at = EXCLUDED.digest_at, updated_at = EXCLUDED.updated_at`,
		userID, p.Enabled, jsonText(p.Types), jsonText(p.DND), jsonText(p.MutedProjects), jsonText(p.Digest), now)
	return err
}

type builtDigest struct {
	changed bool
	title   string
	body    string
	hash    string
	parts   []core.DigestPart
}

type projectDigestStats struct {
	id, name       string
	milestonesDone []string
	threadsDone    []string
	otherChanges   int
	waiting        []string
	findings       []string
}

func (e *Engine) buildDigest(ctx context.Context, tx *core.Tx, userID string, prefs Prefs, since, now time.Time) (builtDigest, error) {
	var projects []struct{ ID, Name string }
	err := store.Raw(ctx, tx, `SELECT id, name FROM at_projects
		WHERE user_id = $1 AND kind = 'project' AND NOT archived AND digest ORDER BY created_at, id`, userID).Scan(&projects).Error
	if err != nil {
		return builtDigest{}, err
	}
	var parts []core.DigestPart
	var hashLines []string
	var anyFeedChange bool
	var msTotal, tasksTotal, otherTotal, waitTotal, driftTotal int
	var singleName string

	for _, p := range projects {
		if slices.Contains(prefs.MutedProjects, p.ID) {
			continue
		}
		st, stateTokens, err := collectProjectDigest(ctx, tx, userID, p.ID, p.Name, since, now)
		if err != nil {
			return builtDigest{}, err
		}
		hashLines = append(hashLines, stateTokens...)
		hadFeed := len(st.milestonesDone) > 0 || len(st.threadsDone) > 0 || st.otherChanges > 0
		if !hadFeed && len(st.waiting) == 0 && len(st.findings) == 0 {
			continue
		}
		anyFeedChange = anyFeedChange || hadFeed
		msTotal += len(st.milestonesDone)
		tasksTotal += len(st.threadsDone)
		otherTotal += st.otherChanges
		waitTotal += len(st.waiting)
		driftTotal += len(st.findings)
		singleName = p.Name
		parts = append(parts, core.DigestPart{ProjectID: p.ID, Text: formatProjectDigest(st)})
	}
	hash := hashTokens(hashLines)
	var prevHash string
	_ = store.QueryRow(ctx, tx, `SELECT COALESCE((SELECT data->>'hash' FROM at_feed
		WHERE user_id = $1 AND kind = $2 ORDER BY id DESC LIMIT 1), '')`, userID, core.FeedDigest).Scan(&prevHash)

	if len(parts) == 0 || (!anyFeedChange && hash == prevHash) {
		return builtDigest{changed: false}, nil
	}
	if len(parts) == 1 {
		return builtDigest{
			changed: true,
			title:   clip(singleName+" · 每日摘要", titleRunes),
			body:    clip(parts[0].Text, bodyRunes),
			hash:    hash,
			parts:   parts,
		}, nil
	}
	return builtDigest{
		changed: true,
		title:   clip(fmt.Sprintf("每日摘要 · %d 个项目", len(parts)), titleRunes),
		body:    clip(formatCombinedDigest(msTotal, tasksTotal, otherTotal, waitTotal, driftTotal), bodyRunes),
		hash:    hash,
		parts:   parts,
	}, nil
}

func collectProjectDigest(ctx context.Context, tx *core.Tx, userID, projectID, name string, since, now time.Time) (projectDigestStats, []string, error) {
	st := projectDigestStats{id: projectID, name: name}
	var feeds []struct {
		Kind     string
		Title    string
		ThreadID *string
		ThreadNo *int
	}
	err := store.Raw(ctx, tx, `SELECT f.kind, f.title, f.thread_id, t.no AS thread_no
		FROM at_feed f LEFT JOIN at_threads t ON t.id = f.thread_id
		WHERE f.project_id = $1 AND f.kind <> $2 AND f.created_at > $3 AND f.created_at <= $4
		ORDER BY f.id`, projectID, core.FeedDigest, since, now).Scan(&feeds).Error
	if err != nil {
		return st, nil, err
	}
	seenMS, seenThreads := map[string]bool{}, map[string]bool{}
	for _, f := range feeds {
		switch f.Kind {
		case core.FeedMilestoneDone:
			if !seenMS[f.Title] {
				seenMS[f.Title] = true
				st.milestonesDone = append(st.milestonesDone, f.Title)
			}
		case core.FeedThreadDone:
			key := cmp.Or(derefStr(f.ThreadID), f.Title)
			if !seenThreads[key] {
				seenThreads[key] = true
				st.threadsDone = append(st.threadsDone, labelThread(f.ThreadNo, f.Title))
			}
		default:
			st.otherChanges++
		}
	}
	var msTitles []string
	if err := store.Raw(ctx, tx, `SELECT title FROM at_milestones
		WHERE project_id = $1 AND status = 'done' AND done_at > $2 AND done_at <= $3 ORDER BY pos, id`, projectID, since, now).Scan(&msTitles).Error; err != nil {
		return st, nil, err
	}
	for _, title := range msTitles {
		if !seenMS[title] {
			seenMS[title] = true
			st.milestonesDone = append(st.milestonesDone, title)
		}
	}
	var doneThreads []struct {
		ID    string
		No    int
		Title string
	}
	if err := store.Raw(ctx, tx, `SELECT id, no, title FROM at_threads
		WHERE project_id = $1 AND status = 'done' AND finished_at > $2 AND finished_at <= $3 ORDER BY no`, projectID, since, now).Scan(&doneThreads).Error; err != nil {
		return st, nil, err
	}
	for _, t := range doneThreads {
		if !seenThreads[t.ID] {
			seenThreads[t.ID] = true
			no := t.No
			st.threadsDone = append(st.threadsDone, labelThread(&no, t.Title))
		}
	}

	waiting, err := core.WaitingItems(ctx, tx, userID, projectID)
	if err != nil {
		return st, nil, err
	}
	var tokens []string
	seenWait := map[string]bool{}
	for _, w := range waiting {
		seenWait[w.ID] = true
		tokens = append(tokens, "w:"+projectID+":"+w.ID)
		st.waiting = append(st.waiting, cmp.Or(w.Title, w.Detail))
	}
	var extraReqs []struct{ SourceID, Summary string }
	if err := store.Raw(ctx, tx, `SELECT source_id, summary FROM at_notification_items
		WHERE project_id = $1 AND kind = $2 AND status <> 'resolved' ORDER BY created_at, id`, projectID, KindAIRequest).Scan(&extraReqs).Error; err != nil {
		return st, nil, err
	}
	for _, r := range extraReqs {
		if seenWait[r.SourceID] {
			continue
		}
		open, err := aiRequestOpen(ctx, tx, r.SourceID)
		if err != nil {
			return st, nil, err
		}
		if open {
			tokens = append(tokens, "w:"+projectID+":"+r.SourceID)
			st.waiting = append(st.waiting, r.Summary)
		}
	}

	findings, err := core.Findings(ctx, tx, projectID, []string{core.FindingOpen}, 50)
	if err != nil {
		return st, nil, err
	}
	for _, f := range findings {
		tokens = append(tokens, "f:"+projectID+":"+f.ID)
		st.findings = append(st.findings, f.Title)
	}
	slices.Sort(tokens)
	return st, tokens, nil
}

func labelThread(no *int, title string) string {
	if no != nil && title != "" {
		return fmt.Sprintf("#%d %s", *no, title)
	}
	if no != nil {
		return fmt.Sprintf("#%d", *no)
	}
	return title
}

func formatProjectDigest(st projectDigestStats) string {
	var doneParts []string
	if len(st.milestonesDone) > 0 {
		doneParts = append(doneParts, fmt.Sprintf("完成里程碑「%s」", st.milestonesDone[0]))
		if len(st.milestonesDone) > 1 {
			doneParts[len(doneParts)-1] += fmt.Sprintf("等 %d 个", len(st.milestonesDone))
		}
	}
	if len(st.threadsDone) > 0 {
		if len(st.threadsDone) == 1 {
			doneParts = append(doneParts, "完成 "+st.threadsDone[0])
		} else {
			doneParts = append(doneParts, fmt.Sprintf("完成 %d 个任务（%s 等）", len(st.threadsDone), st.threadsDone[0]))
		}
	}
	if len(doneParts) == 0 && st.otherChanges > 0 {
		doneParts = append(doneParts, fmt.Sprintf("有 %d 项新进展", st.otherChanges))
	}
	doneText := "暂无新完成"
	if len(doneParts) > 0 {
		doneText = strings.Join(doneParts, "、")
	}
	waitText := "无待你处理"
	if len(st.waiting) > 0 {
		waitText = fmt.Sprintf("%d 项等你处理", len(st.waiting))
	}
	driftText := "无偏离"
	if len(st.findings) > 0 {
		driftText = fmt.Sprintf("有 %d 处偏离（%s）", len(st.findings), clip(st.findings[0], 40))
	}
	return clip(fmt.Sprintf("%s；%s；%s。", doneText, waitText, driftText), 240)
}

func formatCombinedDigest(ms, tasks, other, wait, drift int) string {
	var doneParts []string
	if ms > 0 {
		doneParts = append(doneParts, fmt.Sprintf("完成 %d 个里程碑", ms))
	}
	if tasks > 0 {
		doneParts = append(doneParts, fmt.Sprintf("完成 %d 个任务", tasks))
	}
	if len(doneParts) == 0 && other > 0 {
		doneParts = append(doneParts, fmt.Sprintf("有 %d 项新进展", other))
	}
	doneText := "暂无新完成"
	if len(doneParts) > 0 {
		doneText = strings.Join(doneParts, "、")
	}
	waitText := "无待你处理"
	if wait > 0 {
		waitText = fmt.Sprintf("%d 项等你处理", wait)
	}
	driftText := "无偏离"
	if drift > 0 {
		driftText = fmt.Sprintf("有 %d 处偏离", drift)
	}
	return fmt.Sprintf("%s；%s；%s。", doneText, waitText, driftText)
}

func hashTokens(tokens []string) string {
	if len(tokens) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.Join(tokens, "\n")))
	return hex.EncodeToString(sum[:16])
}
