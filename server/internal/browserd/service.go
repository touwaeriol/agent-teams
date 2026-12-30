package browserd

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/sock"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

const (
	startTimeout  = 60 * time.Second
	saveTime      = 10 * time.Second // for Chrome to write its profile
	removeTimeout = 30 * time.Second
	listTimeout   = 15 * time.Second
	statsTimeout  = 3 * time.Second
	retryDelay    = 5 * time.Second
	readyPoll     = 250 * time.Millisecond

	sweepEvery    = 10 * time.Second // also how often the egress proxy gets its state
	keepFailed    = 5 * time.Minute  // a crashed browser stays listed this long
	shutdownGrace = 15 * time.Second
)

// Service owns the browser containers of one machine.
type Service struct {
	cfg    Config
	docker *docker
	egress *egressClient
	log    *slog.Logger
	ctx    context.Context // ends with the process; work in progress is not tied to a request
	work   sync.WaitGroup

	mu       sync.Mutex
	browsers map[string]*entry
	lastBeat time.Time
	requests int

	short     shortage // while the disk is short of something nothing new starts
	evicted   *entry   // the last browser closed for that
	evictedAt time.Time

	largeMessages chan []byte // the buffers for large CDP messages, all there are
	measure       func(ctx context.Context, dirs ...string) (usage, error)
}

// entry is one browser. Its fields are guarded by Service.mu, except those fixed at creation.
type entry struct {
	id, profile string
	startedAt   time.Time

	phase    string
	proxied  bool   // it must not go out without a proxy
	proxy    string // empty and proxied: lost in a restart
	err      error  // why it did not start
	failedAt time.Time
	kill     bool // it does not get the time to save its profile
	stopped  bool // its container is gone

	used, before      usage         // the last two measurements
	sampled, measured bool          // whether there is one, and two
	largeMessage      chan struct{} // it may hold one buffer for a large CDP message

	cancel  context.CancelFunc
	settled chan struct{} // closed when the start has succeeded or failed
	gone    chan struct{} // closed when nothing of it is left
}

// New takes over the browsers that already run. It fails when Docker does not answer.
func New(ctx context.Context, cfg Config, log *slog.Logger) (*Service, error) {
	if cfg.Chown == nil {
		cfg.Chown = os.Lchown
	}
	if cfg.Statfs == nil {
		cfg.Statfs = statfs
	}
	s := &Service{
		cfg: cfg, docker: newDocker(cfg.DockerSocket), egress: newEgressClient(cfg.Dir), log: log, ctx: ctx,
		browsers: map[string]*entry{}, lastBeat: time.Now(),
		largeMessages: newLargeMessages(), measure: cfg.diskUsage,
	}
	if err := s.prepareRoot(); err != nil {
		return nil, err
	}
	if err := s.adopt(ctx); err != nil {
		return nil, err
	}
	s.emptyTrash()
	s.short = s.readShortage()
	return s, nil
}

// Run serves the interface and looks after the browsers until the context of New ends. The
// containers keep running: the next browserd takes them over.
func (s *Service) Run() error {
	l, err := sock.Listen(Socket(s.cfg.Dir), 0o600)
	if err != nil {
		return err
	}
	if err := s.cfg.Chown(Socket(s.cfg.Dir), controlPlaneUID, 0); err != nil {
		return err
	}
	s.work.Go(s.keepEgress)
	s.work.Go(s.keepSwept)
	s.work.Go(s.keepDiskGuarded)
	s.work.Go(s.keepMeasured)
	err = sock.Serve(s.ctx, l, s.Handler())
	done := make(chan struct{})
	go func() { s.work.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(shutdownGrace):
	}
	return err
}

func (s *Service) containerName(id string) string { return s.cfg.Name + "-" + id }

func (s *Service) containers(ctx context.Context) ([]container, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout) // a stuck Docker must not stop the sweep for good
	defer cancel()
	return s.docker.containers(ctx, labelService+"="+s.cfg.Name)
}

func (s *Service) adopt(ctx context.Context) error {
	list, err := s.containers(ctx)
	if err != nil {
		return err
	}
	settled := make(chan struct{})
	close(settled)
	for _, c := range list {
		id := c.Labels[labelID]
		if !idPattern.MatchString(id) {
			continue // the sweep removes it
		}
		e := &entry{
			id: id, profile: c.Labels[labelProfile], startedAt: time.Unix(c.Created, 0), phase: phaseLive,
			proxied: c.Labels[labelProxied] != "", cancel: func() {}, settled: settled, gone: make(chan struct{}),
			largeMessage: make(chan struct{}, 1),
		}
		if c.State != "running" {
			e.phase, e.failedAt = phaseFailed, time.Now()
		}
		s.browsers[id] = e
	}
	s.log.Info("took over browsers", "count", len(s.browsers))
	return nil
}

// Open starts browser id, or returns it when it is there already. It answers once Chrome does.
func (s *Service) Open(ctx context.Context, id string, spec browsers.Spec) (browsers.Instance, error) {
	if err := validate(spec); err != nil {
		return browsers.Instance{}, err
	}
	for {
		s.mu.Lock()
		e, blocker, err := s.reserve(id, spec)
		s.mu.Unlock()
		if err != nil {
			return browsers.Instance{}, err
		}
		if blocker == nil {
			return s.await(ctx, e, spec.Proxy)
		}
		if err := waitFor(ctx, blocker.gone); err != nil {
			return browsers.Instance{}, err
		}
	}
}

// reserve finds or adds the entry of id under the lock, so that concurrent calls cannot exceed the
// limit or share a profile. A blocker is an entry on its way out that has to be waited for.
func (s *Service) reserve(id string, spec browsers.Spec) (e, blocker *entry, err error) {
	if e = s.browsers[id]; e != nil {
		if s.leaving(e) {
			return nil, e, nil
		}
		return e, nil, nil
	}
	if holder := s.profileHolder(spec.Profile); holder != nil {
		if s.leaving(holder) {
			return nil, holder, nil
		}
		return nil, nil, errProfileBusy
	}
	if s.short != enough {
		return nil, nil, errDiskLow
	}
	used := 0
	for _, other := range s.browsers {
		if other.phase != phaseFailed {
			used++
		}
	}
	if used >= s.cfg.Max {
		return nil, nil, errFull
	}
	ctx, cancel := context.WithTimeout(s.ctx, startTimeout)
	e = &entry{
		id: id, profile: spec.Profile, startedAt: time.Now(), phase: phaseStarting,
		proxied: spec.Proxy != "", proxy: spec.Proxy,
		cancel: cancel, settled: make(chan struct{}), gone: make(chan struct{}),
		largeMessage: make(chan struct{}, 1),
	}
	s.browsers[id] = e
	s.work.Go(func() {
		defer cancel()
		s.start(ctx, e, spec)
	})
	return e, nil, nil
}

// leaving reports that e is being closed; a crashed browser is closed on the way.
func (s *Service) leaving(e *entry) bool {
	if e.phase == phaseFailed {
		s.beginClose(e, "replaced after a crash")
	}
	return e.phase == phaseClosing
}

func (s *Service) profileHolder(profile string) *entry {
	if profile == "" {
		return nil
	}
	for _, e := range s.browsers {
		if e.profile == profile {
			return e
		}
	}
	return nil
}

// await waits for the start of e. A repeated PUT may give back a proxy that a restart lost, but never
// change the way out: only the label made at creation keeps a restart from letting it out directly.
func (s *Service) await(ctx context.Context, e *entry, proxy string) (browsers.Instance, error) {
	if err := waitFor(ctx, e.settled); err != nil {
		return browsers.Instance{}, err
	}
	s.mu.Lock()
	err, restored := e.err, proxy != "" && e.lostProxy()
	if restored {
		e.proxy = proxy
	}
	if err == nil && proxy != "" && e.proxy != proxy {
		err = errProxyFixed
	}
	s.mu.Unlock()
	if err == nil && restored {
		err = s.openEgress(ctx, e.id)
	}
	if err != nil {
		return browsers.Instance{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return e.info(), nil
}

func waitFor(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) start(ctx context.Context, e *entry, spec browsers.Spec) {
	err := s.launch(ctx, e, spec)
	s.mu.Lock()
	defer s.mu.Unlock()
	defer close(e.settled)
	if err == nil && e.phase == phaseStarting {
		e.phase = phaseLive
		s.log.Info("browser started", "browser", e.id, "took", time.Since(e.startedAt).Round(time.Millisecond))
		return
	}
	e.err = startError(err)
	s.log.Warn("browser did not start", "browser", e.id, "error", err)
	s.beginClose(e, "start failed")
}

func startError(err error) error {
	var known *Error
	switch {
	case err == nil:
		return &Error{http.StatusConflict, "closed", "the browser was closed while it started"}
	case errors.As(err, &known):
		return err
	}
	return &Error{http.StatusBadGateway, "start_failed", "the browser did not start; see the log of browserd"}
}

func (s *Service) launch(ctx context.Context, e *entry, spec browsers.Spec) error {
	if e.profile != "" {
		measureCtx, cancel := context.WithTimeout(ctx, measureTimeout)
		_, err := s.measure(measureCtx, s.profileDir(e.profile))
		cancel()
		if errors.Is(err, errOverLimit) {
			return errProfileFull
		}
	}
	if err := s.prepareBrowser(e); err != nil {
		return err
	}
	if err := s.openEgress(ctx, e.id); err != nil {
		return err
	}
	name := s.containerName(e.id)
	if err := s.docker.run(ctx, name, s.cfg.container(e, spec)); err != nil {
		return err
	}
	return s.waitReady(ctx, e.id, name)
}

func (s *Service) waitReady(ctx context.Context, id, name string) error {
	for {
		if _, err := s.cdpPath(ctx, id); err == nil {
			return nil
		}
		running, err := s.docker.running(ctx, name)
		if err != nil {
			return err
		}
		if !running {
			return fmt.Errorf("container %s exited while starting", name)
		}
		if err := sleep(ctx, readyPoll); err != nil {
			return err
		}
	}
}

// Close ends browser id and waits until nothing of it is left; an unknown one is closed already.
func (s *Service) Close(ctx context.Context, id string) error {
	s.mu.Lock()
	e := s.browsers[id]
	if e != nil {
		s.beginClose(e, "requested")
	}
	s.mu.Unlock()
	if e == nil {
		return nil
	}
	return waitFor(ctx, e.gone)
}

// beginClose (under the lock) is the only way an entry leaves.
func (s *Service) beginClose(e *entry, reason string) {
	if e.phase == phaseClosing {
		return
	}
	e.phase = phaseClosing
	e.cancel()
	s.log.Info("closing browser", "browser", e.id, "reason", reason)
	s.work.Go(func() {
		<-e.settled
		s.teardown(e)
	})
}

// beginKill (under the lock) closes a browser that must not write any more.
func (s *Service) beginKill(e *entry, reason string) {
	e.kill = true
	s.beginClose(e, reason)
}

// teardown keeps the entry, and so its place in the limit, until the container is really gone.
func (s *Service) teardown(e *entry) {
	for {
		err := s.removeContainer(s.containerName(e.id), s.grace(e))
		if err == nil {
			break
		}
		s.log.Error("could not remove a browser container", "browser", e.id, "error", err)
		if sleep(s.ctx, retryDelay) != nil {
			return
		}
	}
	s.mu.Lock()
	e.stopped = true
	s.mu.Unlock()
	if _, err := s.syncEgress(s.ctx); err != nil {
		s.log.Warn("egress proxy not updated", "error", err)
	}
	if err := os.RemoveAll(s.browserDir(e.id)); err != nil {
		s.log.Warn("could not delete a browser's files", "browser", e.id, "error", err)
	}
	s.mu.Lock()
	delete(s.browsers, e.id)
	s.mu.Unlock()
	close(e.gone)
}

func (s *Service) grace(e *entry) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.kill {
		return 0
	}
	return saveTime
}

// removeContainer runs to its end even while browserd shuts down.
func (s *Service) removeContainer(name string, grace time.Duration) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), removeTimeout)
	defer cancel()
	return s.docker.remove(ctx, name, grace)
}

// DeleteProfile deletes a saved profile, closing the browser that has it open.
func (s *Service) DeleteProfile(ctx context.Context, profile string) error {
	for {
		blocker, trash, err := s.discard(profile)
		if err != nil {
			return err
		}
		if blocker == nil {
			return os.RemoveAll(trash)
		}
		if err := waitFor(ctx, blocker.gone); err != nil {
			return err
		}
	}
}

// discard moves the profile away under the lock: the deletion itself may take a while.
func (s *Service) discard(profile string) (blocker *entry, trash string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if holder := s.profileHolder(profile); holder != nil {
		s.beginClose(holder, "its profile is deleted")
		return holder, "", nil
	}
	trash, err = throwAway(s.profileDir(profile), s.trashDir())
	return nil, trash, err
}

// throwAway moves path into the directory trash and returns where it is now.
func throwAway(path, trash string) (string, error) {
	to := filepath.Join(trash, rand.Text())
	if err := os.Rename(path, to); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return to, nil
}

// List returns all browsers, checked against Docker, oldest first.
func (s *Service) List(ctx context.Context) ([]browsers.Instance, error) {
	if _, err := s.refresh(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	out := make([]browsers.Instance, 0, len(s.browsers))
	for _, e := range s.browsers {
		if e.phase != phaseClosing {
			out = append(out, e.info())
		}
	}
	s.mu.Unlock()
	slices.SortFunc(out, func(a, b browsers.Instance) int {
		return cmp.Or(a.StartedAt.Compare(b.StartedAt), cmp.Compare(a.ID, b.ID))
	})
	ctx, cancel := context.WithTimeout(ctx, statsTimeout)
	defer cancel()
	var g errgroup.Group
	for i := range out {
		if out[i].Phase == phaseLive {
			g.Go(func() error {
				st, _ := s.docker.stats(ctx, s.containerName(out[i].ID)) // 0 = unknown
				out[i].Mem = st.memory
				return nil
			})
		}
	}
	_ = g.Wait()
	return out, nil
}

func (e *entry) info() browsers.Instance {
	out := browsers.Instance{ID: e.id, Phase: e.phase, StartedAt: e.startedAt.UTC()}
	if e.lostProxy() {
		out.Phase = phaseFailed
	}
	return out
}

// lostProxy: browserd restarted and no longer knows the proxy this browser has to use. Nothing goes
// out, and to the control plane it does not run, until a PUT names the proxy again.
func (e *entry) lostProxy() bool { return e.proxied && e.proxy == "" }

func (s *Service) live(id string) bool { return s.running(id) != nil }

// running returns the browser if it can be used.
func (s *Service) running(id string) *entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.browsers[id]; e != nil && e.phase == phaseLive && !e.lostProxy() {
		return e
	}
	return nil
}

// refresh marks browsers whose container has stopped, and returns the containers it saw.
func (s *Service) refresh(ctx context.Context) ([]container, error) {
	before := s.withPhase(phaseLive) // only these are sure to be in the list
	list, err := s.containers(ctx)
	if err != nil {
		return nil, err
	}
	running := map[string]bool{}
	for _, c := range list {
		if c.State == "running" {
			running[c.Labels[labelID]] = true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range before {
		if !running[e.id] && e.phase == phaseLive {
			e.phase, e.failedAt = phaseFailed, time.Now()
			s.log.Warn("browser stopped by itself", "browser", e.id)
		}
	}
	return list, nil
}

func (s *Service) withPhase(phase string) []*entry {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*entry
	for _, e := range s.browsers {
		if e.phase == phase {
			out = append(out, e)
		}
	}
	return out
}

func (s *Service) has(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.browsers[id] != nil
}

// beat notes that the control plane is there; the returned function ends the request.
func (s *Service) beat() func() {
	s.count(1)
	return func() { s.count(-1) }
}

func (s *Service) count(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests += n
	s.lastBeat = time.Now()
}

// sleep waits for d; it fails when ctx ends first.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
