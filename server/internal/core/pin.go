package core

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// AgentPin is at_employees.pin_agent (#143): the role agent a coordinator or thread lead runs on,
// kept as a snapshot so a disabled agent or one removed from the role still runs. It lasts until
// the next switch (#151): the coordinator's mirrors the project's coordinator_pick; a lead's is
// the user's switch in its thread, or the project's lead_pick given when the thread opened (no
// pin: the lead role's enabled agents by load).
type AgentPin struct {
	store.RoleAgent
	// Effort is the effort it runs with ('' = the role's; the coordinator reads coordinator_pick).
	Effort string    `json:"effort,omitempty"`
	Since  time.Time `json:"since"`
	// Session is the logical session that took the pin ("" = the next one opened takes it).
	Session string `json:"session,omitempty"`
	// From and How are shown on the model_switched card once the switch takes (nil From: no card,
	// e.g. a pin given when the thread or project was created).
	From *ModelRef `json:"from,omitempty"`
	How  string    `json:"how,omitempty"`
	// Carried: the first message of the session about to open already carries the old session
	// (transcript or recap), so opening it asks for no transcript again (cleared when it opens).
	Carried bool `json:"carried,omitempty"`
	// Transcript: a cross-runtime switch is reading the old session's transcript on its node; the
	// employee's messages wait in a hold until session.transcribed or the timeout.
	Transcript *PinTranscript `json:"transcript,omitempty"`
}

// ModelRef is a runtime and model, as the model_switched card shows them.
type ModelRef struct {
	Runtime string `json:"runtime"`
	Model   string `json:"model"`
}

// PinTranscript is a session.transcript on its way: the old session and its node.
type PinTranscript struct {
	ID        string    `json:"id"`
	NodeID    string    `json:"node_id"`
	SessionID string    `json:"session_id"`
	At        time.Time `json:"at"`
}

// Value implements driver.Valuer (NULL for no pin).
func (p *AgentPin) Value() (driver.Value, error) {
	if p == nil {
		return nil, nil
	}
	return json.Marshal(p)
}

// Scan implements sql.Scanner.
func (p *AgentPin) Scan(v any) error {
	switch b := v.(type) {
	case nil:
		return nil
	case []byte:
		return json.Unmarshal(b, p)
	case string:
		return json.Unmarshal([]byte(b), p)
	}
	return errors.New("pin_agent: unexpected type")
}

// Pinned is the agent new sessions run on while pinned: the role copy's agent with the same id
// (its current settings, enabled whatever the role says), else the snapshot.
func (p AgentPin) Pinned(s store.Role) store.RoleAgent {
	a := p.RoleAgent
	for _, x := range s.AgentList() {
		if x.ID == a.ID && x.Runtime == a.Runtime {
			a = x
		}
	}
	a.Enabled = true
	return a
}

// LeadTier reports the tiers that follow their role template and switch with a pin (#143): the
// coordinator and thread leads (a session's employee, Spec.Solo, switches with its own controls).
func LeadTier(tier string) bool { return tier == "coordinator" || tier == "lead" }

// SwitchPending reports a cross-runtime switch that has not taken yet: the pin waits for the
// next session while the employee still records the old runtime (a live old session finishing
// its turn or having its transcript read, or none open yet). The pin's model (e.Model) is not
// the old runtime's then: Model skips it and nothing sends it to the old session.
func (e Employee) SwitchPending() bool {
	return e.PinAgent != nil && e.PinAgent.Session == "" && runtimes.Of(e.PinAgent.Runtime).ID != runtimes.Of(e.Runtime).ID
}

// SetPin stores the employee's pin (nil clears it) and the model it runs with (empty: the agent's).
func SetPin(ctx context.Context, tx *Tx, employeeID string, pin *AgentPin, model string) error {
	return tx.Gorm(ctx).Table("at_employees").Where("id = ?", employeeID).
		Updates(map[string]any{"pin_agent": pin, "model": model}).Error
}

// SavePin stores the pin's state (Session, Transcript…) without touching the model.
func SavePin(ctx context.Context, tx *Tx, employeeID string, pin *AgentPin) error {
	return tx.Gorm(ctx).Table("at_employees").Where("id = ?", employeeID).Update("pin_agent", pin).Error
}

// TranscriptHolder is the employee whose switch waits for transcript id from node nodeID (ErrNotFound when none does).
func TranscriptHolder(ctx context.Context, q DB, id, nodeID string) (Employee, error) {
	var e Employee
	err := employees(ctx, q).Select(employeeCols).
		Where("pin_agent->'transcript'->>'id' = ? AND pin_agent->'transcript'->>'node_id' = ?", id, nodeID).Take(&e).Error
	return e, MapErr(err)
}

// StaleTranscripts are the employees whose transcript was asked for before cutoff.
func StaleTranscripts(ctx context.Context, q DB, cutoff time.Time) ([]string, error) {
	var ids []string
	err := q.Gorm(ctx).Table("at_employees").Where("pin_agent IS NOT NULL AND (pin_agent->'transcript'->>'at')::timestamptz < ?", cutoff).
		Limit(50).Pluck("id", &ids).Error
	return ids, err
}

// ModelContextWindow is the context window (tokens) the user's latest session of that runtime
// running model reported; nil when none did (or model is "": the runtime picks it).
func ModelContextWindow(ctx context.Context, q DB, userID, runtime, model string) (*int, error) {
	if model == "" {
		return nil, nil
	}
	var max []int
	err := q.Gorm(ctx).Raw(`SELECT s.context_max FROM at_agent_sessions s
		JOIN at_employees e ON e.id = s.employee_id JOIN at_projects p ON p.id = e.project_id
		WHERE p.user_id = ? AND s.runtime = ? AND s.controls->>'model' = ? AND s.context_max > 0
		ORDER BY s.opened_at DESC LIMIT 1`, userID, runtime, model).Scan(&max).Error
	if err != nil || len(max) == 0 {
		return nil, err
	}
	return &max[0], nil
}
