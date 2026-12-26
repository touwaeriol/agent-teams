package notify

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Types switches each kind of notification on or off.
type Types struct {
	Question   bool `json:"question"`
	Approval   bool `json:"approval"`
	Acceptance bool `json:"acceptance"`
	AIRequest  bool `json:"ai_request"`
	// A client from before these leaves them out: the saved value stays (SavePrefs).
	MilestoneDone *bool `json:"milestone_done,omitempty" doc:"A milestone is done; not given = unchanged"`
	ObserverDrift *bool `json:"observer_drift,omitempty" doc:"The observer found the project far off its goal; not given = unchanged"`
}

// on reports whether kind is switched on (a kind not listed is).
func (t Types) on(kind string) bool {
	switch kind {
	case KindQuestion:
		return t.Question
	case KindApproval:
		return t.Approval
	case KindAcceptance:
		return t.Acceptance
	case KindAIRequest:
		return t.AIRequest
	case KindMilestoneDone:
		return t.MilestoneDone == nil || *t.MilestoneDone
	case KindObserver:
		return t.ObserverDrift == nil || *t.ObserverDrift
	}
	return true
}

// Digest is the daily summary of every project, sent at Time in DND.Timezone.
type Digest struct {
	Enabled bool   `json:"enabled"`
	Time    string `json:"time" pattern:"^([01][0-9]|2[0-3]):[0-5][0-9]$"`
}

// DND are the quiet hours: no system notification from Start to End (HH:MM, wrapping past
// midnight) in Timezone.
type DND struct {
	Enabled  bool   `json:"enabled"`
	Start    string `json:"start" pattern:"^([01][0-9]|2[0-3]):[0-5][0-9]$"`
	End      string `json:"end" pattern:"^([01][0-9]|2[0-3]):[0-5][0-9]$"`
	Timezone string `json:"timezone" maxLength:"64" doc:"IANA zone, e.g. Asia/Shanghai"`
}

// Prefs are a user's notification settings (at_user_notification_prefs).
type Prefs struct {
	Enabled       bool     `json:"enabled"`
	Types         Types    `json:"types"`
	DND           DND      `json:"dnd"`
	MutedProjects []string `json:"muted_projects" maxItems:"500"`
	Digest        *Digest  `json:"digest,omitempty" doc:"The daily summary, sent at time in dnd.timezone (used even with the quiet hours off); not given = unchanged"`
}

// filled gives what p leaves out the values of old.
func (p Prefs) filled(old Prefs) Prefs {
	p.Types.MilestoneDone = cmp.Or(p.Types.MilestoneDone, old.Types.MilestoneDone)
	p.Types.ObserverDrift = cmp.Or(p.Types.ObserverDrift, old.Types.ObserverDrift)
	p.Digest = cmp.Or(p.Digest, old.Digest)
	return p
}

// DefaultPrefs are the settings of a user who never changed them (the table's defaults).
func DefaultPrefs() Prefs {
	on := true
	return Prefs{Enabled: true, Types: Types{Question: true, Approval: true, Acceptance: true, AIRequest: true, MilestoneDone: &on, ObserverDrift: &on},
		DND: DND{Start: "23:00", End: "08:00", Timezone: "Asia/Shanghai"}, MutedProjects: []string{}, Digest: &Digest{Enabled: true, Time: "09:00"}}
}

// ErrBadPrefs is a quiet-hours setting that does not parse.
var ErrBadPrefs = msg.Err("免打扰时间要写成 HH:MM，时区要是有效的 IANA 时区")

// ErrBadDigest is a digest time that does not parse.
var ErrBadDigest = msg.Err("每日摘要的时间要写成 HH:MM")

// Check validates the quiet hours and the digest's time.
func (p Prefs) Check() error {
	_, okStart := minuteOf(p.DND.Start)
	_, okEnd := minuteOf(p.DND.End)
	if _, err := time.LoadLocation(p.DND.Timezone); err != nil || p.DND.Timezone == "" || !okStart || !okEnd {
		return ErrBadPrefs
	}
	if p.Digest != nil {
		if _, ok := minuteOf(p.Digest.Time); !ok {
			return ErrBadDigest
		}
	}
	return nil
}

// allowsFeed reports whether kind in projectID is enabled and not muted (ignoring quiet hours).
func (p Prefs) allowsFeed(kind, projectID string) bool {
	return p.Enabled && p.Types.on(kind) && (projectID == "" || !slices.Contains(p.MutedProjects, projectID))
}

// Allows reports whether an item of kind in project may raise a system notification at now.
func (p Prefs) Allows(kind, projectID string, now time.Time) bool {
	return p.allowsFeed(kind, projectID) && !p.DND.quiet(now)
}

// quiet reports whether now falls in the quiet hours.
func (d DND) quiet(now time.Time) bool {
	_, ok := d.until(now)
	return ok
}

// until reports when the quiet hours covering now end in d.Timezone (false when outside them).
func (d DND) until(now time.Time) (time.Time, bool) {
	loc, err := time.LoadLocation(d.Timezone)
	start, okStart := minuteOf(d.Start)
	end, okEnd := minuteOf(d.End)
	if !d.Enabled || err != nil || !okStart || !okEnd || start == end {
		return time.Time{}, false
	}
	t := now.In(loc)
	m := t.Hour()*60 + t.Minute()
	y, mo, day := t.Date()
	if start < end {
		if m < start || m >= end {
			return time.Time{}, false
		}
		return time.Date(y, mo, day, end/60, end%60, 0, 0, loc), true
	}
	if m >= start {
		return time.Date(y, mo, day+1, end/60, end%60, 0, 0, loc), true
	}
	if m < end {
		return time.Date(y, mo, day, end/60, end%60, 0, 0, loc), true
	}
	return time.Time{}, false
}

// locOf resolves a user's IANA zone, falling back to Asia/Shanghai and UTC.
func locOf(tz string) *time.Location {
	if tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return loc
	}
	return time.UTC
}

// minuteOf parses HH:MM into minutes after midnight.
func minuteOf(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	if err != nil || len(s) != 5 {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// Prefs reads the user's settings (the defaults when they never saved any).
func (e *Engine) Prefs(ctx context.Context, q core.DB, userID string) (Prefs, error) {
	var row struct {
		Enabled       bool
		Types         Types    `gorm:"serializer:json"`
		DND           DND      `gorm:"column:dnd;serializer:json"`
		MutedProjects []string `gorm:"serializer:json"`
		Digest        *Digest  `gorm:"serializer:json"`
	}
	err := store.Raw(ctx, q, `SELECT enabled, types, dnd, muted_projects, digest FROM at_user_notification_prefs WHERE user_id = $1`, userID).
		Take(&row).Error
	if errors.Is(store.MapErr(err), store.ErrNotFound) {
		return DefaultPrefs(), nil
	}
	if err != nil {
		return Prefs{}, err
	}
	if row.MutedProjects == nil {
		row.MutedProjects = []string{}
	}
	p := Prefs{Enabled: row.Enabled, Types: row.Types, DND: row.DND, MutedProjects: row.MutedProjects, Digest: row.Digest}
	return p.filled(DefaultPrefs()), nil // types saved before a kind existed do not name it
}

// SavePrefs stores the user's settings (muting leaves the badge alone: muted projects count).
func (e *Engine) SavePrefs(ctx context.Context, userID string, p Prefs) error {
	if err := p.Check(); err != nil {
		return err
	}
	if p.MutedProjects == nil {
		p.MutedProjects = []string{}
	}
	return e.cs.InTx(ctx, func(tx *core.Tx) error {
		old, err := e.Prefs(ctx, tx, userID)
		if err != nil {
			return err
		}
		p := p.filled(old)
		_, err = store.Exec(ctx, tx, `INSERT INTO at_user_notification_prefs (user_id, enabled, types, dnd, muted_projects, digest, updated_at)
			VALUES ($1, $2, $3::jsonb, $4::jsonb, $5::jsonb, $6::jsonb, now())
			ON CONFLICT (user_id) DO UPDATE SET enabled = EXCLUDED.enabled, types = EXCLUDED.types, dnd = EXCLUDED.dnd,
				muted_projects = EXCLUDED.muted_projects, digest = EXCLUDED.digest, updated_at = now()`, userID, p.Enabled, jsonText(p.Types), jsonText(p.DND), jsonText(p.MutedProjects), jsonText(p.Digest))
		return err
	})
}

// jsonText is v as JSON text (a jsonb argument).
func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
