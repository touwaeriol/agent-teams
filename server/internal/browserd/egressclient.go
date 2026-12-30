package browserd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/egress"
	"github.com/touwaeriol/agent-teams/server/internal/browserd/sock"
)

const egressTimeout = 10 * time.Second

type egressClient struct {
	http *http.Client
	mu   sync.Mutex // one update at a time, so that an older state never overwrites a newer one
}

func newEgressClient(dir string) *egressClient {
	return &egressClient{http: sock.Client(egress.ControlSocket(dir))}
}

func (c *egressClient) put(ctx context.Context, st egress.State) (egress.Result, error) {
	var res egress.Result
	raw, err := json.Marshal(st)
	if err != nil {
		return res, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, "http://egress/state", bytes.NewReader(raw))
	if err != nil {
		return res, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return res, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return res, fmt.Errorf("egress proxy answered %d", resp.StatusCode)
	}
	return res, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&res)
}

// syncEgress gives the egress proxy its whole state. When Docker's networks cannot be read it is
// told so, and denies everything.
func (s *Service) syncEgress(ctx context.Context) (egress.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, egressTimeout)
	defer cancel()
	s.egress.mu.Lock()
	defer s.egress.mu.Unlock()
	readCtx, done := context.WithTimeout(ctx, egressTimeout/2)
	nets, err := s.docker.networks(readCtx)
	done()
	if err != nil && ctx.Err() == nil {
		s.log.Error("could not read the Docker networks, browsers are cut off", "error", err)
	}
	return s.egress.put(ctx, egress.State{Networks: nets, NetworksOK: err == nil, Browsers: s.egressBrowsers()})
}

func (s *Service) egressBrowsers() []egress.Browser {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := []egress.Browser{}
	for _, e := range s.browsers {
		if !e.stopped {
			list = append(list, egress.Browser{ID: e.id, Proxy: e.proxy, Blocked: e.proxied && e.proxy == ""})
		}
	}
	return list
}

// openEgress makes sure browser id has its way out.
func (s *Service) openEgress(ctx context.Context, id string) error {
	res, err := s.syncEgress(ctx)
	if err != nil {
		return fmt.Errorf("egress proxy: %w", err)
	}
	if msg := res.Errors[id]; msg != "" {
		return fmt.Errorf("egress proxy: %s", msg)
	}
	return nil
}

// keepEgress repeats the state regularly (the proxy may have restarted) and at once when a Docker
// network changes.
func (s *Service) keepEgress() {
	changed := make(chan struct{}, 1)
	s.work.Go(func() { s.watchNetworks(changed) })
	tick := time.NewTicker(sweepEvery)
	defer tick.Stop()
	for {
		res, err := s.syncEgress(s.ctx)
		if err != nil && s.ctx.Err() == nil {
			s.log.Warn("egress proxy not updated", "error", err)
		}
		for id, msg := range res.Errors {
			if s.live(id) { // one that is starting may not have its directory yet
				s.log.Error("browser has no way out", "browser", id, "error", msg)
			}
		}
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		case <-changed:
		}
	}
}

func (s *Service) watchNetworks(changed chan<- struct{}) {
	for s.ctx.Err() == nil {
		err := s.docker.watchNetworks(s.ctx, func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
		if s.ctx.Err() == nil {
			s.log.Warn("Docker event stream ended", "error", err)
		}
		_ = sleep(s.ctx, time.Second)
	}
}
