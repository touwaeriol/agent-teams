package voice

import (
	"context"
	"net/http"
	"slices"
	"sort"
)

// Provider is one kind of speech-to-text service a channel can use. Each type registers itself in
// providers; everything type-specific (fields, defaults, the test call, the relay upstream) lives
// behind this interface, so adding a type is one file plus one registry line.
type Provider interface {
	Info() TypeInfo
	// Normalize fills the type's defaults and checks its own fields (clearing those it doesn't use).
	Normalize(ch *Channel) error
	// Test makes one cheap authenticated call with key and model.
	Test(ctx context.Context, hc *http.Client, ch Channel, key, model string) error
	// Open connects the relay upstream for one recording (the dial; Upstream.Start does the rest).
	Open(ctx context.Context, ch Channel, key string, r Request) (Upstream, error)
}

// Direct is implemented by providers the browser can reach itself (WebRTC with a minted client
// secret); POST /api/voice/session works only for them.
type Direct interface {
	Mint(ctx context.Context, hc *http.Client, ch Channel, key string, r Request) (Secret, error)
	ConnectURL(ch Channel) string
}

// Upstream is one relayed recording on the provider's side. Relay calls Start once, then Audio and
// Commit from one goroutine and Next from another until either ends; Close ends it all.
type Upstream interface {
	// Start completes the session setup and returns the upstream's session id (for the audit log).
	// A failure the browser should see is a *Fatal.
	Start(ctx context.Context) (string, error)
	// ClientCommits: the browser must send commit at the end of each utterance.
	ClientCommits() bool
	// Audio forwards one browser frame: PCM16 little-endian, 24 kHz mono.
	Audio(ctx context.Context, pcm []byte) error
	// Commit ends the current utterance.
	Commit(ctx context.Context) error
	// Next returns the next browser event (JSON, see relay.go); an error ends the relay (a *Fatal
	// is shown to the browser).
	Next(ctx context.Context) ([]byte, error)
	Close()
}

// Model is a preset model of a channel type.
type Model struct {
	ID   string
	Name string
}

// TypeInfo describes a channel type for the admin page.
type TypeInfo struct {
	Type         string
	Name         string
	Models       []Model
	DefaultModel string
	Transports   []string
	// Options are the optional Channel fields this type uses: base_url, noise_reduction, delay, transport.
	Options []string
	// Languages the composer may choose besides 自动 (empty: automatic only).
	Languages []Language
}

// Channel option names (TypeInfo.Options).
const (
	OptBaseURL        = "base_url"
	OptNoiseReduction = "noise_reduction"
	OptDelay          = "delay"
	OptTransport      = "transport"
)

var providers = map[string]Provider{"openai": openAI{}, "doubao": doubao{}}

// Lookup returns the provider of a channel type.
func Lookup(typ string) (Provider, bool) {
	p, ok := providers[typ]
	return p, ok
}

// Types lists every channel type, ordered by type name.
func Types() []TypeInfo {
	out := make([]TypeInfo, 0, len(providers))
	for _, p := range providers {
		out = append(out, p.Info())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Type < out[j].Type })
	return out
}

// DirectFor returns the provider's direct (WebRTC) side when the channel's type has one.
func DirectFor(ch Channel) (Direct, bool) {
	d, ok := providers[ch.Type].(Direct)
	return d, ok
}

func (t TypeInfo) uses(opt string) bool { return slices.Contains(t.Options, opt) }
