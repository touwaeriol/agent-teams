package voice

// Server relay: the browser streams microphone audio to the control plane over a WebSocket and
// the control plane forwards it to the routed channel's upstream (Provider.Open) with the
// platform key, so the browser never has to reach the provider (proxies, regions without access,
// UDP blocked for WebRTC). Timing, rate and size limits live here; the provider's wire protocol
// lives behind Upstream (openai.go, doubao.go).
//
// Browser side (subprotocol "agent-teams-voice"):
//
//	→ binary frames: PCM16 little-endian, 24 kHz mono (≈100 ms each)
//	→ {"type":"commit"} | {"type":"stop"}
//	← {"type":"ready","model","client_commits","max_seconds"} once the upstream accepted the session
//	← input_audio_buffer.committed, conversation.item.input_audio_transcription.delta|completed|failed
//	  and error, reduced to type/item_id/delta/transcript/error{code,message}
//	← {"type":"error","fatal":true,"error":{"code","message"}} before the relay closes on a problem

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// Relay limits.
const (
	// MaxFrame is the largest browser message accepted (100 ms of audio is 4800 bytes).
	MaxFrame = 64 << 10
	// MaxStream is how long one recording may last.
	MaxStream = 5 * time.Minute
	// IdleTimeout closes a stream when the browser sends nothing for this long.
	IdleTimeout = 30 * time.Second
	// HandshakeTimeout bounds dialing the upstream and getting the session accepted, together: one
	// deadline from the browser's WebSocket being accepted to ready (the browser gives up after
	// the same 10 s).
	HandshakeTimeout = 10 * time.Second
	// BytesPerSecond is PCM16 mono at 24 kHz.
	BytesPerSecond = 48000
	// burstBytes is how far ahead of real time a browser may send (buffered audio after a stall,
	// or the audio it recorded while the relay was still connecting: the clock starts at Accept,
	// RelayOptions.Started, and the browser buffers at most 8 s before ready).
	burstBytes = 10 * BytesPerSecond
)

// SafetyID identifies a user to the provider (OpenAI-Safety-Identifier, Doubao uid): a hash,
// never the id itself.
func SafetyID(userID string) string {
	sum := sha256.Sum256([]byte("agent-teams-voice:" + userID))
	return hex.EncodeToString(sum[:16])
}

// RelayOptions configure one relayed recording.
type RelayOptions struct {
	Request Request
	// Overridable in tests; zero = the constants above.
	MaxDuration time.Duration
	Idle        time.Duration
	Handshake   time.Duration
	// Started is when the browser's WebSocket was accepted (zero = when Relay starts): the
	// handshake deadline (Started + Handshake, shared with Dial) and the audio rate clock count
	// from here, because the browser records from the click and sends that audio after ready.
	Started time.Time
	// OnReady is called once the browser was told ready, with how long Upstream.Start took.
	OnReady func(sessionID string, handshake time.Duration)
}

func (o RelayOptions) withDefaults() RelayOptions {
	if o.MaxDuration == 0 {
		o.MaxDuration = MaxStream
	}
	if o.Idle == 0 {
		o.Idle = IdleTimeout
	}
	if o.Handshake == 0 {
		o.Handshake = HandshakeTimeout
	}
	if o.Started.IsZero() {
		o.Started = time.Now()
	}
	return o
}

// RelayResult is what the audit log gets: no audio, no text.
type RelayResult struct {
	SessionID string
	Duration  time.Duration
	Bytes     int64
	Commits   int
	// Handshake is how long Upstream.Start took (or until it failed).
	Handshake time.Duration
	Reason    string // stopped | closed | idle | max_duration | too_fast | bad_frame | upstream_closed | upstream_error | handshake: …
}

// Fatal is a problem the browser is told about before the relay closes.
type Fatal struct {
	Code string
	Text msg.Text
}

func (f *Fatal) Error() string { return f.Code + ": " + f.Text.String() }

// SendFatal tells the browser why the stream ends and closes it.
func SendFatal(ctx context.Context, browser *websocket.Conn, code string, m msg.Text) {
	raw, _ := json.Marshal(map[string]any{"type": "error", "fatal": true, "error": map[string]any{"code": code, "message": m.String(), "text": m}})
	wctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = browser.Write(wctx, websocket.MessageText, raw)
	_ = browser.Close(websocket.StatusPolicyViolation, code)
}

// Relay starts the upstream session, tells the browser it is ready, then pumps audio up and
// transcript events down until either side ends, the browser goes idle or MaxDuration passes.
// Both sides are closed when it returns.
func Relay(ctx context.Context, browser *websocket.Conn, upstream Upstream, o RelayOptions) RelayResult {
	o = o.withDefaults()
	r := &relay{browser: browser, upstream: upstream, o: o, start: o.Started, seen: time.Now()}
	defer upstream.Close()
	defer browser.CloseNow()
	if err := r.handshake(ctx); err != nil {
		var f *Fatal
		if !errors.As(err, &f) {
			f = &Fatal{Code: "voice_unreachable", Text: msg.T("语音服务没有响应")}
		}
		SendFatal(ctx, browser, f.Code, msg.T("连不上语音服务：{reason}", "reason", f.Text))
		r.res.Reason = "handshake: " + f.Code
		return r.result()
	}
	if o.OnReady != nil {
		o.OnReady(r.res.SessionID, r.res.Handshake)
	}
	r.pump(ctx)
	return r.result()
}

type relay struct {
	browser  *websocket.Conn
	upstream Upstream
	o        RelayOptions
	start    time.Time // RelayOptions.Started: rate clock and duration
	mu       sync.Mutex
	res      RelayResult
	seen     time.Time // last message from the browser
	fatal    *Fatal    // why the upstream failed, when it said
}

func (r *relay) result() RelayResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.res
	out.Duration = time.Since(r.start)
	return out
}

// handshake starts the upstream session until Started + Handshake (the deadline Open shared)
// and tells the browser it is ready.
func (r *relay) handshake(ctx context.Context) error {
	hctx, cancel := context.WithDeadline(ctx, r.o.Started.Add(r.o.Handshake))
	defer cancel()
	sent := time.Now()
	id, err := r.upstream.Start(hctx)
	r.res.SessionID, r.res.Handshake = id, time.Since(sent)
	var f *Fatal
	switch {
	case errors.As(err, &f):
		return f
	case err != nil && hctx.Err() != nil:
		return &Fatal{Code: "voice_timeout", Text: msg.T("语音服务 {n} 秒内没有接受会话", "n", int(r.o.Handshake.Seconds()))}
	case err != nil:
		return &Fatal{Code: "voice_unreachable", Text: msg.T("语音服务断开了连接")}
	}
	return writeJSON(hctx, r.browser, map[string]any{"type": "ready", "model": r.o.Request.Model,
		"client_commits": r.upstream.ClientCommits(), "max_seconds": int(r.o.MaxDuration / time.Second)})
}

// pump runs both directions until one ends, the browser goes quiet for Idle or MaxDuration
// passes. Timers are checked here rather than through read contexts: coder/websocket closes a
// connection whose Read context ends, and the browser must still get the reason.
func (r *relay) pump(ctx context.Context) {
	reasons := make(chan string, 2)
	go func() { reasons <- r.up(ctx) }()
	go func() { reasons <- r.down(ctx) }()
	deadline := time.NewTimer(r.o.MaxDuration)
	defer deadline.Stop()
	tick := time.NewTicker(min(r.o.Idle/4, time.Second))
	defer tick.Stop()
	var reason string
	for reason == "" {
		select {
		case reason = <-reasons:
		case <-ctx.Done():
			reason = "closed"
		case <-deadline.C:
			reason = "max_duration"
		case <-tick.C:
			if time.Since(r.lastSeen()) >= r.o.Idle {
				reason = "idle"
			}
		}
	}
	r.mu.Lock()
	r.res.Reason = reason
	r.mu.Unlock()
	r.finish(reason)
}

func (r *relay) lastSeen() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.seen
}

// finish closes the browser side with a message the client can show.
func (r *relay) finish(reason string) {
	bg := context.Background()
	switch reason {
	case "max_duration":
		SendFatal(bg, r.browser, "voice_max_duration", msg.T("单次录音最长 5 分钟"))
	case "idle":
		SendFatal(bg, r.browser, "voice_idle", msg.T("太久没有收到声音，已停止"))
	case "too_fast":
		SendFatal(bg, r.browser, "voice_too_fast", msg.T("音频发送太快"))
	case "bad_frame":
		SendFatal(bg, r.browser, "voice_bad_frame", msg.T("音频格式不对"))
	case "upstream_closed", "upstream_error":
		if f := r.upstreamFatal(); f != nil {
			SendFatal(bg, r.browser, f.Code, f.Text)
			break
		}
		SendFatal(bg, r.browser, "voice_upstream_closed", msg.T("和语音服务的连接断开了"))
	default:
		_ = r.browser.Close(websocket.StatusNormalClosure, "")
	}
}

// failed records why the upstream failed (when it is a *Fatal) and returns reason.
func (r *relay) failed(err error, reason string) string {
	var f *Fatal
	if errors.As(err, &f) {
		r.mu.Lock()
		r.fatal = f
		r.mu.Unlock()
	}
	return reason
}

func (r *relay) upstreamFatal() *Fatal {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fatal
}

// up reads the browser: audio frames and commits go to the upstream, stop ends the recording.
func (r *relay) up(ctx context.Context) string {
	for {
		typ, data, err := r.browser.Read(ctx)
		if err != nil {
			return "closed"
		}
		r.mu.Lock()
		r.seen = time.Now()
		r.mu.Unlock()
		if reason := r.fromBrowser(ctx, typ, data); reason != "" {
			return reason
		}
	}
}

func (r *relay) fromBrowser(ctx context.Context, typ websocket.MessageType, data []byte) string {
	if typ == websocket.MessageBinary {
		return r.audio(ctx, data)
	}
	var msg struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(data, &msg)
	switch msg.Type {
	case "commit":
		r.mu.Lock()
		r.res.Commits++
		r.mu.Unlock()
		if err := r.upstream.Commit(ctx); err != nil {
			return r.failed(err, "upstream_error")
		}
	case "stop":
		return "stopped"
	}
	return ""
}

func (r *relay) audio(ctx context.Context, data []byte) string {
	if len(data) == 0 || len(data)%2 != 0 {
		return "bad_frame"
	}
	r.mu.Lock()
	r.res.Bytes += int64(len(data))
	total := r.res.Bytes
	r.mu.Unlock()
	if total > int64(time.Since(r.start).Seconds()*BytesPerSecond)+burstBytes {
		return "too_fast"
	}
	if err := r.upstream.Audio(ctx, data); err != nil {
		return r.failed(err, "upstream_error")
	}
	return ""
}

// down forwards the upstream's transcript events to the browser.
func (r *relay) down(ctx context.Context) string {
	for {
		out, err := r.upstream.Next(ctx)
		if err != nil {
			return r.failed(err, "upstream_closed")
		}
		if r.browser.Write(ctx, websocket.MessageText, out) != nil {
			return "closed"
		}
	}
}

func writeJSON(ctx context.Context, c *websocket.Conn, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.Write(ctx, websocket.MessageText, raw)
}
