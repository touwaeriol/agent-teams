package browserhub

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// ErrBadRequest is a request of a daemon that lacks something.
var ErrBadRequest = errors.New("bad request")

var errStream = errors.New("unknown stream")

// refusal is an error as the daemon's routes answer it; the daemon shows the employee Detail.
type refusal struct {
	status int
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

var tooLarge = refusal{http.StatusRequestEntityTooLarge, "file_too_large", "the file is larger than 200 MB"}

var refusals = []struct {
	err error
	refusal
}{
	{browsers.ErrUnavailable, refusal{http.StatusServiceUnavailable, "browser_unavailable", "the platform has no browser service right now"}},
	{browsers.ErrFull, refusal{http.StatusConflict, "browser_full", "every browser is in use; try again in a minute"}},
	{browsers.ErrDiskLow, refusal{http.StatusInsufficientStorage, "disk_low", "the browser's machine is short of disk space; try again later"}},
	{browsers.ErrNotRunning, refusal{http.StatusConflict, "browser_not_running", "the browser is not running; open the page again first"}},
	{browsers.ErrNotFound, refusal{http.StatusNotFound, "not_found", "no such file or session"}},
	{errMany, refusal{http.StatusTooManyRequests, "too_many_connections", "this session has too many browser connections open; close some (agent-browser close --all) and try again"}},
	{errStream, refusal{http.StatusNotFound, "not_found", "nobody waits for this connection any more"}},
	{errKey, refusal{http.StatusUnauthorized, "unauthorized", "the session key is not valid any more"}},
	{ErrBadRequest, refusal{http.StatusBadRequest, "bad_request", "the request is incomplete"}},
}

// serviceRefusals are the browser service's own that the employee can do something about.
var serviceRefusals = map[string]refusal{
	"too_large":    tooLarge,
	"profile_full": {http.StatusInsufficientStorage, "profile_full", "the browser's storage is full; ask the user to sign out of all sites in the project's browser settings"},
}

func refusalOf(err error) refusal {
	for _, r := range refusals {
		if errors.Is(err, r.err) {
			return r.refusal
		}
	}
	var long *http.MaxBytesError
	if errors.As(err, &long) {
		return tooLarge
	}
	var service *browsers.ServiceError
	if errors.As(err, &service) {
		if r, ok := serviceRefusals[service.Code]; ok {
			return r
		}
	}
	return refusal{http.StatusInternalServerError, "internal", "something went wrong on the platform; try again"}
}

// Refuse answers a request of a daemon with an error.
func Refuse(w http.ResponseWriter, err error) {
	r := refusalOf(err)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(r.status)
	_ = json.NewEncoder(w).Encode(r)
}
