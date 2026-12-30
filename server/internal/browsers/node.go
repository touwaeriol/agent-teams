package browsers

import "time"

// What the daemon exchanges over HTTP (docs/v2/browser.md §5). POST /nodes/browser/keys takes the
// node token with X-AT-Session and X-AT-Open-Gen; every other route takes the key it returns.

// KeyTTL is how long a session key lives; the daemon asks for the next one KeyRenew before its end.
const (
	KeyTTL   = 10 * time.Minute
	KeyRenew = 3 * time.Minute
)

// Key is the answer of POST /nodes/browser/keys. The daemon keeps it in memory only.
type Key struct {
	Key       string    `json:"key"`
	ExpiresAt time.Time `json:"expires_at"`
}

// MaxFile is the largest file moved between a node and a browser, either way.
const MaxFile = 200 << 20

// UploadedFile is the answer of POST /nodes/browser/files: the path to put into
// DOM.setFileInputFiles. The relay accepts no other path.
type UploadedFile struct {
	Path string `json:"path"`
}
