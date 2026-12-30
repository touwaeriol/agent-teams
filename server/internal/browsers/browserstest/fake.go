// Package browserstest has an in-memory browser service for tests.
package browserstest

import (
	"bytes"
	"context"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// Fake is a browsers.Service whose containers are map entries. Set the fields before use, later with Set.
type Fake struct {
	Max int // slots; 0 = no limit
	// Forgotten are browsers whose proxy the service lost in a restart: failed until started again.
	Forgotten map[string]bool
	Full      error // what a new start fails with whatever Max says (browsers.ErrDiskLow)
	Down      error // what every call fails with (browsers.ErrUnavailable), nil = up
	// Dial stands in for Chrome: CDP hands out what it returns. nil = ErrUnavailable.
	Dial func(ctx context.Context, id string) (*websocket.Conn, error)

	mu        sync.Mutex
	running   map[string]Container
	profiles  map[string]bool
	downloads map[[2]string][]byte
}

var _ browsers.Service = (*Fake)(nil)

// Container is one started browser.
type Container struct {
	Spec      browsers.Spec
	StartedAt time.Time
	Files     map[string][]byte // uploads by container path
	Starts    int               // how often it was started, running or not
}

// Set changes the fields of a service in use.
func (f *Fake) Set(change func(*Fake)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

// Running returns the container of a browser.
func (f *Fake) Running(id string) (Container, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.running[id]
	return c, ok
}

// HasProfile reports whether a profile is stored.
func (f *Fake) HasProfile(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.profiles[name]
}

// PutDownload makes a page's download available under its guid.
func (f *Fake) PutDownload(id, guid string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.downloads == nil {
		f.downloads = map[[2]string][]byte{}
	}
	f.downloads[[2]string{id, guid}] = data
}

// Healthy implements browsers.Service.
func (f *Fake) Healthy(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Down
}

// List implements browsers.Service.
func (f *Fake) List(context.Context) ([]browsers.Instance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Down != nil {
		return nil, f.Down
	}
	out := []browsers.Instance{}
	for _, id := range slices.Sorted(maps.Keys(f.running)) {
		phase := browsers.PhaseLive
		if f.Forgotten[id] {
			phase = browsers.PhaseFailed
		}
		out = append(out, browsers.Instance{ID: id, Phase: string(phase), StartedAt: f.running[id].StartedAt})
	}
	return out, nil
}

// Start implements browsers.Service.
func (f *Fake) Start(_ context.Context, id string, s browsers.Spec) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Down != nil {
		return f.Down
	}
	if c, ok := f.running[id]; ok {
		if s.Proxy != "" {
			delete(f.Forgotten, id)
		}
		c.Starts++
		f.running[id] = c
		return nil
	}
	if f.Full != nil {
		return f.Full
	}
	if f.Max > 0 && len(f.running) >= f.Max {
		return browsers.ErrFull
	}
	if f.running == nil {
		f.running, f.profiles = map[string]Container{}, map[string]bool{}
	}
	f.running[id] = Container{Spec: s, StartedAt: time.Now(), Files: map[string][]byte{}, Starts: 1}
	if s.Profile != "" {
		f.profiles[s.Profile] = true
	}
	return nil
}

// Stop implements browsers.Service.
func (f *Fake) Stop(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Down != nil {
		return f.Down
	}
	delete(f.running, id)
	maps.DeleteFunc(f.downloads, func(k [2]string, _ []byte) bool { return k[0] == id })
	return nil
}

// DeleteProfile implements browsers.Service.
func (f *Fake) DeleteProfile(_ context.Context, profile string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Down != nil {
		return f.Down
	}
	delete(f.profiles, profile)
	return nil
}

// up fails when the service is down or the browser does not run; the caller holds mu.
func (f *Fake) up(id string) error {
	if f.Down != nil {
		return f.Down
	}
	if _, ok := f.running[id]; !ok || f.Forgotten[id] {
		return browsers.ErrNotRunning
	}
	return nil
}

// CDP implements browsers.Service.
func (f *Fake) CDP(ctx context.Context, id string) (*websocket.Conn, error) {
	f.mu.Lock()
	err, dial := f.up(id), f.Dial
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if dial == nil {
		return nil, browsers.ErrUnavailable
	}
	return dial(ctx, id)
}

// Upload implements browsers.Service.
func (f *Fake) Upload(_ context.Context, id, name string, r io.Reader) (string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.up(id); err != nil {
		return "", err
	}
	path := "/uploads/" + strings.ReplaceAll(name, "/", "_")
	f.running[id].Files[path] = data
	return path, nil
}

// Download implements browsers.Service.
func (f *Fake) Download(_ context.Context, id, guid string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.up(id); err != nil {
		return nil, err
	}
	data, ok := f.downloads[[2]string{id, guid}]
	if !ok {
		return nil, browsers.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

// DeleteDownload implements browsers.Service.
func (f *Fake) DeleteDownload(_ context.Context, id, guid string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.up(id); err != nil {
		return err
	}
	delete(f.downloads, [2]string{id, guid})
	return nil
}
