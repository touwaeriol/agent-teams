package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Where a project's name came from (at_projects.title_source, 00650): a generated title replaces
// any but a manual one.
const (
	TitleManual    = "manual"
	TitleGenerated = "generated"
	TitleTruncated = "truncated"
	TitleFallback  = "fallback"
)

// Whether the title model is writing a project's title (at_projects.title_state).
const (
	TitleIdle    = "idle"
	TitlePending = "pending"
	TitleFailed  = "failed"
)

// MaxNumbered bounds the names TryNumbered tries: name, "name (2)" … "name (MaxNumbered)".
const MaxNumbered = 50

func titleSource(s string) string {
	if s == "" {
		return TitleManual
	}
	return s
}

// TryNumbered calls try with name, then "name (2)", "name (3)" … while it reports ErrConflict
// (the user already has a project or session of that name), up to MaxNumbered. It returns try's
// last error: ErrConflict when every name was taken.
func TryNumbered(name string, try func(name string) error) error {
	err := try(name)
	for i := 2; i <= MaxNumbered && errors.Is(err, ErrConflict); i++ {
		err = try(fmt.Sprintf("%s (%d)", name, i))
	}
	return err
}

// ErrTitleKept is a generated title not written because the user named the project meanwhile.
var ErrTitleKept = errors.New("title kept: named by the user")

// SetGeneratedTitle writes a title the model made and ends the generation (idle). It only
// replaces a name the user did not type unless force (the user asked for it): ErrTitleKept then;
// ErrConflict when the user has another project of that name.
func (s *Store) SetGeneratedTitle(ctx context.Context, id, name string, force bool) error {
	q := s.g(ctx).Table("at_projects").Where("id = ?", id)
	if !force {
		q = q.Where("title_source <> ?", TitleManual)
	}
	res := q.Updates(map[string]any{"name": name, "title_source": TitleGenerated, "title_state": TitleIdle})
	if res.Error != nil {
		return mapErr(res.Error)
	}
	if res.RowsAffected == 0 {
		return ErrTitleKept
	}
	return nil
}

// TitleOf is what starting a session's title generation needs; ErrNotFound for a project that
// is not a session.
type TitleOf struct {
	UserID      string
	TitleSource string
	TitleState  string
}

// SessionTitle loads a session's title columns (and its owner) without the rest of the project.
func (s *Store) SessionTitle(ctx context.Context, id string) (TitleOf, error) {
	var t TitleOf
	err := s.g(ctx).Table("at_projects").Select("user_id, title_source, title_state").
		Where("id = ? AND kind = ?", id, KindSession).Take(&t).Error
	return t, mapErr(err)
}

// ResetPendingTitles ends generations a stopped process left pending (they would never finish and
// the session could not be claimed again): failed, so the user can ask for a new one. Run at start.
func (s *Store) ResetPendingTitles(ctx context.Context) (int64, error) {
	res := s.g(ctx).Table("at_projects").Where("title_state = ?", TitlePending).Update("title_state", TitleFailed)
	return res.RowsAffected, res.Error
}

// ClaimTitle marks the project's title as being generated; false when a generation already is.
func (s *Store) ClaimTitle(ctx context.Context, id string) (bool, error) {
	res := s.g(ctx).Table("at_projects").Where("id = ? AND title_state <> ?", id, TitlePending).Update("title_state", TitlePending)
	return res.RowsAffected > 0, res.Error
}

// EndTitle ends a generation (idle or failed). Only a pending state is ended: a rename while the
// model was writing already reset it to idle, which a late failure must not turn into failed.
func (s *Store) EndTitle(ctx context.Context, id, state string) error {
	return s.g(ctx).Table("at_projects").Where("id = ? AND title_state = ?", id, TitlePending).Update("title_state", state).Error
}

// ChatLine is a message of a session's conversation, as the title model reads it.
type ChatLine struct {
	Role    string
	Kind    string
	Content string
	Meta    map[string]any `gorm:"serializer:json"`
}

// SessionChat is the first limit messages of the user and of the employee (role user / leader) in
// the project's threads, oldest first; the caller drops cards and notes (titles.Transcript).
func (s *Store) SessionChat(ctx context.Context, projectID string, limit int) ([]ChatLine, error) {
	out := []ChatLine{}
	err := s.g(ctx).Raw(`SELECT m.role, m.kind, m.content, m.meta FROM at_messages m
		JOIN at_threads t ON t.id = m.conversation_id
		WHERE t.project_id = ? AND m.role IN ('user', 'leader') ORDER BY m.id LIMIT ?`, projectID, limit).Scan(&out).Error
	return out, err
}

// AttachmentKinds counts the given attachments of the user that are images and the others.
func (s *Store) AttachmentKinds(ctx context.Context, userID string, ids []string) (images, files int, err error) {
	if len(ids) == 0 {
		return 0, 0, nil
	}
	var types []string
	err = s.g(ctx).Table("at_attachments").Where("user_id = ? AND id IN ?", userID, ids).Pluck("content_type", &types).Error
	for _, t := range types {
		if strings.HasPrefix(t, "image/") {
			images++
		} else {
			files++
		}
	}
	return images, files, err
}

// ProjectByID loads a project whoever owns it (engine callbacks that only hold its id).
func (s *Store) ProjectByID(ctx context.Context, id string) (Project, error) {
	var p Project
	err := s.g(ctx).Table("at_projects p").Select(projectCols).Where("p.id = ?", id).Take(&p).Error
	return p, mapErr(err)
}
