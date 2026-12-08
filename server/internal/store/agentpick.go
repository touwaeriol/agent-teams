package store

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
)

// AgentPick is a project's choice of an agent of the coordinator or lead role (at_projects
// coordinator_pick / lead_pick, #151): an agent id (” = the lead role's agents by load), a model
// (” = the agent's) and an effort (” = the role's).
type AgentPick struct {
	Agent  string `json:"agent" maxLength:"32" doc:"An agent of the role (its id, or a runtime: its first agent), disabled ones included; '' (leads only) = auto, the role's enabled agents by load"`
	Model  string `json:"model" maxLength:"100" doc:"'' = the agent's model, then the built-in default; must be empty with an auto agent"`
	Effort string `json:"effort" enum:",low,medium,high,xhigh,max" doc:"'' = the role's effort"`
}

// Value implements driver.Valuer (jsonb).
func (p AgentPick) Value() (driver.Value, error) { return json.Marshal(p) }

// Scan implements sql.Scanner.
func (p *AgentPick) Scan(v any) error {
	switch b := v.(type) {
	case nil:
		*p = AgentPick{}
		return nil
	case []byte:
		return json.Unmarshal(b, p)
	case string:
		return json.Unmarshal([]byte(b), p)
	}
	return errors.New("agent pick: unexpected type")
}
