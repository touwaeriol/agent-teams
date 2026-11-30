package titles

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"

	"github.com/touwaeriol/agent-teams/server/internal/auth"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Notifier pushes the project event the sidebar and the session page follow.
type Notifier interface {
	User(ctx context.Context, userID, typ string, payload any)
}

// Generator writes sessions' titles in the background. A failure is only logged and shown as
// title_state failed: the session never depends on it.
type Generator struct {
	Store  *store.Store
	Box    *auth.SecretBox
	Events Notifier
	HTTP   *http.Client // nil = a client with Timeout
	Log    *slog.Logger
	runs   sync.WaitGroup
}

// chatLines is how many messages of the conversation the model reads.
const chatLines = 6

var (
	// ErrNotConfigured: the admin has not set a title model up (or its key no longer unseals).
	ErrNotConfigured = msg.Err("管理员还没有配置标题模型")
	// ErrNotSession: only sessions get generated titles (#82 D5).
	ErrNotSession = msg.Err("只有普通会话可以生成标题")
	errNoText     = errors.New("no words to name the session from")
)

// Kick starts a generation when the session's title still comes from from: truncated once its
// first message is in, fallback (attachments only) once the employee has replied. Nothing happens
// without a configured model, for a project, a title the user typed or a generation that failed.
func (g *Generator) Kick(projectID, from string) {
	ctx := context.Background()
	s, key, err := g.model(ctx)
	if err != nil {
		return
	}
	t, err := g.Store.SessionTitle(ctx, projectID)
	if err != nil || t.TitleSource != from || t.TitleState != store.TitleIdle {
		return
	}
	if from == store.TitleFallback && !g.replied(ctx, projectID) {
		return
	}
	g.start(ctx, projectID, t.UserID, s, key, false)
}

// Regenerate writes a new title even over one the user typed (the session menu's 用模型重新生成标题):
// the project comes back pending and the result follows as a project event.
func (g *Generator) Regenerate(ctx context.Context, p store.Project) (store.Project, error) {
	if !p.Session() {
		return p, ErrNotSession
	}
	s, key, err := g.model(ctx)
	if err != nil {
		return p, err
	}
	g.start(ctx, p.ID, p.UserID, s, key, true)
	p.TitleState = store.TitlePending
	return p, nil
}

// Wait returns once the generations started so far are over (tests, shutdown).
func (g *Generator) Wait() { g.runs.Wait() }

// Configured reports whether a title model is set up and its key unseals.
func (g *Generator) Configured(ctx context.Context) bool {
	_, _, err := g.model(ctx)
	return err == nil
}

func (g *Generator) start(ctx context.Context, projectID, userID string, s Settings, key string, force bool) {
	claimed, err := g.Store.ClaimTitle(ctx, projectID)
	if err != nil {
		g.Log.Warn("title: claim", "project", projectID, "err", err)
	}
	if !claimed {
		return
	}
	g.notify(ctx, userID, projectID)
	g.runs.Add(1)
	go func() {
		defer g.runs.Done()
		g.run(projectID, userID, s, key, force)
	}()
}

// Recover ends the generations a previous process left pending (store.ResetPendingTitles).
func (g *Generator) Recover(ctx context.Context) {
	n, err := g.Store.ResetPendingTitles(ctx)
	if err != nil {
		g.Log.Warn("title: reset pending", "err", err)
	} else if n > 0 {
		g.Log.Info("title: generations left pending by a restart marked failed", "count", n)
	}
}

// run generates and writes the title, then ends the generation: idle when written (or kept
// because the user named the session meanwhile), failed otherwise.
func (g *Generator) run(projectID, userID string, s Settings, key string, force bool) {
	ctx, cancel := context.WithTimeout(context.Background(), Timeout)
	defer cancel()
	err := g.generate(ctx, projectID, s, key, force)
	bg := context.WithoutCancel(ctx)
	if err != nil {
		state := store.TitleIdle
		if !errors.Is(err, store.ErrTitleKept) {
			g.Log.Warn("title: generation failed", "project", projectID, "err", err)
			state = store.TitleFailed
		}
		if err := g.Store.SetTitleState(bg, projectID, state); err != nil {
			g.Log.Warn("title: end", "project", projectID, "err", err)
		}
	}
	g.notify(bg, userID, projectID)
}

func (g *Generator) generate(ctx context.Context, projectID string, s Settings, key string, force bool) error {
	lines, err := g.Store.SessionChat(ctx, projectID, chatLines)
	if err != nil {
		return err
	}
	text, _ := Transcript(lines)
	if text == "" {
		return errNoText
	}
	raw, err := Complete(ctx, g.client(), s, key, text)
	if err != nil {
		return err
	}
	title := Tidy(raw)
	if title == "" {
		return errors.New("the model answered no title")
	}
	return store.TryNumbered(title, func(name string) error {
		return g.Store.SetGeneratedTitle(ctx, projectID, name, force)
	})
}

// replied reports whether the session's employee has answered (the fallback waits for it).
func (g *Generator) replied(ctx context.Context, projectID string) bool {
	lines, err := g.Store.SessionChat(ctx, projectID, chatLines)
	if err != nil {
		return false
	}
	_, ok := Transcript(lines)
	return ok
}

// model is the configured title model and its key; ErrNotConfigured when there is none.
func (g *Generator) model(ctx context.Context) (Settings, string, error) {
	s, err := Load(ctx, g.Store)
	if err != nil || !s.Configured() || g.Box == nil {
		return s, "", ErrNotConfigured
	}
	key, err := g.Box.Open(s.SealedKey)
	if err != nil {
		g.Log.Warn("title: the model key does not unseal", "err", err)
		return s, "", ErrNotConfigured
	}
	return s, key, nil
}

// Load reads the admin's title model settings (zero when never saved).
func Load(ctx context.Context, st *store.Store) (Settings, error) {
	var s Settings
	_, err := st.Setting(ctx, SettingKey, &s)
	return s, err
}

func (g *Generator) notify(ctx context.Context, userID, projectID string) {
	if g.Events != nil {
		g.Events.User(ctx, userID, "project", map[string]any{"project_id": projectID, "op": "update"})
	}
}

var defaultHTTP = &http.Client{Timeout: Timeout}

func (g *Generator) client() *http.Client {
	if g.HTTP != nil {
		return g.HTTP
	}
	return defaultHTTP
}
