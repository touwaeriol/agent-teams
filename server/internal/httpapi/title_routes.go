package httpapi

import (
	"context"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/titles"
)

// sessionName is a new session's title and where it came from: the one the user typed, else the
// first line of the message, else a fallback naming the attachments (the first # heading of the employee's
// reply may replace the last two, titles.Namer).
func (s *Server) sessionName(ctx context.Context, userID, typed, message string, attachments []string) (string, string) {
	if t := strings.TrimSpace(typed); t != "" {
		return t, store.TitleManual
	}
	if t := titles.Truncated(message); t != "" {
		return t, store.TitleTruncated
	}
	images, files, err := s.store.AttachmentKinds(ctx, userID, attachments)
	if err != nil {
		s.log.Warn("session title: attachment kinds", "err", err)
	}
	return titles.Fallback(images, files), store.TitleFallback
}
