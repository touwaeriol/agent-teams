package browserd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestDiskLimit(t *testing.T) {
	// nest makes directories one below the other; the whole path is longer than any call accepts.
	nest := func(dir string, depth, name int, file bool) error {
		fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY, 0)
		if err != nil {
			return err
		}
		part := strings.Repeat("d", name)
		for range depth {
			if err := unix.Mkdirat(fd, part, 0o700); err != nil {
				return err
			}
			next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY, 0)
			unix.Close(fd)
			if err != nil {
				return err
			}
			fd = next
		}
		defer unix.Close(fd)
		if !file {
			return nil
		}
		out, err := unix.Openat(fd, "big", unix.O_CREAT|unix.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		f := os.NewFile(uintptr(out), "big")
		_, err = f.Write(make([]byte, 2<<20))
		return errors.Join(err, f.Close())
	}
	for name, c := range map[string]struct {
		over bool
		fill func(dir string) error
	}{
		"little": {false, func(dir string) error { return os.WriteFile(filepath.Join(dir, "x"), make([]byte, 100<<10), 0o600) }},
		"sparse file": {false, func(dir string) error {
			return errors.Join(os.WriteFile(filepath.Join(dir, "x"), nil, 0o600), os.Truncate(filepath.Join(dir, "x"), 1<<40))
		}},
		"big file":                      {true, func(dir string) error { return os.WriteFile(filepath.Join(dir, "x"), make([]byte, 2<<20), 0o600) }},
		"behind a path over 4096 bytes": {true, func(dir string) error { return nest(dir, 20, 250, true) }},
		"empty files": {true, func(dir string) error {
			for i := range 201 {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprint(i)), nil, 0o600); err != nil {
					return err
				}
			}
			return nil
		}},
		"very deep": {true, func(dir string) error { return nest(dir, maxDepth+2, 1, false) }},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, func(c *Config) { c.DiskMB, c.MaxFiles = 1, 200 })
			b.open(t, "br_1", `{"profile":"p-1"}`)
			if err := c.fill(b.profileDir("p-1")); err != nil {
				t.Fatal(err)
			}
			b.measureAll(b.ctx)
			if !c.over {
				if !b.live("br_1") {
					t.Error("closed below the limit")
				}
				return
			}
			eventually(t, "closed over the limit", func() bool { return !b.has("br_1") })
			if q := b.docker.stopped("br_1"); q != "t=0" {
				t.Errorf("it could go on writing: %s", q)
			}
			if code, body := b.do(t, "PUT", "/browsers/br_2", `{"profile":"p-1"}`); code != 507 || !strings.Contains(body, "profile_full") {
				t.Errorf("%d %s", code, body)
			}
			if code, body := b.do(t, "DELETE", "/profiles/p-1", ""); code != 204 || exists(b.profileDir("p-1")) {
				t.Errorf("%d %s", code, body)
			}
		})
	}
}

// fakeSpace is the free space of the volumes; it comes back when gone reports the culprit closed.
func fakeSpace(low space, gone func() bool) func(string) (space, error) {
	return func(string) (space, error) {
		if gone() {
			return space{free: 1 << 40, inodes: 1000, inodesFree: 900}, nil
		}
		return low, nil
	}
}

func TestLowDiskClosesTheCulprit(t *testing.T) {
	for name, c := range map[string]struct {
		low  space
		fill func(t *testing.T, b *bench) // what br_2 does
	}{
		// No walk finds these: Docker's count of written bytes does.
		"deleted files it keeps open": {space{free: 19 << 30, inodes: 1000, inodesFree: 900}, func(_ *testing.T, b *bench) {
			b.docker.write("br_2", 3<<30)
		}},
		"many small files": {space{free: 1 << 40, inodes: 1000, inodesFree: 49}, func(t *testing.T, b *bench) {
			for i := range 50 {
				plantFile(t, filepath.Join(b.browserDir("br_2"), downloadDir, fmt.Sprint(i)))
			}
			b.measureAll(b.ctx)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			for _, id := range []string{"br_1", "br_2", "br_3"} {
				b.open(t, id, `{}`)
				b.docker.write(id, 1<<30)
			}
			b.measureAll(b.ctx)
			b.measureAll(b.ctx)
			c.fill(t, b)
			b.Service.cfg.Statfs = fakeSpace(c.low, func() bool { return !b.has("br_2") })
			b.guardDisk(b.ctx)
			if code, body := b.do(t, "PUT", "/browsers/br_4", `{}`); code != 507 || !strings.Contains(body, "disk_low") {
				t.Errorf("a new browser: %d %s", code, body)
			}
			if code, _ := b.do(t, "PUT", "/browsers/br_1", `{}`); code != 200 {
				t.Errorf("a running browser: %d", code)
			}
			eventually(t, "culprit closed", func() bool { return !b.has("br_2") })
			b.guardDisk(b.ctx)
			if !b.live("br_1") || !b.live("br_3") {
				t.Error("others were closed too")
			}
			b.open(t, "br_4", `{}`)
		})
	}
}

func TestPickVictim(t *testing.T) {
	one := func(id string, before, used usage) *entry {
		return &entry{id: id, before: before, used: used, sampled: true, measured: true}
	}
	const mb = 1 << 20
	big := one("big", usage{bytes: 4000 * mb}, usage{bytes: 4010 * mb, files: 10})
	fast := one("fast", usage{bytes: 1 * mb}, usage{bytes: 300 * mb, files: 20})
	files := one("files", usage{}, usage{bytes: 1 * mb, files: 9000})
	fresh := &entry{id: "fresh", used: usage{bytes: 50 * mb}}
	for name, c := range map[string]struct {
		list    []*entry
		written map[*entry]int64
		short   shortage
		want    *entry
	}{
		"fastest":                    {[]*entry{big, fast, files}, nil, fewBytes, fast},
		"fastest by written bytes":   {[]*entry{big, fast, files}, map[*entry]int64{files: 900 * mb}, fewBytes, files},
		"nobody grows, largest":      {[]*entry{files, big, fresh}, nil, fewBytes, big},
		"measured once has no speed": {[]*entry{fresh, big}, map[*entry]int64{fresh: 90 * mb}, fewBytes, big},
		"inodes":                     {[]*entry{big, fast, files}, map[*entry]int64{big: 9000 * mb}, fewInodes, files},
		"none":                       {nil, nil, fewBytes, nil},
	} {
		if got := pickVictim(c.list, c.written, c.short); got != c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestShortage(t *testing.T) {
	c := Config{MinFreeGB: 20, MinInodesPercent: 5}
	for want, list := range map[shortage][]space{
		enough:    {{20 << 30, 100, 5}, {1 << 40, 0, 0}},
		fewBytes:  {{20<<30 - 1, 100, 90}, {0, 100, 0}},
		fewInodes: {{1 << 40, 1000, 49}},
	} {
		for _, sp := range list {
			if got := c.shortageOf(sp); got != want {
				t.Errorf("%+v: %q, want %q", sp, got, want)
			}
		}
	}
	if sp, err := statfs(t.TempDir()); err != nil || sp.free <= 0 {
		t.Errorf("%+v %v", sp, err)
	}
}

// A measurement that takes forever must not keep the heartbeat and the orphans waiting.
func TestStuckMeasurementStopsNothingElse(t *testing.T) {
	b := newBench(t)
	b.open(t, "br_1", `{}`)
	var stuck atomic.Bool
	b.measure = func(context.Context, ...string) (usage, error) {
		stuck.Store(true)
		<-b.ctx.Done()
		return usage{}, b.ctx.Err()
	}
	b.work.Go(b.keepMeasured)
	eventually(t, "measuring", stuck.Load)
	if err := os.MkdirAll(b.browserDir("br_old"), 0o700); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.lastBeat = time.Now().Add(-b.cfg.Heartbeat)
	b.mu.Unlock()
	b.work.Go(b.keepSwept)
	b.work.Go(b.keepDiskGuarded)
	eventually(t, "all closed", func() bool { return !b.has("br_1") && !exists(b.browserDir("br_old")) })
}

func TestMeasurementHasALimit(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := (Config{DiskMB: 1, MaxFiles: 1}).diskUsage(ctx, t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestWriteSpeedLimit(t *testing.T) {
	b := newBench(t, func(c *Config) { c.DiskDevice, c.WriteMBps = "/dev/sdx", 50 })
	b.open(t, "br_1", `{}`)
	if !strings.Contains(b.docker.created[0], `"BlkioDeviceWriteBps":[{"Path":"/dev/sdx","Rate":52428800}]`) {
		t.Error(b.docker.created[0])
	}
}
