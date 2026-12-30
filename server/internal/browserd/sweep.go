package browserd

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

func (s *Service) keepSwept() {
	tick := time.NewTicker(sweepEvery)
	defer tick.Stop()
	for {
		s.sweep(s.ctx)
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// sweep closes what nobody looks after any more and removes what belongs to no browser.
func (s *Service) sweep(ctx context.Context) {
	s.closeAbandoned()
	list, err := s.refresh(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("could not list the browser containers", "error", err)
		}
		return
	}
	s.reapFailed()
	for _, c := range list {
		if s.has(c.Labels[labelID]) {
			continue
		}
		s.log.Warn("removing a container of no browser", "container", c.ID)
		if err := s.removeContainer(c.ID, 0); err != nil {
			s.log.Error("could not remove it", "container", c.ID, "error", err)
		}
	}
	s.removeStrayDirs()
}

func (s *Service) removeStrayDirs() {
	dir := filepath.Join(s.cfg.Dir, "browsers")
	list, err := os.ReadDir(dir)
	if err != nil {
		s.log.Error("could not list the browser directories", "error", err)
		return
	}
	for _, d := range list {
		trash, err := s.discardStray(d.Name())
		if err != nil {
			s.log.Warn("could not remove a stray directory", "name", d.Name(), "error", err)
		}
		if trash != "" {
			s.work.Go(func() { s.empty(trash) }) // it may hold very many files
		}
	}
}

// discardStray moves the directory of no browser away, under the lock: a browser of the same id may
// open at any time.
func (s *Service) discardStray(name string) (trash string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.browsers[name] != nil {
		return "", nil
	}
	return throwAway(s.browserDir(name), s.strayDir())
}

func (s *Service) closeAbandoned() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.requests > 0 || time.Since(s.lastBeat) < s.cfg.Heartbeat {
		return
	}
	for _, e := range s.browsers {
		s.beginClose(e, "no word from the control plane")
	}
}

func (s *Service) reapFailed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.browsers {
		if e.phase == phaseFailed && time.Since(e.failedAt) >= keepFailed {
			s.beginClose(e, "crashed")
		}
	}
}
