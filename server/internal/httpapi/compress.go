package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/gzhttp"
	"github.com/klauspost/compress/gzip"
)

// compressMinSize: smaller bodies are sent as they are (gzip would gain little and cost a round of buffering).
const compressMinSize = 1024

// Streams, upgrades and downloads are passed through untouched: SSE must reach the client frame by frame,
// WebSocket and the node/SSH gateways are hijacked connections, Range answers are byte offsets of the raw file,
// and downloads (attachments, project files, deliverable sites, daemon releases, signed redirects) are left as stored.
var uncompressedPrefixes = []string{"/nodes/", "/node/dist/", "/files/", "/api/attachments/"}
var uncompressedSuffixes = []string{"/events", "/stream", "/files/download"}

// Content types that are compressed already (on top of gzhttp's audio/video/archive list) or streamed.
var uncompressedTypes = []string{"text/event-stream", "image/png", "image/gif", "image/webp", "image/avif", "font/woff",
	"application/gzip", "application/pdf", "application/octet-stream"}

// compressing gzips responses for clients that accept it (Vary: Accept-Encoding), except the requests and
// content types above.
func compressing(h http.Handler) http.Handler {
	wrap, err := gzhttp.NewWrapper(gzhttp.MinSize(compressMinSize), gzhttp.EnableZstd(false), gzhttp.ContentTypeFilter(compressibleType))
	if err != nil {
		panic(err)
	}
	gz := wrap(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if compressibleRequest(r) {
			gz.ServeHTTP(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func compressibleRequest(r *http.Request) bool {
	if r.Header.Get("Upgrade") != "" || r.Header.Get("Range") != "" || strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		return false
	}
	p := r.URL.Path
	for _, pre := range uncompressedPrefixes {
		if strings.HasPrefix(p, pre) {
			return false
		}
	}
	for _, suf := range uncompressedSuffixes {
		if strings.HasSuffix(p, suf) {
			return false
		}
	}
	return true
}

func compressibleType(ct string) bool {
	if !gzhttp.DefaultContentTypeFilter(ct) {
		return false
	}
	ct = strings.ToLower(ct)
	for _, t := range uncompressedTypes {
		if strings.HasPrefix(ct, t) {
			return false
		}
	}
	return true
}

// gzAssets keeps the gzipped bytes of the build's hashed files (immutable: a new build has new names), compressed
// once at the best level on first request instead of on every response.
type gzAssets struct{ m sync.Map } // file path -> *gzAsset

type gzAsset struct {
	body []byte
	etag string // strong validator of the gzip representation
	mod  time.Time
	size int64
}

// gzAssetMaxSize: larger files are left to the response compressor.
const gzAssetMaxSize = 16 << 20

// serve answers with the cached gzip of file when the client accepts it; false: serve the file as usual.
func (a *gzAssets) serve(w http.ResponseWriter, r *http.Request, file string) bool {
	typ := mime.TypeByExtension(filepath.Ext(file))
	if r.Header.Get("Range") != "" || !acceptsGzip(r) || typ == "" || !compressibleType(typ) {
		return false
	}
	asset := a.get(file)
	if asset == nil {
		return false
	}
	h := w.Header()
	h.Set("Content-Type", typ)
	h.Set("Content-Encoding", "gzip")
	h.Set("ETag", asset.etag)
	h.Add("Vary", "Accept-Encoding")
	http.ServeContent(w, r, "", asset.mod, bytes.NewReader(asset.body))
	return true
}

func (a *gzAssets) get(file string) *gzAsset {
	info, err := os.Stat(file)
	if err != nil || info.Size() < compressMinSize || info.Size() > gzAssetMaxSize {
		return nil
	}
	if v, ok := a.m.Load(file); ok {
		if c := v.(*gzAsset); c.mod.Equal(info.ModTime()) && c.size == info.Size() {
			return c
		}
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, _ = zw.Write(raw)
	if zw.Close() != nil {
		return nil
	}
	c := &gzAsset{body: buf.Bytes(), etag: contentETag(raw, "-gzip"), mod: info.ModTime(), size: info.Size()}
	a.m.Store(file, c)
	return c
}

// contentETag is a strong ETag of raw; suffix tells representations apart (a strong validator must differ
// between content codings, RFC 9110 8.8.3).
func contentETag(raw []byte, suffix string) string {
	sum := sha256.Sum256(raw)
	return `"` + hex.EncodeToString(sum[:16]) + suffix + `"`
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		coding, q, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(coding), "gzip") && strings.ReplaceAll(strings.TrimSpace(q), " ", "") != "q=0" {
			return true
		}
	}
	return false
}
