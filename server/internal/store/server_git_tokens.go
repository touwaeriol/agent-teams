package store

import (
	"context"
	"time"
)

// ServerGitToken is a row of at_server_git_tokens: a short-lived GitHub App token the platform
// installed on a remote server for a member session (server_git_access).
type ServerGitToken struct {
	ID          string
	UserID      string
	ProjectID   string
	SessionID   string
	Employee    string
	ServerID    string
	ServerName  string
	Repo        string
	Write       bool
	Path        string
	TokenSealed string
	ExpiresAt   time.Time
	CleanedAt   *time.Time
	CleanError  string
	CreatedAt   time.Time
}

// TableName maps ServerGitToken to at_server_git_tokens.
func (ServerGitToken) TableName() string { return "at_server_git_tokens" }

// InsertServerGitToken records a token before it is written to the server (so a crash still
// leaves it to revoke).
func (s *Store) InsertServerGitToken(ctx context.Context, t ServerGitToken) error {
	return mapErr(s.g(ctx).Omit("created_at", "cleaned_at").Create(&t).Error)
}

// SetServerGitTokenPath records where the token was written on the server.
func (s *Store) SetServerGitTokenPath(ctx context.Context, id, path string) error {
	return mapErr(s.g(ctx).Model(&ServerGitToken{}).Where("id = ?", id).Update("path", path).Error)
}

// DueServerGitTokens lists tokens to clean up: expired, or of a session that ended, oldest first.
func (s *Store) DueServerGitTokens(ctx context.Context, now time.Time, limit int) ([]ServerGitToken, error) {
	var out []ServerGitToken
	err := s.g(ctx).Where(`cleaned_at IS NULL AND (expires_at <= ? OR NOT EXISTS (
		SELECT 1 FROM at_agent_sessions a WHERE a.id = at_server_git_tokens.session_id AND a.state NOT IN ('closed', 'crashed')))`, now).
		Order("expires_at").Limit(limit).Find(&out).Error
	return out, mapErr(err)
}

// FinishServerGitToken marks a token cleaned up (revoked, file removed or given up on) and forgets
// it; cleanErr is what failed on the server, if anything.
func (s *Store) FinishServerGitToken(ctx context.Context, id, cleanErr string, now time.Time) error {
	return mapErr(s.g(ctx).Model(&ServerGitToken{}).Where("id = ?", id).
		Updates(map[string]any{"cleaned_at": now, "clean_error": cleanErr, "token_sealed": ""}).Error)
}
