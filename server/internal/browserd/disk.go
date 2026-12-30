package browserd

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const (
	guardEvery     = 3 * time.Second
	measureEvery   = 10 * time.Second
	measureTimeout = 5 * time.Second
	evictPatience  = 10 * time.Second // how long an evicted browser may take to free its space before the next one goes

	// maxDepth of directories: Chrome stays far below, and every level costs a file handle.
	maxDepth = 100

	// Below these a browser's growth says nothing, and the largest one goes.
	notableBytes = 64 << 20
	notableFiles = 5000
)

// space is what a file system has left.
type space struct {
	free               int64 // bytes
	inodes, inodesFree uint64
}

func statfs(path string) (space, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return space{}, err
	}
	return space{free: int64(st.Bavail) * st.Bsize, inodes: st.Files, inodesFree: st.Ffree}, nil
}

// shortage is what a file system has too little of.
type shortage string

const (
	enough     shortage = ""
	fewBytes   shortage = "space"
	fewInodes  shortage = "inodes"
	bytesPerGB          = 1 << 30
)

func (c Config) shortageOf(sp space) shortage {
	switch {
	case sp.free < c.MinFreeGB*bytesPerGB:
		return fewBytes
	case sp.inodes > 0 && float64(sp.inodesFree)*100 < c.MinInodesPercent*float64(sp.inodes): // btrfs has no inode count
		return fewInodes
	}
	return enough
}

// usage is what one browser takes. written also counts what no walk finds: deleted files it keeps open.
type usage struct{ bytes, files, written int64 }

func (s *Service) keepDiskGuarded() {
	for {
		s.guardDisk(s.ctx)
		if sleep(s.ctx, guardEvery) != nil {
			return
		}
	}
}

func (s *Service) keepMeasured() {
	for {
		s.measureAll(s.ctx)
		if sleep(s.ctx, measureEvery) != nil {
			return
		}
	}
}

// guardDisk is the backstop behind the limit of each browser: while a volume's file system is short
// of space nothing new starts, and the browser that fills it goes.
func (s *Service) guardDisk(ctx context.Context) {
	short := s.readShortage()
	s.mu.Lock()
	if short != s.short {
		s.log.Warn("disk state changed", "short_of", string(short))
	}
	s.short = short
	waiting := s.evicted != nil && s.browsers[s.evicted.id] == s.evicted && time.Since(s.evictedAt) < evictPatience
	s.mu.Unlock()
	if short != enough && !waiting {
		s.evict(ctx, short)
	}
}

// readShortage keeps the last answer when a file system cannot be asked.
func (s *Service) readShortage() shortage {
	for _, dir := range []string{s.cfg.DataDir, s.cfg.Dir} {
		sp, err := s.cfg.Statfs(dir)
		if err != nil {
			s.log.Error("could not read the free space", "dir", dir, "error", err)
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.short
		}
		if short := s.cfg.shortageOf(sp); short != enough {
			return short
		}
	}
	return enough
}

func (s *Service) evict(ctx context.Context, short shortage) {
	list := s.withPhase(phaseLive)
	written := s.written(ctx, list)
	s.mu.Lock()
	defer s.mu.Unlock()
	victim := pickVictim(list, written, short)
	if victim == nil {
		return
	}
	s.evicted, s.evictedAt = victim, time.Now()
	s.beginKill(victim, "the machine is short of disk "+string(short))
}

// pickVictim takes the browser growing fastest, or the largest one when none grows notably.
func pickVictim(list []*entry, written map[*entry]int64, short shortage) *entry {
	var fastest, largest *entry
	var speed, size int64 = notableBytes, -1
	if short == fewInodes {
		speed = notableFiles
	}
	for _, e := range list {
		now := e.used
		now.written = max(now.written, written[e])
		grown, total := e.growth(now, short)
		if grown >= speed {
			fastest, speed = e, grown
		}
		if total > size {
			largest, size = e, total
		}
	}
	if fastest != nil {
		return fastest
	}
	return largest
}

// growth since the measurement before the last one, and the size, of what is short.
func (e *entry) growth(now usage, short shortage) (grown, total int64) {
	if short == fewInodes {
		grown, total = now.files, now.files
	} else {
		total = max(now.bytes, now.written)
	}
	if !e.measured {
		return 0, total
	}
	if short == fewInodes {
		return grown - e.before.files, total
	}
	return max(now.bytes-e.before.bytes, now.written-e.before.written), total
}

// written asks Docker how much each browser has written to disk; one without an answer is left out.
func (s *Service) written(ctx context.Context, list []*entry) map[*entry]int64 {
	ctx, cancel := context.WithTimeout(ctx, statsTimeout)
	defer cancel()
	out := map[*entry]int64{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, e := range list {
		wg.Go(func() {
			st, err := s.docker.stats(ctx, s.containerName(e.id))
			if err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			out[e] = st.written
		})
	}
	wg.Wait()
	return out
}

// measureAll measures the live browsers and closes those over their limit: volumes have no quota.
func (s *Service) measureAll(ctx context.Context) {
	list := s.withPhase(phaseLive)
	written := s.written(ctx, list)
	ctx, cancel := context.WithTimeout(ctx, measureTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for _, e := range list {
		wg.Go(func() {
			dirs := []string{s.browserDir(e.id)}
			if e.profile != "" {
				dirs = append(dirs, s.profileDir(e.profile))
			}
			u, err := s.measure(ctx, dirs...)
			u.written = written[e]
			s.measuredAs(e, u, err)
		})
	}
	wg.Wait()
}

func (s *Service) measuredAs(e *entry, u usage, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case errors.Is(err, errOverLimit):
		s.beginKill(e, "over the disk limit")
	case err != nil:
		s.log.Warn("could not measure a browser", "browser", e.id, "error", err)
	default:
		u.written = max(u.written, e.used.written)
		e.before, e.measured, e.used = e.used, e.sampled, u
		e.sampled = true
	}
}

var errOverLimit = errors.New("over the disk limit")

// diskUsage adds up what is under dirs. It fails with errOverLimit as soon as that is too much, and
// with the context's error when it takes too long.
func (c Config) diskUsage(ctx context.Context, dirs ...string) (usage, error) {
	m := meter{ctx: ctx, maxBytes: c.DiskMB << 20, maxFiles: c.MaxFiles}
	for _, dir := range dirs {
		if err := m.dir(unix.AT_FDCWD, dir, 0); err != nil {
			return m.used, err
		}
	}
	return m.used, nil
}

// meter walks by file handles: a path a browser made can be longer than any call accepts.
type meter struct {
	ctx                context.Context
	maxBytes, maxFiles int64
	used               usage
}

func (m *meter) dir(parent int, name string, depth int) error {
	if depth > maxDepth {
		return errOverLimit
	}
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.ELOOP) {
		return nil // gone or replaced meanwhile
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "directory")
	defer f.Close()
	for {
		if err := m.ctx.Err(); err != nil {
			return err
		}
		names, err := f.Readdirnames(256)
		for _, name := range names {
			if err := m.entry(fd, name, depth); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (m *meter) entry(dir int, name string, depth int) error {
	var st unix.Stat_t
	if err := unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return nil // gone meanwhile
	}
	m.used.files++
	m.used.bytes += st.Blocks * 512 // sparse files count what they occupy
	if m.used.files > m.maxFiles || m.used.bytes > m.maxBytes {
		return errOverLimit
	}
	if st.Mode&unix.S_IFMT == unix.S_IFDIR {
		return m.dir(dir, name, depth+1)
	}
	return nil
}
