// Package browserd generates and isolates the cloud browsers (`atctl browserd`). It is the only
// process with the Docker socket and is reached over a unix socket by the control plane alone; the
// interface is browsers.Service, docs/v2/browser.md §4.
package browserd

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"regexp"

	"github.com/touwaeriol/agent-teams/server/internal/browserd/egress"
	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// Socket is where browserd listens inside the shared directory.
func Socket(dir string) string { return filepath.Join(dir, "browserd.sock") }

// Phases of a browser. One that is closing is no longer reported.
const (
	phaseStarting = string(browsers.PhaseStarting)
	phaseLive     = string(browsers.PhaseLive)
	phaseFailed   = string(browsers.PhaseFailed)
	phaseClosing  = "closing"
)

// Error is an answer of the interface: {"code": ..., "detail": ...}.
type Error struct {
	Status int    `json:"-"`
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Detail }

var (
	errFull        = &Error{http.StatusConflict, "full", "all browsers are in use"}
	errProfileBusy = &Error{http.StatusConflict, "profile_busy", "another browser has this profile open"}
	errProfileFull = &Error{http.StatusInsufficientStorage, "profile_full", "the profile is over the disk limit; delete it first"}
	errDiskLow     = &Error{http.StatusInsufficientStorage, "disk_low", "the machine is short of disk space"}
	errProxyFixed  = &Error{http.StatusConflict, "proxy_fixed", "the proxy of a running browser cannot change; close it first"}
	errNotFound    = &Error{http.StatusNotFound, "not_found", "no such file"}
	errNotRunning  = &Error{http.StatusNotFound, "not_running", "the browser is not running"}
	errTooLarge    = &Error{http.StatusRequestEntityTooLarge, "too_large", "the file is too large"}
	errNotReady    = &Error{http.StatusBadGateway, "not_ready", "Chrome does not answer"}
)

func invalid(detail string) error { return &Error{http.StatusBadRequest, "invalid", detail} }

// The names that become paths, container names and Chrome arguments.
var (
	idPattern      = regexp.MustCompile(`^br_[A-Za-z0-9]{1,64}$`)
	profilePattern = regexp.MustCompile(`^p-[A-Za-z0-9_-]{1,80}$`)
	guidPattern    = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	langPattern    = regexp.MustCompile(`^[A-Za-z]{2,3}(-[A-Za-z0-9]{1,8}){0,7}$`)
	tzPattern      = regexp.MustCompile(`^[A-Za-z0-9_+-]{1,32}(/[A-Za-z0-9_+-]{1,32}){0,2}$`)
)

func validate(s browsers.Spec) error {
	switch {
	case s.Profile != "" && !profilePattern.MatchString(s.Profile):
		return invalid("profile")
	case s.Lang != "" && !langPattern.MatchString(s.Lang):
		return invalid("lang")
	case s.TZ != "" && !tzPattern.MatchString(s.TZ):
		return invalid("tz")
	case (s.Width != 0 || s.Height != 0) && (s.Width < 200 || s.Width > 3840 || s.Height < 200 || s.Height > 3840):
		return invalid("width and height must both be 200 to 3840")
	case s.Proxy != "":
		if _, err := egress.ParseProxy(s.Proxy); err != nil {
			return invalid(err.Error())
		}
	}
	return nil
}

// Handler serves the interface.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, h func(http.ResponseWriter, *http.Request) error) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			defer s.beat()()
			if err := checkPath(r); err != nil {
				s.writeError(w, r, err)
				return
			}
			if err := h(w, r); err != nil {
				s.writeError(w, r, err)
			}
		})
	}
	// The container's own health check must not count as the control plane being alive.
	mux.HandleFunc("GET /livez", func(http.ResponseWriter, *http.Request) {})
	handle("GET /healthz", func(w http.ResponseWriter, _ *http.Request) error {
		return writeJSON(w, map[string]bool{"ok": true})
	})
	handle("GET /browsers", s.getBrowsers)
	handle("PUT /browsers/{id}", s.putBrowser)
	handle("DELETE /browsers/{id}", func(w http.ResponseWriter, r *http.Request) error {
		return noContent(w, s.Close(r.Context(), r.PathValue("id")))
	})
	handle("DELETE /profiles/{profile}", func(w http.ResponseWriter, r *http.Request) error {
		return noContent(w, s.DeleteProfile(r.Context(), r.PathValue("profile")))
	})
	handle("GET /browsers/{id}/cdp", s.relayCDP)
	handle("POST /browsers/{id}/files", s.upload)
	handle("GET /browsers/{id}/files/{guid}", s.download)
	handle("DELETE /browsers/{id}/files/{guid}", s.deleteDownload)
	return mux
}

func checkPath(r *http.Request) error {
	for name, pattern := range map[string]*regexp.Regexp{"id": idPattern, "profile": profilePattern, "guid": guidPattern} {
		if v := r.PathValue(name); v != "" && !pattern.MatchString(v) {
			return invalid(name)
		}
	}
	return nil
}

func (s *Service) getBrowsers(w http.ResponseWriter, r *http.Request) error {
	list, err := s.List(r.Context())
	if err != nil {
		return err
	}
	return writeJSON(w, list)
}

func (s *Service) putBrowser(w http.ResponseWriter, r *http.Request) error {
	var spec browsers.Spec
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&spec); err != nil {
		return invalid("body") // the decoder's error could quote the proxy
	}
	info, err := s.Open(r.Context(), r.PathValue("id"), spec)
	if err != nil {
		return err
	}
	return writeJSON(w, info)
}

func noContent(w http.ResponseWriter, err error) error {
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
	}
	return err
}

func writeJSON(w http.ResponseWriter, v any) error {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
	return nil
}

func (s *Service) writeError(w http.ResponseWriter, r *http.Request, err error) {
	var e *Error
	if !errors.As(err, &e) {
		s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		e = &Error{http.StatusInternalServerError, "internal", "see the log of browserd"}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(e.Status)
	_ = json.NewEncoder(w).Encode(e)
}
