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
	var measured time.Time
	for {
		s.sweep(s.ctx)
		if time.Since(measured) >= diskEvery {
			s.checkDisk()
			measured = time.Now()
		}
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
		if err := s.removeContainer(c.ID); err != nil {
			s.log.Error("could not remove it", "container", c.ID, "error", err)
		}
	}
	s.removeStrayDirs()
}

func (s *Service) removeStrayDirs() {
	dir := filepath.Join(s.cfg.Dir, "browsers")
	list, err := os.ReadDir(dir) // before looking at the entries: a new browser has its entry first
	if err != nil {
		s.log.Error("could not list the browser directories", "error", err)
		return
	}
	for _, d := range list {
		if s.has(d.Name()) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, d.Name())); err != nil {
			s.log.Warn("could not remove a stray directory", "name", d.Name(), "error", err)
		}
	}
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
		if e.phase == PhaseFailed && time.Since(e.failedAt) >= keepFailed {
			s.beginClose(e, "crashed")
		}
	}
}

// checkDisk measures the live browsers and closes those over the limit: volumes have no quota.
func (s *Service) checkDisk() {
	for _, e := range s.withPhase(PhaseLive) {
		dirs := []string{s.browserDir(e.id)}
		if e.profile != "" {
			dirs = append(dirs, s.profileDir(e.profile))
		}
		used := diskUsage(dirs...)
		s.mu.Lock()
		e.disk = used
		if used > s.cfg.DiskMB<<20 {
			s.beginClose(e, "over the disk limit")
		}
		s.mu.Unlock()
	}
}
