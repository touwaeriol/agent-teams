// Package notify sends system notifications (#135) for what waits on the user: an open card to
// the user (question, approval), a thread whose acceptance waits on them, and a notify_user request.
//
// What is open is kept in at_notification_items, one row per source (source_id), synced with the
// project's waiting state after every change of it (Sync, hooked on core.NotifyProjectWaiting). A
// new item waits CoalesceWindow on a River job (notification_coalesce), so the cards of one turn
// make one notification per conversation (collapse key conv:<id>); the job checks the user's
// preferences (types, muted projects, quiet hours) and the project's delivery.notify_on_ask (questions,
// approvals), emits the user event "notification" and queues
// one notification_deliver job per push device (APNs, Web Push). Once a conversation has nothing
// open any more, its notification is withdrawn the same ways (op dismiss).
package notify

import (
	"context"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/riverqueue/river"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/fanout"
	"github.com/touwaeriol/agent-teams/server/internal/jobs"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Item kinds (at_notification_items.kind and at_feed.kind; Types switches those it names).
const (
	KindQuestion      = core.WaitQuestion
	KindApproval      = core.WaitApproval
	KindAcceptance    = core.WaitAcceptance
	KindAIRequest     = core.WaitAIRequest
	KindMilestoneDone = core.FeedMilestoneDone
	KindObserver      = core.FeedObserver
	KindDigest        = core.FeedDigest
	KindTest          = "test"
)

// Ops of the user event "notification" and of the pushes.
const (
	OpSend    = "send"    // show (or replace) the conversation's notification
	OpDismiss = "dismiss" // withdraw it: nothing is open there any more
	OpBadge   = "badge"   // only the open count changed
)

// EventType is the user event type every notification goes out as (GET /api/events).
const EventType = "notification"

// DefaultCoalesceWindow is how long a new item waits for the rest of its turn's cards.
const DefaultCoalesceWindow = 3 * time.Second

// Notification is the user event "notification" and what a push shows.
type Notification struct {
	Op          string `json:"op"`
	ID          string `json:"id,omitempty"`
	Tag         string `json:"tag"`
	Kind        string `json:"kind,omitempty"`
	Title       string `json:"title,omitempty"`
	Body        string `json:"body,omitempty"`
	URL         string `json:"url,omitempty"`
	ProjectID   string `json:"project_id,omitempty"`
	ThreadNo    *int   `json:"thread_no,omitempty"`
	UnreadTotal int    `json:"unread_total"`
}

// DefaultSweepEvery is how often the notifications job checks due feed pushes, ended quiet hours
// and daily digests.
const DefaultSweepEvery = 30 * time.Second

// Engine runs the notifications.
type Engine struct {
	cs    *core.Store
	st    *store.Store
	jobs  *jobs.Registry
	vault *credvault.Vault
	log   *slog.Logger
	// Fan wakes the notifications job as soon as a pushable feed entry commits (optional).
	Fan *fanout.Hub
	// CoalesceWindow is how long a new item waits before it is notified (tests shorten it).
	CoalesceWindow time.Duration
	// SweepEvery is the default interval of the notifications background job.
	SweepEvery time.Duration
	// Subject is the VAPID contact (mailto:…), from the console's public URL.
	Subject string
	// HTTP sends the pushes (HTTP/2 for APNs).
	HTTP *http.Client
	// APNsHosts overrides the APNs base URL per environment ("production", "sandbox"; tests).
	APNsHosts map[string]string
	Now       func() time.Time
	apnsJWT   tokenCache
	vapidKey  vapidKey
	baselined atomic.Bool
}

// New builds the engine; its River workers join reg (before reg.Build).
func New(cs *core.Store, st *store.Store, reg *jobs.Registry, vault *credvault.Vault, log *slog.Logger) *Engine {
	e := &Engine{cs: cs, st: st, jobs: reg, vault: vault, log: log, CoalesceWindow: DefaultCoalesceWindow,
		SweepEvery: DefaultSweepEvery, Subject: "mailto:noreply@localhost", HTTP: &http.Client{Timeout: 30 * time.Second}, Now: time.Now}
	core.SetFeedClock(cs, func() time.Time { return e.Now() })
	e.stampBaselineCutoff(context.Background())
	river.AddWorker(reg.Workers(), &coalesceWorker{e: e})
	river.AddWorker(reg.Workers(), &deliverWorker{e: e})
	return e
}

// Hints fires when a pushable feed row commits (the notifications job then runs Sweep at once).
func (e *Engine) Hints(ctx context.Context) <-chan struct{} {
	if e.Fan == nil {
		return nil
	}
	hints, cancel := e.Fan.Subscribe(core.FeedPushChannel)
	out := make(chan struct{}, 1)
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case <-hints:
				select {
				case out <- struct{}{}:
				default:
				}
			}
		}
	}()
	return out
}

// emit sends n to the user's open streams.
func emit(ctx context.Context, tx *core.Tx, userID string, n Notification) error {
	_, err := tx.EmitUser(ctx, userID, EventType, n)
	return err
}

// sendNote emits n to the user's open streams and queues push delivery to every active device.
func (e *Engine) sendNote(ctx context.Context, tx *core.Tx, userID string, n Notification, sources []string) error {
	if err := emit(ctx, tx, userID, n); err != nil {
		return err
	}
	return e.queueDevices(ctx, tx, userID, deliverArgs{Action: OpSend, Note: n, Sources: sources})
}
