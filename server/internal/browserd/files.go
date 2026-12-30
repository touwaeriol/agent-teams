package browserd

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/shim"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// Users that share the socket directory. The control plane owns it; the egress proxy has only its
// group, which may enter it and connect to loopback.sock but not to browserd.sock.
const (
	controlPlaneUID = 65532
	egressUID       = 10002
	sharedGID       = 65532
)

// A browser's directory, mounted in its container at shim.Root:
//
//	egress.sock     made by the egress proxy
//	run/            the container's: cdp.sock
//	files/up/       uploads, read-only for the container
//	files/down/     the container's: downloads by guid
//
// What the container wrote is hostile: it is only opened through os.Root and never followed out.
const (
	uploadDir   = "files/up"
	downloadDir = shim.Downloads

	maxName = 200
)

type dirSpec struct {
	path     string
	uid, gid int
	mode     fs.FileMode
}

func (s *Service) makeDirs(dirs ...dirSpec) error {
	for _, d := range dirs {
		if err := os.MkdirAll(d.path, 0o700); err != nil {
			return err
		}
		if err := s.cfg.Chown(d.path, d.uid, d.gid); err != nil {
			return err
		}
		if err := os.Chmod(d.path, d.mode); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) prepareRoot() error {
	return s.makeDirs(
		dirSpec{s.cfg.Dir, controlPlaneUID, sharedGID, 0o750 | fs.ModeSetgid},
		dirSpec{filepath.Join(s.cfg.Dir, "browsers"), 0, sharedGID, 0o750},
		dirSpec{filepath.Join(s.cfg.Dir, "egress"), egressUID, 0, 0o700},
		dirSpec{filepath.Join(s.cfg.DataDir, "profiles"), 0, 0, 0o700},
		dirSpec{s.trashDir(), 0, 0, 0o700},
	)
}

func (s *Service) prepareBrowser(e *entry) error {
	dir := s.browserDir(e.id)
	dirs := []dirSpec{
		{dir, 0, sharedGID, 0o775},
		{filepath.Join(dir, "run"), BrowserUID, BrowserUID, 0o700},
		{filepath.Join(dir, "files"), 0, 0, 0o755},
		{filepath.Join(dir, uploadDir), 0, 0, 0o755},
		{filepath.Join(dir, downloadDir), BrowserUID, BrowserUID, 0o700},
	}
	if e.profile != "" {
		dirs = append(dirs, dirSpec{s.profileDir(e.profile), BrowserUID, BrowserUID, 0o700})
	}
	return s.makeDirs(dirs...)
}

func (s *Service) browserDir(id string) string {
	return filepath.Join(s.cfg.Dir, "browsers", id)
}

func (s *Service) profileDir(profile string) string {
	return filepath.Join(s.cfg.DataDir, "profiles", profile)
}

func (s *Service) trashDir() string { return filepath.Join(s.cfg.DataDir, "trash") }

// emptyTrash finishes profile deletions that were interrupted.
func (s *Service) emptyTrash() {
	left, _ := os.ReadDir(s.trashDir())
	for _, d := range left {
		if err := os.RemoveAll(filepath.Join(s.trashDir(), d.Name())); err != nil {
			s.log.Warn("could not delete an old profile", "error", err)
		}
	}
}

// diskUsage adds up the files under dirs; what vanishes meanwhile does not count.
func diskUsage(dirs ...string) int64 {
	var total int64
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				total += st.Blocks * 512 // sparse files count what they occupy
			}
			return nil
		})
	}
	return total
}

func (s *Service) upload(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if !s.live(id) {
		return errNotRunning
	}
	name, err := fileName(r.URL.Query().Get("name"))
	if err != nil {
		return err
	}
	folder := path.Join(uploadDir, rand.Text())
	if err := s.saveUpload(id, folder, name, http.MaxBytesReader(w, r.Body, browsers.MaxFile)); err != nil {
		_ = os.RemoveAll(filepath.Join(s.browserDir(id), folder))
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			return errTooLarge
		}
		return err
	}
	return writeJSON(w, browsers.UploadedFile{Path: path.Join(shim.Root, folder, name)})
}

func (s *Service) saveUpload(id, folder, name string, body io.Reader) error {
	root, err := os.OpenRoot(s.browserDir(id))
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Mkdir(folder, 0o755); err != nil {
		return err
	}
	f, err := root.OpenFile(path.Join(folder, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, body)
	return errors.Join(err, f.Close())
}

// fileName keeps the name a page will see, without anything that is a path.
func fileName(name string) (string, error) {
	bad := func(r rune) bool { return r == '/' || r == '\\' || unicode.IsControl(r) }
	if name == "" || name == "." || name == ".." || len(name) > maxName || !utf8.ValidString(name) || strings.ContainsFunc(name, bad) {
		return "", invalid("name: a file name of at most 200 bytes, without slashes")
	}
	return name, nil
}

func (s *Service) download(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if !s.live(id) {
		return errNotRunning
	}
	f, err := s.openIn(id, path.Join(downloadDir, r.PathValue("guid")), os.O_RDONLY|syscall.O_NONBLOCK, fs.FileMode.IsRegular)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	_, _ = io.CopyN(w, f, info.Size())
	return nil
}

func (s *Service) deleteDownload(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if !s.live(id) {
		return errNotRunning
	}
	root, err := os.OpenRoot(s.browserDir(id))
	if err == nil {
		defer root.Close()
		err = root.RemoveAll(path.Join(downloadDir, r.PathValue("guid")))
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return noContent(w, err)
}

// openIn opens something in a browser's directory without following a link the container planted.
func (s *Service) openIn(id, name string, flag int, kind func(fs.FileMode) bool) (*os.File, error) {
	root, err := os.OpenRoot(s.browserDir(id))
	if err != nil {
		return nil, errNotFound
	}
	defer root.Close()
	f, err := root.OpenFile(name, flag, 0)
	if err != nil {
		return nil, errNotFound
	}
	if info, err := f.Stat(); err != nil || !kind(info.Mode()) {
		f.Close()
		return nil, errNotFound
	}
	return f, nil
}

// oPath is O_PATH: a handle on the file itself, which is all connecting to a socket needs.
const oPath = 0x200000

// dialCDP connects to the socket Chrome's debugging port is behind. The handle pins the socket that
// was checked: a link put in its place could lead to docker.sock.
func (s *Service) dialCDP(id string) (net.Conn, error) {
	f, err := s.openIn(id, shim.CDPSocket, oPath, func(m fs.FileMode) bool { return m.Type() == fs.ModeSocket })
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return net.Dial("unix", fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
}
