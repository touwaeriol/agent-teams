package notify

import (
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
	}
	return true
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
}

// DefaultPrefs are the settings of a user who never changed them (the table's defaults).
func DefaultPrefs() Prefs {
	return Prefs{Enabled: true, Types: Types{Question: true, Approval: true, Acceptance: true, AIRequest: true},
		DND: DND{Start: "23:00", End: "08:00", Timezone: "Asia/Shanghai"}, MutedProjects: []string{}}
}

// ErrBadPrefs is a quiet-hours setting that does not parse.
var ErrBadPrefs = msg.Err("免打扰时间要写成 HH:MM，时区要是有效的 IANA 时区")

// Check validates the quiet hours.
func (p Prefs) Check() error {
	_, okStart := minuteOf(p.DND.Start)
	_, okEnd := minuteOf(p.DND.End)
	if _, err := time.LoadLocation(p.DND.Timezone); err != nil || p.DND.Timezone == "" || !okStart || !okEnd {
		return ErrBadPrefs
	}
	return nil
}

// Allows reports whether an item of kind in project may raise a system notification at now.
func (p Prefs) Allows(kind, projectID string, now time.Time) bool {
	return p.Enabled && p.Types.on(kind) && !slices.Contains(p.MutedProjects, projectID) && !p.DND.quiet(now)
}

// quiet reports whether now falls in the quiet hours.
func (d DND) quiet(now time.Time) bool {
	loc, err := time.LoadLocation(d.Timezone)
	start, okStart := minuteOf(d.Start)
	end, okEnd := minuteOf(d.End)
	if !d.Enabled || err != nil || !okStart || !okEnd || start == end {
		return false
	}
	t := now.In(loc)
	m := t.Hour()*60 + t.Minute()
	if start < end {
		return m >= start && m < end
	}
	return m >= start || m < end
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
	}
	err := store.Raw(ctx, q, `SELECT enabled, types, dnd, muted_projects FROM at_user_notification_prefs WHERE user_id = $1`, userID).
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
	return Prefs{Enabled: row.Enabled, Types: row.Types, DND: row.DND, MutedProjects: row.MutedProjects}, nil
}

// SavePrefs stores the user's settings and syncs the badge (muting changes the open count).
func (e *Engine) SavePrefs(ctx context.Context, userID string, p Prefs) error {
	if err := p.Check(); err != nil {
		return err
	}
	if p.MutedProjects == nil {
		p.MutedProjects = []string{}
	}
	return e.cs.InTx(ctx, func(tx *core.Tx) error {
		_, err := store.Exec(ctx, tx, `INSERT INTO at_user_notification_prefs (user_id, enabled, types, dnd, muted_projects, updated_at)
			VALUES ($1, $2, $3::jsonb, $4::jsonb, $5::jsonb, now())
			ON CONFLICT (user_id) DO UPDATE SET enabled = EXCLUDED.enabled, types = EXCLUDED.types, dnd = EXCLUDED.dnd,
				muted_projects = EXCLUDED.muted_projects, updated_at = now()`, userID, p.Enabled, jsonText(p.Types), jsonText(p.DND), jsonText(p.MutedProjects))
		if err != nil {
			return err
		}
		total, err := unreadTotal(ctx, tx, userID)
		if err != nil {
			return err
		}
		return emit(ctx, tx, userID, Notification{Op: OpBadge, Tag: "badge", UnreadTotal: total})
	})
}

// jsonText is v as JSON text (a jsonb argument).
func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
