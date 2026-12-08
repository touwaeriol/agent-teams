package orchapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
)

// maxTranscriptUpload caps a switch transcript (protocol.md §4.12).
const maxTranscriptUpload = 32 << 20

// registerTranscripts adds the node-token route of switch transcripts (protocol.md §4.12): the old
// node of a cross-runtime switch uploads the session's transcript before session.transcribed.
func (a *API) registerTranscripts(r gin.IRoutes) {
	if a.e == nil {
		r.PUT("/nodes/transcripts/:id", offline)
		return
	}
	r.PUT("/nodes/transcripts/:id", a.uploadTranscript)
}

// uploadTranscript is PUT /nodes/transcripts/{id}: only the node a switch asked, while it waits;
// the body must match X-Content-SHA256. It is kept in the KV until session.transcribed (never in
// the database). Ownership and size are checked before any of the body is read; uploads share the
// session-move slots (one per node, a few server-wide).
func (a *API) uploadTranscript(c *gin.Context) {
	w, r := c.Writer, c.Request
	node, err := a.e.Gateway.Authenticate(r)
	if err != nil {
		nodegw.WriteAuthError(w, err)
		return
	}
	if r.ContentLength > maxTranscriptUpload {
		http.Error(w, "transcript too large", http.StatusRequestEntityTooLarge)
		return
	}
	want := r.Header.Get("X-Content-SHA256")
	if len(want) != sha256.Size*2 {
		http.Error(w, "sha256 does not match", http.StatusBadRequest)
		return
	}
	if _, err := core.TranscriptHolder(r.Context(), a.e.Core.Pool, c.Param("id"), node.ID); err != nil {
		http.Error(w, "no such transcript", http.StatusNotFound)
		return
	}
	release, ok := a.moveUploads.acquire(r.Context(), node.ID)
	if !ok {
		return
	}
	defer release()
	var buf bytes.Buffer
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(&buf, h), http.MaxBytesReader(w, r.Body, maxTranscriptUpload))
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
	err = a.e.Orch.PutTranscript(r.Context(), node.ID, c.Param("id"), buf.Bytes(), want)
	switch {
	case errors.Is(err, core.ErrNotFound):
		http.Error(w, "no such transcript", http.StatusNotFound)
	case err != nil:
		http.Error(w, "store failed", http.StatusInternalServerError)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
