package workflows

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

const cols = `id, name, description, steps, edges, delivery, ci, no_delivery, enabled_by_default, created_at, updated_at`

// List returns the user's flows by name, the built-in templates added first (Seed).
func List(ctx context.Context, db store.DB, userID string) ([]Flow, error) {
	if err := Seed(ctx, db, userID); err != nil {
		return nil, err
	}
	return list(ctx, db, userID)
}

func list(ctx context.Context, db store.DB, userID string) ([]Flow, error) {
	rows, err := store.Query(ctx, db, `SELECT `+cols+` FROM at_workflows WHERE user_id = $1 ORDER BY name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Flow{}
	for rows.Next() {
		w, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// Seed adds the built-in templates to the user's library once (at_users.workflows_seeded_at): a
// new user gets them on the first read, an existing one on the first read after the upgrade, and
// one deleted later does not come back. A template the user added already (a flow with its name
// or its steps) is skipped, and so are those over MaxPerUser. The texts stay the Chinese keys: the
// server has no translations. The user row's lock makes concurrent first reads add them once.
func Seed(ctx context.Context, db store.DB, userID string) error {
	if done, err := seeded(ctx, db, userID, ""); err != nil || done {
		return err
	}
	return store.InTx(ctx, db, func(tx store.DB) error {
		if done, err := seeded(ctx, tx, userID, " FOR UPDATE"); err != nil || done {
			return err
		}
		have, err := list(ctx, tx, userID)
		if err != nil {
			return err
		}
		for _, t := range missing(Templates(), have) {
			d := t.Draft()
			Normalize(&d)
			if _, err := Create(ctx, tx, userID, d); IsProblem(err) {
				break // the library is full
			} else if err != nil {
				return err
			}
		}
		_, err = store.Exec(ctx, tx, `UPDATE at_users SET workflows_seeded_at = now() WHERE id = $1`, userID)
		return err
	})
}

// seeded reports whether the templates were added (true for an unknown user: nothing to add to).
func seeded(ctx context.Context, db store.DB, userID, lock string) (bool, error) {
	var done bool
	err := store.QueryRow(ctx, db, `SELECT workflows_seeded_at IS NOT NULL FROM at_users WHERE id = $1`+lock, userID).Scan(&done)
	if store.IsNoRows(err) {
		return true, nil
	}
	return done, err
}

// missing keeps the templates none of the flows came from (same name, or the same step ids: added
// in another language).
func missing(ts []Template, have []Flow) []Template {
	return slices.DeleteFunc(ts, func(t Template) bool {
		return slices.ContainsFunc(have, func(w Flow) bool {
			return w.Name == t.Name || slices.EqualFunc(w.Steps, t.Steps, func(a, b FlowStep) bool { return a.ID == b.ID })
		})
	})
}

type scanner interface{ Scan(dest ...any) error }

func scan(r scanner) (Flow, error) {
	var w Flow
	var steps, edges []byte
	if err := r.Scan(&w.ID, &w.Name, &w.Description, &steps, &edges, &w.Delivery, &w.CI, &w.NoDelivery, &w.EnabledByDefault, &w.CreatedAt, &w.UpdatedAt); err != nil {
		return w, err
	}
	w.Delivery = core.KnownDelivery(w.Delivery)                     // follow, saved by an image from before 01030 after a rollback
	w.NoDelivery = w.NoDelivery && w.Delivery == core.DeliverReport // 2.2.4 changes only delivery
	if err := json.Unmarshal(steps, &w.Steps); err != nil {
		return w, err
	}
	for i := range w.Steps {
		if w.Steps[i].Kind == legacyMeeting {
			w.Steps[i].Kind = reviewKind
		}
	}
	return w, json.Unmarshal(edges, &w.Edges)
}

// Get returns one of the user's flows.
func Get(ctx context.Context, db store.DB, userID, id string) (Flow, error) {
	w, err := scan(store.QueryRow(ctx, db, `SELECT `+cols+` FROM at_workflows WHERE user_id = $1 AND id = $2`, userID, id))
	if store.IsNoRows(err) {
		return w, ErrNotFound
	}
	return w, err
}

// Create stores a validated draft as a new flow.
func Create(ctx context.Context, db store.DB, userID string, d FlowDraft) (Flow, error) {
	var n int
	if err := store.QueryRow(ctx, db, `SELECT count(*) FROM at_workflows WHERE user_id = $1`, userID).Scan(&n); err != nil {
		return Flow{}, err
	}
	if n >= MaxPerUser {
		return Flow{}, problem(msg.K("最多 {n} 个流程，先删掉不用的"), "n", MaxPerUser)
	}
	steps, edges := encode(d)
	end := d.endingFrom(defaultEnding)
	w, err := scan(store.QueryRow(ctx, db, `INSERT INTO at_workflows (id, user_id, name, description, steps, edges, enabled_by_default, delivery, ci, no_delivery)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING `+cols,
		store.NewID("wf"), userID, d.Name, d.Description, steps, edges, d.OnByDefault(true), end.delivery, end.ci, end.none))
	return w, uniqueName(err, d.Name)
}

// CreateAll stores validated drafts as new flows in one transaction: all or none.
func CreateAll(ctx context.Context, db store.DB, userID string, drafts []FlowDraft) ([]Flow, error) {
	out := make([]Flow, 0, len(drafts))
	err := store.InTx(ctx, db, func(tx store.DB) error {
		for _, d := range drafts {
			w, err := Create(ctx, tx, userID, d)
			if err != nil {
				return err
			}
			out = append(out, w)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Update replaces a flow's content; enabled_by_default and the ending keep what is saved where not given (endingFrom).
func Update(ctx context.Context, db store.DB, userID, id string, d FlowDraft) (Flow, error) {
	old, err := Get(ctx, db, userID, id)
	if err != nil {
		return Flow{}, err
	}
	steps, edges := encode(d)
	end := d.endingFrom(ending{delivery: old.Delivery, ci: old.CI, none: old.NoDelivery})
	w, err := scan(store.QueryRow(ctx, db, `UPDATE at_workflows SET name = $3, description = $4, steps = $5, edges = $6,
		enabled_by_default = $7, delivery = $8, ci = $9, no_delivery = $10, updated_at = now() WHERE user_id = $1 AND id = $2 RETURNING `+cols,
		userID, id, d.Name, d.Description, steps, edges, d.OnByDefault(old.EnabledByDefault), end.delivery, end.ci, end.none))
	if store.IsNoRows(err) {
		return w, ErrNotFound
	}
	return w, uniqueName(err, d.Name)
}

func encode(d FlowDraft) ([]byte, []byte) {
	steps, _ := json.Marshal(d.Steps)
	edges, _ := json.Marshal(d.Edges)
	return steps, edges
}

func uniqueName(err error, name string) error {
	if store.IsUnique(err) {
		return problem(msg.K("已经有叫 {name} 的流程了"), "name", name)
	}
	return err
}

// Delete removes a flow and takes it out of every project's adjustments.
func Delete(ctx context.Context, db store.DB, userID, id string) error {
	tag, err := store.Exec(ctx, db, `DELETE FROM at_workflows WHERE user_id = $1 AND id = $2`, userID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	_, err = store.Exec(ctx, db, `UPDATE at_projects SET workflows_enabled = array_remove(workflows_enabled, $2),
		workflows_disabled = array_remove(workflows_disabled, $2)
		WHERE user_id = $1 AND ($2 = ANY(workflows_enabled) OR $2 = ANY(workflows_disabled))`, userID, id)
	return err
}

// ForProject is the flows a project's leads follow, in list order: those enabled by default
// that the project did not turn off (disabled), and those it turned on (enabled). A flow whose
// default changes reaches every project that did not adjust it.
func ForProject(ctx context.Context, db store.DB, userID string, enabled, disabled []string) ([]Flow, error) {
	flows, err := List(ctx, db, userID)
	if err != nil {
		return nil, err
	}
	return Effective(flows, enabled, disabled), nil
}

// Effective keeps the flows a project with these adjustments follows (see ForProject).
func Effective(flows []Flow, enabled, disabled []string) []Flow {
	return slices.DeleteFunc(slices.Clone(flows), func(w Flow) bool {
		on := w.EnabledByDefault && !slices.Contains(disabled, w.ID) || slices.Contains(enabled, w.ID)
		return !on
	})
}

// LeadSection is the flow section of a thread lead's system prompt ("" without a flow).
func LeadSection(ctx context.Context, db store.DB, userID string, enabled, disabled []string) (string, error) {
	flows, err := ForProject(ctx, db, userID, enabled, disabled)
	if err != nil || len(flows) == 0 {
		return "", err
	}
	team, err := memberTeam(ctx, db, userID)
	if err != nil {
		return "", err
	}
	return RenderTeam(flows, team), nil
}

// memberTeam is the user's member roles: their titles and the ids and runtimes of their enabled
// agents (what a step's agent may name).
func memberTeam(ctx context.Context, db store.DB, userID string) (Team, error) {
	var roles []store.Role
	err := db.Gorm(ctx).Table("at_roles").Select("role", "title", "agents", "runtime", "runtimes", "model").
		Where("user_id = ? AND tier = 'member' AND project_id IS NULL", userID).Find(&roles).Error
	if err != nil {
		return Team{}, err
	}
	team := Team{Titles: map[string]string{}, Agents: map[string]bool{}}
	for _, r := range roles {
		team.Titles[r.Role] = r.Title
		for _, a := range r.EnabledAgents() {
			team.Agents[a.ID], team.Agents[a.Runtime] = true, true
		}
	}
	return team, nil
}
