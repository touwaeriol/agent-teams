package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/gin-gonic/gin"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/voice"
)

// GET /api/voice/stream: the browser streams microphone audio here (WebSocket) and the server
// relays it to the routed channel with its sealed key (voice.Relay). Browsers can't set headers on a
// WebSocket, so the CSRF token rides in the subprotocol list: ["agent-teams-voice",
// "csrf.<agent_teams_csrf cookie>"]; the server answers with "agent-teams-voice". The Origin must
// match the host (coder/websocket's default check).

const (
	voiceStreamPath     = "/api/voice/stream"
	voiceStreamProtocol = "agent-teams-voice"
	socketCSRFPrefix    = "csrf."
	// voiceMaxStreams is how many recordings one user may relay at the same time.
	voiceMaxStreams = 2
	// voiceStreamsPerMinute is how many recordings one user may start per minute.
	voiceStreamsPerMinute = 20
)

// voiceStreamOptions are the relay limits; tests shorten them.
var voiceStreamOptions = voice.RelayOptions{}

func (s *Server) registerVoiceStream(r gin.IRoutes) {
	r.GET(voiceStreamPath, s.voiceStream)
}

func wsSubprotocolToken(r *http.Request, prefix string) string {
	for _, h := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, p := range strings.Split(h, ",") {
			if tok, ok := strings.CutPrefix(strings.TrimSpace(p), prefix); ok && tok != "" {
				return tok
			}
		}
	}
	return ""
}

// SocketAccess checks the user behind a WebSocket request (signed in, and csrf.<token> among the
// subprotocols it offers unless it came with a bearer token) and returns how to accept it.
func SocketAccess(r *http.Request, protocol string) (*websocket.AcceptOptions, error) {
	p, err := requireUser(r.Context())
	if err != nil {
		return nil, err
	}
	accept := &websocket.AcceptOptions{Subprotocols: []string{protocol}}
	if p.Bearer {
		accept.OriginPatterns = []string{"*"}
		return accept, nil
	}
	if !socketCSRF(r, p.Session.CSRFSecret) {
		return nil, fail(http.StatusForbidden, "csrf", "安全校验失败，请刷新页面后重试")
	}
	return accept, nil
}

// socketCSRF finds csrf.<token> among the offered subprotocols and checks it against the session.
func socketCSRF(r *http.Request, secret string) bool {
	tok := wsSubprotocolToken(r, socketCSRFPrefix)
	return secret != "" && tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(secret)) == 1
}

func (s *Server) voiceStream(c *gin.Context) {
	r := c.Request
	ctx := r.Context()
	accept, err := SocketAccess(r, voiceStreamProtocol)
	if err != nil {
		writeError(c.Writer, err)
		return
	}
	p := principalOf(ctx)
	lang := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("language")))
	if !voice.KnownLanguage(lang) {
		writeError(c.Writer, invalidf([]FieldError{{Path: "language", Message: "不支持这个语言"}}, "不支持这个语言：{language}", "language", lang))
		return
	}
	if lang == "" {
		lang = "auto"
	}
	conn, err := websocket.Accept(c.Writer, r, accept)
	if err != nil {
		return // Accept answered (bad origin, not a WebSocket request)
	}
	accepted := time.Now()
	defer conn.CloseNow()
	conn.SetReadLimit(voice.MaxFrame)
	if conn.Subprotocol() != voiceStreamProtocol {
		voice.SendFatal(ctx, conn, "voice_protocol", msg.T("客户端版本不对，请刷新页面"))
		return
	}
	s.relayVoice(ctx, conn, p, lang, accepted)
}

// relayVoice checks the settings and limits, opens the routed channel's upstream and relays until
// the recording ends. Dialing and the session handshake share one deadline from Accept
// (voice.HandshakeTimeout, the browser's own connect timeout); dial_ms and handshake_ms go to the
// audit log.
func (s *Server) relayVoice(ctx context.Context, conn *websocket.Conn, p *principal, lang string, accepted time.Time) {
	v, err := s.voiceSettings(ctx)
	ch, model, ok := s.voiceRouted(v)
	if err != nil || !ok {
		voice.SendFatal(ctx, conn, "voice_disabled", msg.T("管理员没有开启语音输入"))
		return
	}
	if err := s.rateLimit(ctx, "voice-stream:"+p.User.ID, voiceStreamsPerMinute, time.Minute); err != nil {
		voice.SendFatal(ctx, conn, "rate_limited", msg.T("开始录音太频繁，请稍后再试"))
		return
	}
	release, ok := s.voiceSlot(ctx, p.User.ID)
	if !ok {
		voice.SendFatal(ctx, conn, "voice_too_many", msg.T("同时最多 {n} 路语音输入，请先结束其他录音", "n", voiceMaxStreams))
		return
	}
	defer release()
	key, err := s.voiceKey(ch)
	if err != nil {
		voice.SendFatal(ctx, conn, "voice_unseal", msg.T("服务器读不出语音服务的 API Key，请联系管理员"))
		return
	}
	provider, _ := voice.Lookup(ch.Type)
	base := map[string]any{"channel_id": ch.ID, "type": ch.Type, "model": model, "language": lang}
	detail := func(kv ...any) map[string]any {
		d := maps.Clone(base)
		for i := 0; i+1 < len(kv); i += 2 {
			d[kv[i].(string)] = kv[i+1]
		}
		return d
	}
	req := voice.Request{Model: model, Language: lang, SafetyID: voice.SafetyID(p.User.ID)}
	opts := voiceStreamOptions
	opts.Request, opts.Started = req, accepted
	if opts.Handshake == 0 {
		opts.Handshake = voice.HandshakeTimeout
	}
	dctx, cancel := context.WithDeadline(ctx, accepted.Add(opts.Handshake))
	dialStart := time.Now()
	up, err := provider.Open(dctx, ch, key, req)
	dialMS := time.Since(dialStart).Milliseconds()
	timedOut := dctx.Err() != nil
	cancel()
	if err != nil {
		code, why := s.voiceDialErr(err)
		if timedOut && ctx.Err() == nil {
			code, why = "voice_timeout", msg.T("{n} 秒内没有连上语音服务", "n", int(opts.Handshake.Seconds()))
		}
		s.log.Warn("voice: relay dial failed", "type", ch.Type, "code", code, "dial_ms", dialMS)
		s.audit(ctx, p.User.ID, "voice_stream_stop", "voice", "", detail("ok", false, "reason", code, "dial_ms", dialMS))
		voice.SendFatal(ctx, conn, code, msg.T("连不上语音服务：{reason}", "reason", why))
		return
	}
	opts.OnReady = func(sessionID string, handshake time.Duration) {
		s.log.Info("voice: relay ready", "type", ch.Type, "session", sessionID, "dial_ms", dialMS, "handshake_ms", handshake.Milliseconds(),
			"setup_ms", time.Since(accepted).Milliseconds())
		s.audit(ctx, p.User.ID, "voice_stream_start", "voice", sessionID, detail("dial_ms", dialMS, "handshake_ms", handshake.Milliseconds()))
	}
	res := voice.Relay(ctx, conn, up, opts)
	succeeded := !strings.HasPrefix(res.Reason, "handshake")
	stop := detail("seconds", res.Duration.Round(time.Second).Seconds(), "audio_seconds", float64(res.Bytes)/voice.BytesPerSecond,
		"commits", res.Commits, "reason", res.Reason, "ok", succeeded)
	if !succeeded {
		stop["dial_ms"], stop["handshake_ms"] = dialMS, res.Handshake.Milliseconds()
		s.log.Warn("voice: relay handshake failed", "type", ch.Type, "reason", res.Reason, "dial_ms", dialMS, "handshake_ms", res.Handshake.Milliseconds())
	}
	s.audit(context.WithoutCancel(ctx), p.User.ID, "voice_stream_stop", "voice", res.SessionID, stop)
}

func (s *Server) voiceDialErr(err error) (string, msg.Text) {
	var e *voice.Error
	if errors.As(err, &e) {
		s.log.Warn("voice: relay dial", "service", e.Service, "status", e.Status, "code", e.Code, "msg", e.Message)
	}
	return voice.Describe(err)
}

// voiceSlot claims one of the user's voiceMaxStreams relay slots in Valkey (shared by every
// console replica). A slot key expires on its own after the longest recording, so a crashed
// replica can't hold it forever.
func (s *Server) voiceSlot(ctx context.Context, userID string) (func(), bool) {
	ttl := voice.MaxStream + time.Minute
	for i := range voiceMaxStreams {
		key := fmt.Sprintf("voice-stream-slot:%s:%d", userID, i)
		n, err := s.kv.Incr(ctx, key, ttl)
		if err != nil {
			return nil, false
		}
		if n == 1 {
			return func() { _ = s.kv.Del(context.WithoutCancel(ctx), key) }, true
		}
	}
	return nil, false
}
