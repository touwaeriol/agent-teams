package orchapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
)

// maxRunTranscript caps an uploaded run archive (PUT /nodes/runs/{run_id}/transcript).
const maxRunTranscript = 32 << 20

// registerRunTranscripts adds the node-token route of run archives (protocol.md §4.13): a run's
// node uploads its conversation on session.archive before session.archived.
func (a *API) registerRunTranscripts(r gin.IRoutes) {
	if a.e == nil {
		r.PUT("/nodes/runs/:run_id/transcript", offline)
		return
	}
	r.PUT("/nodes/runs/:run_id/transcript", a.uploadRunTranscript)
}

// uploadRunTranscript is PUT /nodes/runs/{run_id}/transcript: only the run's node; the body (gzip
// JSONL of RunEntry) must match X-Content-SHA256. It overwrites the run's object and keeps it for
// core.RunTranscriptTTL. Ownership and size are checked before any of the body is read; uploads
// share the session-move slots (one per node, a few server-wide).
func (a *API) uploadRunTranscript(c *gin.Context) {
	w, r := c.Writer, c.Request
	node, err := a.e.Gateway.Authenticate(r)
	if err != nil {
		nodegw.WriteAuthError(w, err)
		return
	}
	if !a.e.Core.Blobs.Configured() {
		http.Error(w, "object store not configured", http.StatusServiceUnavailable)
		return
	}
	if r.ContentLength > maxRunTranscript {
		http.Error(w, "transcript too large", http.StatusRequestEntityTooLarge)
		return
	}
	want := r.Header.Get("X-Content-SHA256")
	if len(want) != sha256.Size*2 {
		http.Error(w, "sha256 does not match", http.StatusBadRequest)
		return
	}
	run, err := core.AgentRunByID(r.Context(), a.e.Core.Pool, node.UserID, c.Param("run_id"))
	if err != nil || run.NodeID == nil || *run.NodeID != node.ID {
		http.Error(w, "no such run", http.StatusNotFound)
		return
	}
	release, ok := a.moveUploads.acquire(r.Context(), node.ID)
	if !ok {
		return
	}
	defer release()
	var buf bytes.Buffer
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(&buf, h), http.MaxBytesReader(w, r.Body, maxRunTranscript))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		http.Error(w, "transcript too large", http.StatusRequestEntityTooLarge)
		return
	case err != nil:
		http.Error(w, "no transcript", http.StatusBadRequest)
		return
	case want != hex.EncodeToString(h.Sum(nil)):
		http.Error(w, "sha256 does not match", http.StatusBadRequest)
		return
	}
	if err := core.StoreRunTranscript(r.Context(), a.e.Core.Pool, a.e.Core.Blobs, run, buf.Bytes(), time.Now()); err != nil {
		slog.Warn("store run transcript", "run_id", run.ID, "err", err)
		http.Error(w, "store failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
