package browsers

import (
	"context"
	"io"
	"time"

	"github.com/coder/websocket"
)

// Spec is how a container is started (body of PUT /browsers/{id}).
type Spec struct {
	Profile string `json:"profile"` // Profile(project), or '' = in memory, gone with the container
	Lang    string `json:"lang"`
	TZ      string `json:"tz"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Mobile  bool   `json:"mobile"`
	Proxy   string `json:"proxy"` // with its password: never log a Spec
}

// Profile is the name of the profile a project's browser keeps its sign-ins in.
func Profile(projectID string) string { return "p-" + projectID }

// Instance is a running container as the browser service reports it.
type Instance struct {
	ID        string    `json:"id"`
	Phase     string    `json:"phase"` // starting | live | failed
	StartedAt time.Time `json:"started_at"`
	Mem       int64     `json:"mem"` // bytes in use
}

// MaxMessage is the largest CDP message relayed: a full-page snapshot of a long page takes megabytes.
const MaxMessage = 64 << 20

// Service is the browser service (atctl browserd, docs/v2/browser.md §4), one method per action of
// its API. It knows containers by id only: who may use one is checked before. An unknown id is
// ErrNotRunning, a service that is not there or does not answer ErrUnavailable. browserstest.Fake
// stands in for it in tests.
type Service interface {
	// Healthy reports whether browsers can be used at all.
	Healthy(ctx context.Context) error
	// List returns every container, also those the platform no longer knows.
	List(ctx context.Context) ([]Instance, error)
	// Start starts the container, or does nothing when it runs; ErrFull or ErrDiskLow when it has to wait.
	Start(ctx context.Context, id string, s Spec) error
	// Stop ends the container; one that is gone is fine.
	Stop(ctx context.Context, id string) error
	// DeleteProfile removes a stored profile (its browser stopped first); a missing one is fine.
	DeleteProfile(ctx context.Context, profile string) error
	// CDP connects to Chrome's browser-level endpoint; the read limit is MaxMessage.
	CDP(ctx context.Context, id string) (*websocket.Conn, error)
	// Upload copies a file into the container and returns its path there.
	Upload(ctx context.Context, id, name string, r io.Reader) (path string, err error)
	// Download reads a file the page downloaded, by CDP's download guid; ErrNotFound without one.
	Download(ctx context.Context, id, guid string) (io.ReadCloser, error)
	// DeleteDownload removes it.
	DeleteDownload(ctx context.Context, id, guid string) error
}
