package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/icon"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// ErrNotFound is returned for a skill that does not exist or is not the user's.
var ErrNotFound = errors.New("skill not found")

// MaxPerRole caps how many skills one role may load; MaxBundleBytes caps their total
// size so session.open stays well under the 4 MiB frame limit.
const (
	MaxPerRole     = 16
	MaxBundleBytes = 2 << 20
)

// List returns the shipped built-in skills, the admin-created built-ins (user_id NULL) whose
// name the user does not use, and the user's own uploads.
func List(ctx context.Context, db store.DB, userID string) ([]Skill, error) {
	rows, err := store.Query(ctx, db, `SELECT id, name, description, size, jsonb_array_length(files), icon, user_id IS NULL FROM at_skills s
		WHERE user_id = $1 OR (user_id IS NULL
			AND NOT EXISTS (SELECT 1 FROM at_skills o WHERE o.user_id = $1 AND o.name = s.name))
		ORDER BY user_id IS NOT NULL, name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := Builtin()
	for rows.Next() {
		var s Skill
		if err := rows.Scan(&s.ID, &s.Name, &s.Description, &s.Size, &s.FileCount, &s.Icon, &s.Builtin); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// Names is the set of skill names a user's roles may use.
func Names(ctx context.Context, db store.DB, userID string) (map[string]bool, error) {
	list, err := List(ctx, db, userID)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, s := range list {
		out[s.Name] = true
	}
	return out, nil
}

// Create validates and stores an uploaded skill: the user's own, or a platform built-in every
// user may tick when userID is "" (admins only). Uploading a name again replaces its files and
// keeps its id and icon.
func Create(ctx context.Context, db store.DB, userID string, files []File) (Skill, error) {
	s, err := Parse(files)
	if err != nil {
		return Skill{}, err
	}
	if err := checkName(ctx, db, userID, s.Name); err != nil {
		return Skill{}, err
	}
	raw, _ := json.Marshal(s.Files)
	target := "(user_id, name)"
	if userID == "" {
		target = "(name) WHERE user_id IS NULL"
	}
	s.Builtin = userID == ""
	err = store.QueryRow(ctx, db, `INSERT INTO at_skills (id, user_id, name, description, files, size) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT `+target+` DO UPDATE SET description = EXCLUDED.description, files = EXCLUDED.files, size = EXCLUDED.size
		RETURNING id, icon`, store.NewID("sk"), ownerArg(userID), s.Name, s.Description, raw, s.Size).Scan(&s.ID, &s.Icon)
	return s, err
}

// Files is one skill's files as the user sees it (a shipped built-in, an admin built-in, or their own).
func Files(ctx context.Context, db store.DB, userID, name string) ([]File, error) {
	s, err := load(ctx, db, userID, name)
	return s.Files, err
}

// SetIcon changes the icon of one of the user's skills ("" for an admin built-in when userID is "").
func SetIcon(ctx context.Context, db store.DB, userID, id, img string) error {
	if err := icon.Check(img); err != nil {
		return err
	}
	tag, err := store.Exec(ctx, db, `UPDATE at_skills SET icon = $3 WHERE id = $1 AND user_id IS NOT DISTINCT FROM $2`, id, ownerArg(userID), img)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// checkName keeps uploads off the names of shipped built-ins, and user uploads off the
// names of admin built-ins.
func checkName(ctx context.Context, db store.DB, userID, name string) error {
	if _, ok := builtin(name); ok {
		return problem("{name} 是内置技能的名字，请在 SKILL.md 里换一个 name", "name", name)
	}
	if userID == "" {
		return nil
	}
	var n int64
	err := db.Gorm(ctx).Table("at_skills").Where("user_id IS NULL AND name = ?", name).Count(&n).Error
	if err == nil && n > 0 {
		return problem("{name} 是内置技能的名字，请在 SKILL.md 里换一个 name", "name", name)
	}
	return err
}

func ownerArg(userID string) any {
	if userID == "" {
		return nil
	}
	return userID
}

// Delete removes an uploaded skill and takes it off the roles that used it: the user's own
// roles, or for an admin built-in (userID "") every role whose user has no own skill of that name.
func Delete(ctx context.Context, db store.DB, userID, id string) error {
	var name string
	err := store.QueryRow(ctx, db, `DELETE FROM at_skills WHERE id = $1 AND user_id IS NOT DISTINCT FROM $2 RETURNING name`,
		id, ownerArg(userID)).Scan(&name)
	if store.IsNoRows(err) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	_, err = store.Exec(ctx, db, `UPDATE at_roles r SET skills = array_remove(r.skills, $2), updated_at = now()
		WHERE ($1::text IS NULL OR r.user_id = $1) AND $2 = ANY(r.skills)
			AND ($1::text IS NOT NULL OR NOT EXISTS (SELECT 1 FROM at_skills o WHERE o.user_id = r.user_id AND o.name = $2))`,
		ownerArg(userID), name)
	return err
}

// Bundles loads the named skills for session.open; unknown names (deleted since) are skipped.
func Bundles(ctx context.Context, db store.DB, userID string, names []string) ([]protocol.SkillBundle, error) {
	out := []protocol.SkillBundle{}
	total := 0
	for _, name := range dedupe(names) {
		s, err := load(ctx, db, userID, name)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if total += sizeOf(s.Files); total > MaxBundleBytes || len(out) == MaxPerRole {
			break
		}
		out = append(out, bundle(s))
	}
	return out, nil
}

func load(ctx context.Context, db store.DB, userID, name string) (Skill, error) {
	if s, ok := builtin(name); ok {
		return s, nil
	}
	var row struct {
		ID, Description string
		Files           []byte
		Builtin         bool
	}
	err := db.Gorm(ctx).Table("at_skills").Select("id, description, files, user_id IS NULL AS builtin").
		Where("name = ? AND (user_id = ? OR user_id IS NULL)", name, userID).Order("user_id IS NULL").Take(&row).Error
	s := Skill{Name: name, ID: row.ID, Description: row.Description, Builtin: row.Builtin}
	if store.IsNoRows(err) {
		return s, ErrNotFound
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(row.Files, &s.Files)
}

func bundle(s Skill) protocol.SkillBundle {
	b := protocol.SkillBundle{Name: s.Name, Files: make([]protocol.SkillFile, len(s.Files))}
	for i, f := range s.Files {
		b.Files[i] = protocol.SkillFile{Path: f.Path, Content: f.Content}
	}
	return b
}

// Instructions renders skills as text for runtimes without skill loading (Codex): each
// SKILL.md in full, plus the list of its other files.
func Instructions(bundles []protocol.SkillBundle) string {
	if len(bundles) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n# Skills\n\nFollow the matching skill when a task calls for it.\n")
	for _, s := range bundles {
		fmt.Fprintf(&b, "\n## Skill: %s\n\n", s.Name)
		for _, f := range s.Files {
			if f.Path == EntryFile {
				b.WriteString(strings.TrimSpace(f.Content))
				b.WriteString("\n")
			}
		}
		for _, f := range s.Files {
			if f.Path != EntryFile {
				fmt.Fprintf(&b, "\n### %s/%s\n\n%s\n", s.Name, f.Path, strings.TrimSpace(f.Content))
			}
		}
	}
	return b.String()
}

func sizeOf(files []File) int {
	n := 0
	for _, f := range files {
		n += len(f.Content)
	}
	return n
}

func dedupe(names []string) []string {
	out := []string{}
	for _, n := range names {
		if n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}
