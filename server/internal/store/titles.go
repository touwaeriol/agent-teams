package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Where a project's name came from (at_projects.title_source, 00650): generated = a reply's
// heading, which only replaces a truncated or fallback title.
const (
	TitleManual    = "manual"
	TitleGenerated = "generated"
	TitleTruncated = "truncated"
	TitleFallback  = "fallback"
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

// ErrTitleKept is a reply's title not written: the session's title was typed or already taken from a reply.
var ErrTitleKept = errors.New("title kept")

// SetReplyTitle names a session from a reply's heading (generated) while its title still is the
// first message's (truncated) or the attachments one (fallback), and returns its owner;
// ErrTitleKept otherwise, ErrConflict when the user has another project of that name.
func (s *Store) SetReplyTitle(ctx context.Context, id, name string) (string, error) {
	var owner []string
	err := s.g(ctx).Raw(`UPDATE at_projects SET name = ?, title_source = ?
		WHERE id = ? AND kind = ? AND title_source IN ? RETURNING user_id`,
		name, TitleGenerated, id, KindSession, []string{TitleTruncated, TitleFallback}).Scan(&owner).Error
	if err != nil {
		return "", mapErr(err)
	}
	if len(owner) == 0 {
		return "", ErrTitleKept
	}
	return owner[0], nil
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
