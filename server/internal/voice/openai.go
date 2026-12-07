package voice

// OpenAI relay upstream (developers.openai.com, realtime transcription guide, 2026-11):
//
//	wss://api.openai.com/v1/realtime?intent=transcription   (no model in the URL: a model URL
//	                                                          opens a conversation session)
//	Authorization: Bearer <API key>
//	→ {"type":"session.update","session":{"type":"transcription","audio":{"input":{…}}}}
//	→ {"type":"input_audio_buffer.append","audio":"<base64 PCM16 24 kHz mono>"}
//	→ {"type":"input_audio_buffer.commit"}                  (client-side end of utterance)
//	← session.created, session.updated, input_audio_buffer.committed,
//	  conversation.item.input_audio_transcription.delta|completed|failed, error

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/coder/websocket"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

const openAIName = "OpenAI"

type openAI struct{}

func (openAI) Info() TypeInfo {
	return TypeInfo{Type: "openai", Name: openAIName, DefaultModel: DefaultModel,
		Models: []Model{
			{ID: DefaultModel, Name: "GPT Realtime Whisper"}, {ID: "gpt-live-transcribe", Name: "GPT Live Transcribe"},
			{ID: "gpt-4o-transcribe", Name: "GPT-4o Transcribe"}, {ID: "gpt-4o-mini-transcribe", Name: "GPT-4o mini Transcribe"},
		},
		Transports: []string{TransportRelay, TransportWebRTC},
		Options:    []string{OptBaseURL, OptNoiseReduction, OptDelay, OptTransport},
		Languages:  Languages,
	}
}

func (openAI) Normalize(ch *Channel) error {
	ch.BaseURL = strings.TrimSpace(ch.BaseURL)
	if err := CheckBaseURL(ch.BaseURL); err != nil {
		return &RuleError{Kind: Invalid, Field: "base_url", Text: msg.Of(err)}
	}
	if ch.NoiseReduction == "" {
		ch.NoiseReduction = NoiseNear
	}
	if !slices.Contains([]string{NoiseNear, NoiseFar, NoiseOff}, ch.NoiseReduction) {
		return invalid("noise_reduction", "降噪设置不对")
	}
	if ch.Delay != "" && !slices.Contains(Delays, ch.Delay) {
		return invalid("delay", "延迟设置不对")
	}
	if ch.Transport == "" {
		ch.Transport = TransportRelay
	}
	if ch.Transport != TransportRelay && ch.Transport != TransportWebRTC {
		return invalid("transport", "连接方式不对")
	}
	return nil
}

func (openAI) Test(ctx context.Context, hc *http.Client, ch Channel, key, model string) error {
	_, err := Mint(ctx, hc, ch, key, Request{Model: model, NoiseReduction: ch.NoiseReduction, Delay: ch.Delay, TTL: 10})
	return err
}

func (o openAI) Mint(ctx context.Context, hc *http.Client, ch Channel, key string, r Request) (Secret, error) {
	r.NoiseReduction, r.Delay = ch.NoiseReduction, ch.Delay
	return Mint(ctx, hc, ch, key, r)
}

func (openAI) ConnectURL(ch Channel) string { return ch.ConnectURL() }

func (openAI) Open(ctx context.Context, ch Channel, key string, r Request) (Upstream, error) {
	conn, err := Dial(ctx, ch, key, r.SafetyID)
	if err != nil {
		return nil, err
	}
	r.NoiseReduction, r.Delay = ch.NoiseReduction, ch.Delay
	return &openAIUpstream{conn: conn, req: r, key: key}, nil
}

// StreamURL is OpenAI's realtime transcription WebSocket under the configured base URL.
func (c Channel) StreamURL() string {
	api := c.API()
	switch {
	case strings.HasPrefix(api, "https://"):
		api = "wss://" + strings.TrimPrefix(api, "https://")
	case strings.HasPrefix(api, "http://"):
		api = "ws://" + strings.TrimPrefix(api, "http://")
	}
	return api + "/realtime?intent=transcription"
}

// SessionUpdate is the session.update event that configures a transcription session; the
// session object is the one client secrets are minted with.
func SessionUpdate(r Request) map[string]any {
	return map[string]any{"type": "session.update", "session": Body(r)["session"]}
}

// Dial opens OpenAI's transcription WebSocket with the API key. A refused handshake comes back
// as *Error with OpenAI's status and (redacted) message.
func Dial(ctx context.Context, ch Channel, apiKey, safetyID string) (*websocket.Conn, error) {
	h := http.Header{"Authorization": {"Bearer " + apiKey}}
	if safetyID != "" {
		h.Set("OpenAI-Safety-Identifier", safetyID)
	}
	conn, res, err := websocket.Dial(ctx, ch.StreamURL(), &websocket.DialOptions{HTTPHeader: h})
	if err == nil {
		conn.SetReadLimit(1 << 20)
		return conn, nil
	}
	if res == nil || res.StatusCode == http.StatusSwitchingProtocols {
		return nil, &Error{Service: openAIName, Message: redact(err.Error(), apiKey)}
	}
	e := apiError(res.StatusCode, readBody(res))
	e.Message = redact(e.Message, apiKey)
	return nil, e
}

func readBody(res *http.Response) []byte {
	if res.Body == nil {
		return nil
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
	return body
}

type openAIUpstream struct {
	conn *websocket.Conn
	req  Request
	key  string // only used to redact upstream messages
}

// Start sends session.update and waits for session.updated (or an error).
func (u *openAIUpstream) Start(ctx context.Context) (string, error) {
	if err := writeJSON(ctx, u.conn, SessionUpdate(u.req)); err != nil {
		return "", &Fatal{Code: "voice_unreachable", Text: msg.T("发不出会话设置")}
	}
	var id string
	for {
		_, raw, err := u.conn.Read(ctx)
		if err != nil {
			return id, err
		}
		var ev upstreamEvent
		if json.Unmarshal(raw, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "session.created", "session.updated":
			if ev.Session.ID != "" {
				id = ev.Session.ID
			}
			if ev.Type == "session.updated" {
				return id, nil
			}
		case "error":
			return id, &Fatal{Code: "voice_upstream", Text: msg.T(redact(ev.Error.Message, u.key))}
		}
	}
}

func (u *openAIUpstream) ClientCommits() bool { return ClientCommits(u.req.Model) }

func (u *openAIUpstream) Audio(ctx context.Context, pcm []byte) error {
	return writeJSON(ctx, u.conn, map[string]string{"type": "input_audio_buffer.append", "audio": base64.StdEncoding.EncodeToString(pcm)})
}

func (u *openAIUpstream) Commit(ctx context.Context) error {
	return writeJSON(ctx, u.conn, map[string]string{"type": "input_audio_buffer.commit"})
}

// Next forwards OpenAI's transcript events, reduced to the fields the browser uses.
func (u *openAIUpstream) Next(ctx context.Context) ([]byte, error) {
	for {
		_, raw, err := u.conn.Read(ctx)
		if err != nil {
			return nil, err
		}
		if out, ok := BrowserEvent(raw, u.key); ok {
			return out, nil
		}
	}
}

func (u *openAIUpstream) Close() {
	_ = u.conn.Close(websocket.StatusNormalClosure, "")
	u.conn.CloseNow()
}

type upstreamEvent struct {
	Type       string `json:"type"`
	ItemID     string `json:"item_id"`
	Delta      string `json:"delta"`
	Transcript string `json:"transcript"`
	Session    struct {
		ID string `json:"id"`
	} `json:"session"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// BrowserEvent reduces an OpenAI event to what the composer needs; anything else is dropped.
func BrowserEvent(raw []byte, apiKey string) ([]byte, bool) {
	var ev upstreamEvent
	if json.Unmarshal(raw, &ev) != nil {
		return nil, false
	}
	out := map[string]any{"type": ev.Type}
	switch ev.Type {
	case "input_audio_buffer.committed":
		out["item_id"] = ev.ItemID
	case "conversation.item.input_audio_transcription.delta":
		out["item_id"], out["delta"] = ev.ItemID, ev.Delta
	case "conversation.item.input_audio_transcription.completed":
		out["item_id"], out["transcript"] = ev.ItemID, ev.Transcript
	case "conversation.item.input_audio_transcription.failed", "error":
		if ev.ItemID != "" {
			out["item_id"] = ev.ItemID
		}
		out["error"] = map[string]string{"code": ev.Error.Code, "message": redact(ev.Error.Message, apiKey)}
	default:
		return nil, false
	}
	b, err := json.Marshal(out)
	return b, err == nil
}
