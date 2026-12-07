package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/voice"
)

// Voice input: the admin configures speech-to-text channels (each a provider type with its own
// sealed, write-only key) and routes voice input to one channel's model; every signed-in user
// streams audio through the server relay (voice_stream.go, the default) or, for channels whose
// type supports it, gets short-lived client secrets and talks to the provider from the browser.
// The rules live in the voice package; these handlers parse, authorize and map errors.

const voiceSettingKey = "voice"

// VoiceRoute is the channel and model voice input goes to.
type VoiceRoute struct {
	ChannelID string `json:"channel_id" maxLength:"40"`
	Model     string `json:"model" maxLength:"100"`
}

// VoiceChannel is one configured channel, without its key.
type VoiceChannel struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	Models         []string `json:"models"`
	KeySet         bool     `json:"key_set"`
	KeyLast4       string   `json:"key_last4"`
	BaseURL        string   `json:"base_url" doc:"openai only; empty = https://api.openai.com/v1"`
	NoiseReduction string   `json:"noise_reduction" doc:"openai only: near_field, far_field or off"`
	Delay          string   `json:"delay" doc:"openai gpt-realtime-whisper only; empty = OpenAI's default"`
	Transport      string   `json:"transport" doc:"relay = audio through this server; webrtc = browser straight to the provider (types listing it)"`
	Usable         bool     `json:"usable" doc:"A key is saved and the server can unseal it"`
}

// VoiceModel is a preset model of a channel type.
type VoiceModel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// VoiceChannelType is what the admin page needs to know about a channel type.
type VoiceChannelType struct {
	Type         string       `json:"type"`
	Name         string       `json:"name"`
	Models       []VoiceModel `json:"models"`
	DefaultModel string       `json:"default_model"`
	Transports   []string     `json:"transports"`
	Options      []string     `json:"options" doc:"Optional channel fields this type uses: base_url, noise_reduction, delay, transport"`
}

// VoiceAdmin is GET /api/admin/voice: the configuration without any key.
type VoiceAdmin struct {
	Enabled   bool               `json:"enabled"`
	Route     VoiceRoute         `json:"route"`
	Usable    bool               `json:"usable" doc:"Enabled and the routed channel is usable"`
	Channels  []VoiceChannel     `json:"channels"`
	Types     []VoiceChannelType `json:"types"`
	UpdatedAt time.Time          `json:"updated_at"`
}

// VoiceAdminInput is PUT /api/admin/voice: switch voice input on or off and route it.
type VoiceAdminInput struct {
	Enabled bool       `json:"enabled"`
	Route   VoiceRoute `json:"route"`
}

// VoiceChannelInput creates or updates a channel. APIKey is write-only: required for a new
// channel, omitted on update to keep the saved key.
type VoiceChannelInput struct {
	Name           string   `json:"name,omitempty" maxLength:"60" doc:"Empty = the type's name"`
	Type           string   `json:"type" maxLength:"40" doc:"One of types[].type; can't change on update"`
	Models         []string `json:"models,omitempty" maxItems:"20" doc:"Empty = the type's default model"`
	APIKey         string   `json:"api_key,omitempty" maxLength:"500"`
	BaseURL        string   `json:"base_url,omitempty" maxLength:"300"`
	NoiseReduction string   `json:"noise_reduction,omitempty" enum:",near_field,far_field,off"`
	Delay          string   `json:"delay,omitempty" enum:",minimal,low,medium,high,xhigh"`
	Transport      string   `json:"transport,omitempty" enum:",relay,webrtc" doc:"Empty = relay"`
}

// VoiceTestInput is POST /api/admin/voice/test: a channel as typed in, with a new key or the
// saved key of channel_id.
type VoiceTestInput struct {
	ChannelID      string `json:"channel_id,omitempty" maxLength:"40" doc:"Use this channel's saved key when api_key is empty"`
	Type           string `json:"type" maxLength:"40"`
	Model          string `json:"model,omitempty" maxLength:"100" doc:"Empty = the type's default model"`
	APIKey         string `json:"api_key,omitempty" maxLength:"500"`
	BaseURL        string `json:"base_url,omitempty" maxLength:"300"`
	NoiseReduction string `json:"noise_reduction,omitempty" enum:",near_field,far_field,off"`
	Delay          string `json:"delay,omitempty" enum:",minimal,low,medium,high,xhigh"`
	Transport      string `json:"transport,omitempty" enum:",relay,webrtc"`
}

type voiceAdminOutput struct{ Body VoiceAdmin }

type voiceAdminSaveInput struct{ Body VoiceAdminInput }

type voiceChannelCreateInput struct{ Body VoiceChannelInput }

type voiceChannelUpdateInput struct {
	ID   string `path:"id" maxLength:"40"`
	Body VoiceChannelInput
}

type voiceChannelDeleteInput struct {
	ID string `path:"id" maxLength:"40"`
}

type voiceTestInput struct{ Body VoiceTestInput }

type voiceTestOutput struct {
	Body struct {
		OK        bool   `json:"ok"`
		Model     string `json:"model"`
		LatencyMS int64  `json:"latency_ms"`
	}
}

// VoiceConfig is GET /api/voice/config for the composer.
type VoiceConfig struct {
	Enabled   bool             `json:"enabled"`
	Provider  string           `json:"provider,omitempty" doc:"The routed channel's type"`
	Transport string           `json:"transport,omitempty" enum:"relay,webrtc" doc:"relay: stream to GET /api/voice/stream; webrtc: POST /api/voice/session then connect to the provider"`
	Languages []voice.Language `json:"languages" doc:"Empty: the provider only detects the language itself"`
}

type voiceConfigOutput struct{ Body VoiceConfig }

type voiceSessionInput struct {
	Body struct {
		Language string `json:"language,omitempty" maxLength:"10" doc:"ISO-639-1 code or auto"`
	}
}

// VoiceSession is a client secret for one recording: the browser posts its SDP offer to
// connect_url with Authorization: Bearer client_secret (WebRTC, data channel oai-events).
type VoiceSession struct {
	Provider      string `json:"provider"`
	Transport     string `json:"transport" enum:"webrtc"`
	ConnectURL    string `json:"connect_url"`
	ClientSecret  string `json:"client_secret"`
	ExpiresAt     int64  `json:"expires_at" doc:"Unix seconds"`
	Model         string `json:"model"`
	Language      string `json:"language"`
	ClientCommits bool   `json:"client_commits" doc:"No server VAD: send input_audio_buffer.commit at the end of each utterance"`
}

type voiceSessionOutput struct{ Body VoiceSession }

func (s *Server) registerVoice(api huma.API) {
	admin := []string{"admin"}
	huma.Register(api, huma.Operation{OperationID: "admin-get-voice", Method: "GET", Path: "/api/admin/voice", Tags: admin}, s.adminGetVoice)
	huma.Register(api, huma.Operation{OperationID: "admin-save-voice", Method: "PUT", Path: "/api/admin/voice", Tags: admin}, s.adminSaveVoice)
	huma.Register(api, huma.Operation{OperationID: "admin-create-voice-channel", Method: "POST", Path: "/api/admin/voice/channels", Tags: admin}, s.adminCreateVoiceChannel)
	huma.Register(api, huma.Operation{OperationID: "admin-update-voice-channel", Method: "PUT", Path: "/api/admin/voice/channels/{id}", Tags: admin}, s.adminUpdateVoiceChannel)
	huma.Register(api, huma.Operation{OperationID: "admin-delete-voice-channel", Method: "DELETE", Path: "/api/admin/voice/channels/{id}", Tags: admin}, s.adminDeleteVoiceChannel)
	huma.Register(api, huma.Operation{OperationID: "admin-test-voice", Method: "POST", Path: "/api/admin/voice/test", Tags: admin}, s.adminTestVoice)
	tags := []string{"voice"}
	huma.Register(api, huma.Operation{OperationID: "voice-config", Method: "GET", Path: "/api/voice/config", Tags: tags}, s.voiceConfig)
	huma.Register(api, huma.Operation{OperationID: "voice-session", Method: "POST", Path: "/api/voice/session", Tags: tags}, s.voiceSession)
}

func (s *Server) voiceSettings(ctx context.Context) (voice.Settings, error) {
	var v voice.Settings
	_, err := s.store.Setting(ctx, voiceSettingKey, &v)
	return v, err
}

// voiceRouted is the channel and model voice input uses, when it is enabled and usable.
func (s *Server) voiceRouted(v voice.Settings) (voice.Channel, string, bool) {
	ch, model, ok := v.Routed()
	if !v.Enabled || !ok || !s.voiceChannelUsable(ch) {
		return voice.Channel{}, "", false
	}
	return ch, model, true
}

func (s *Server) voiceChannelUsable(ch voice.Channel) bool { return ch.Usable() && s.box.Ready() }

func (s *Server) voiceAdminView(v voice.Settings) VoiceAdmin {
	out := VoiceAdmin{Enabled: v.Enabled, Route: VoiceRoute(v.Route), Channels: []VoiceChannel{}, Types: []VoiceChannelType{}, UpdatedAt: v.UpdatedAt}
	_, _, out.Usable = s.voiceRouted(v)
	for _, c := range v.Channels {
		out.Channels = append(out.Channels, VoiceChannel{ID: c.ID, Name: c.Name, Type: c.Type, Models: c.Models, KeySet: c.SealedKey != "", KeyLast4: c.KeyLast4,
			BaseURL: c.BaseURL, NoiseReduction: c.NoiseReduction, Delay: c.Delay, Transport: c.Transport, Usable: s.voiceChannelUsable(c)})
	}
	for _, t := range voice.Types() {
		vt := VoiceChannelType{Type: t.Type, Name: t.Name, Models: []VoiceModel{}, DefaultModel: t.DefaultModel, Transports: t.Transports, Options: t.Options}
		if vt.Options == nil {
			vt.Options = []string{}
		}
		for _, m := range t.Models {
			vt.Models = append(vt.Models, VoiceModel(m))
		}
		out.Types = append(out.Types, vt)
	}
	return out
}

func (s *Server) adminGetVoice(ctx context.Context, _ *struct{}) (*voiceAdminOutput, error) {
	if _, err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	v, err := s.voiceSettings(ctx)
	if err != nil {
		return nil, err
	}
	return &voiceAdminOutput{Body: s.voiceAdminView(v)}, nil
}

// changeVoice applies one change to the settings, saves them and audits it.
func (s *Server) changeVoice(ctx context.Context, change func(*voice.Settings) (map[string]any, error)) (*voiceAdminOutput, error) {
	admin, err := requireAdmin(ctx)
	if err != nil {
		return nil, err
	}
	v, err := s.voiceSettings(ctx)
	if err != nil {
		return nil, err
	}
	detail, err := change(&v)
	if err != nil {
		return nil, voiceRuleErr(err)
	}
	v.UpdatedAt = time.Now().UTC()
	if err := s.store.SaveSetting(ctx, voiceSettingKey, v); err != nil {
		return nil, err
	}
	detail["enabled"], detail["route_channel_id"], detail["route_model"] = v.Enabled, v.Route.ChannelID, v.Route.Model
	s.audit(ctx, admin.User.ID, "voice_settings_change", "settings", voiceSettingKey, detail)
	return &voiceAdminOutput{Body: s.voiceAdminView(v)}, nil
}

func (s *Server) adminSaveVoice(ctx context.Context, in *voiceAdminSaveInput) (*voiceAdminOutput, error) {
	return s.changeVoice(ctx, func(v *voice.Settings) (map[string]any, error) {
		return map[string]any{"action": "route"}, v.SetRoute(in.Body.Enabled, voice.Route(in.Body.Route))
	})
}

func (s *Server) adminCreateVoiceChannel(ctx context.Context, in *voiceChannelCreateInput) (*voiceAdminOutput, error) {
	ch, _, err := s.voiceChannelOf(in.Body)
	if err != nil {
		return nil, err
	}
	return s.changeVoice(ctx, func(v *voice.Settings) (map[string]any, error) {
		added, err := v.AddChannel(ch)
		return map[string]any{"action": "create", "channel_id": added.ID, "type": added.Type, "key_changed": true}, err
	})
}

func (s *Server) adminUpdateVoiceChannel(ctx context.Context, in *voiceChannelUpdateInput) (*voiceAdminOutput, error) {
	ch, keyGiven, err := s.voiceChannelOf(in.Body)
	if err != nil {
		return nil, err
	}
	return s.changeVoice(ctx, func(v *voice.Settings) (map[string]any, error) {
		saved, err := v.UpdateChannel(in.ID, ch, keyGiven)
		return map[string]any{"action": "update", "channel_id": in.ID, "type": saved.Type, "key_changed": keyGiven}, err
	})
}

func (s *Server) adminDeleteVoiceChannel(ctx context.Context, in *voiceChannelDeleteInput) (*voiceAdminOutput, error) {
	return s.changeVoice(ctx, func(v *voice.Settings) (map[string]any, error) {
		ch, _ := v.Channel(in.ID)
		return map[string]any{"action": "delete", "channel_id": in.ID, "type": ch.Type}, v.DeleteChannel(in.ID)
	})
}

// voiceChannelOf builds a channel from the input, sealing a new key; keyGiven reports one.
func (s *Server) voiceChannelOf(b VoiceChannelInput) (voice.Channel, bool, error) {
	ch := voice.Channel{Name: b.Name, Type: b.Type, Models: b.Models, BaseURL: b.BaseURL, NoiseReduction: b.NoiseReduction, Delay: b.Delay, Transport: b.Transport}
	keyGiven, err := s.sealVoiceKey(&ch, b.APIKey)
	return ch, keyGiven, err
}

// sealVoiceKey seals a typed-in key into ch; empty keeps none. It reports whether there was one.
func (s *Server) sealVoiceKey(ch *voice.Channel, apiKey string) (bool, error) {
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return false, nil
	}
	box, err := s.box.Seal(key)
	if err != nil {
		return false, fail(http.StatusServiceUnavailable, "no_secret_key", "服务没有配置 AGENT_TEAMS_SECRET_KEY，不能保存 API Key")
	}
	ch.SealedKey, ch.KeyLast4 = box, voice.Last4(key)
	return true, nil
}

// voiceRuleErr maps a refused change to its HTTP error.
func voiceRuleErr(err error) error {
	var e *voice.RuleError
	if !errors.As(err, &e) {
		return err
	}
	switch e.Kind {
	case voice.NotFound:
		return failMsg(http.StatusNotFound, "not_found", e.Text)
	case voice.Conflict:
		return failMsg(http.StatusConflict, "voice_channel_in_use", e.Text)
	}
	return invalidField(e.Field, e.Text)
}

func (s *Server) adminTestVoice(ctx context.Context, in *voiceTestInput) (*voiceTestOutput, error) {
	admin, err := requireAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.rateLimit(ctx, "voice-test:"+admin.User.ID, 10, time.Minute); err != nil {
		return nil, err
	}
	b := in.Body
	model := strings.TrimSpace(b.Model)
	ch := voice.Channel{Type: b.Type, Models: []string{model}, BaseURL: b.BaseURL, NoiseReduction: b.NoiseReduction, Delay: b.Delay, Transport: b.Transport}
	keyGiven, err := s.sealVoiceKey(&ch, b.APIKey)
	if err != nil {
		return nil, err
	}
	v, err := s.voiceSettings(ctx)
	if err != nil {
		return nil, err
	}
	if ch, err = v.TestTarget(b.ChannelID, ch, keyGiven); err != nil {
		return nil, voiceRuleErr(err)
	}
	key, err := s.voiceKey(ch)
	if err != nil {
		return nil, err
	}
	p, _ := voice.Lookup(ch.Type)
	start := time.Now()
	err = p.Test(ctx, s.voiceHTTP(), ch, key, ch.Models[0])
	latency := time.Since(start).Milliseconds()
	s.audit(ctx, admin.User.ID, "voice_test", "settings", voiceSettingKey,
		map[string]any{"channel_id": b.ChannelID, "type": ch.Type, "model": ch.Models[0], "ok": err == nil, "latency_ms": latency})
	if err != nil {
		return nil, s.voiceErr(err)
	}
	out := &voiceTestOutput{}
	out.Body.OK, out.Body.Model, out.Body.LatencyMS = true, ch.Models[0], latency
	return out, nil
}

func (s *Server) voiceKey(ch voice.Channel) (string, error) {
	if ch.SealedKey == "" {
		return "", fail(http.StatusBadRequest, "voice_no_key", "还没有保存 API Key")
	}
	key, err := s.box.Open(ch.SealedKey)
	if err != nil {
		return "", fail(http.StatusServiceUnavailable, "voice_unseal", "无法解密已保存的 API Key，请重新填写")
	}
	return key, nil
}

func (s *Server) voiceConfig(ctx context.Context, _ *struct{}) (*voiceConfigOutput, error) {
	if _, err := requireUser(ctx); err != nil {
		return nil, err
	}
	v, err := s.voiceSettings(ctx)
	if err != nil {
		return nil, err
	}
	ch, _, ok := s.voiceRouted(v)
	if !ok {
		return &voiceConfigOutput{Body: VoiceConfig{Languages: []voice.Language{}}}, nil
	}
	p, _ := voice.Lookup(ch.Type)
	langs := append([]voice.Language{}, p.Info().Languages...)
	return &voiceConfigOutput{Body: VoiceConfig{Enabled: true, Provider: ch.Type, Transport: ch.Transport, Languages: langs}}, nil
}

func (s *Server) voiceSession(ctx context.Context, in *voiceSessionInput) (*voiceSessionOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	lang := strings.ToLower(strings.TrimSpace(in.Body.Language))
	if !voice.KnownLanguage(lang) {
		return nil, invalidf([]FieldError{{Path: "language", Message: "不支持这个语言"}}, "不支持这个语言：{language}", "language", lang)
	}
	if lang == "" {
		lang = "auto"
	}
	v, err := s.voiceSettings(ctx)
	if err != nil {
		return nil, err
	}
	ch, model, ok := s.voiceRouted(v)
	if !ok {
		return nil, fail(http.StatusNotFound, "voice_disabled", "管理员没有开启语音输入")
	}
	direct, ok := voice.DirectFor(ch)
	if !ok {
		return nil, fail(http.StatusConflict, "voice_no_direct", "当前语音渠道不支持浏览器直连")
	}
	if err := s.rateLimit(ctx, "voice-session:"+p.User.ID, 20, time.Minute); err != nil {
		return nil, err
	}
	key, err := s.voiceKey(ch)
	if err != nil {
		return nil, err
	}
	secret, err := direct.Mint(ctx, s.voiceHTTP(), ch, key, voice.Request{Model: model, Language: lang})
	s.audit(ctx, p.User.ID, "voice_session", "voice", secret.SessionID, map[string]any{"channel_id": ch.ID, "type": ch.Type, "model": model, "language": lang, "ok": err == nil})
	if err != nil {
		return nil, s.voiceErr(err)
	}
	return &voiceSessionOutput{Body: VoiceSession{Provider: ch.Type, Transport: "webrtc", ConnectURL: direct.ConnectURL(ch), ClientSecret: secret.Value,
		ExpiresAt: secret.ExpiresAt, Model: model, Language: lang, ClientCommits: voice.ClientCommits(model)}}, nil
}

// voiceErr maps a failed upstream call (test, client secret) to its HTTP error.
func (s *Server) voiceErr(err error) error {
	var e *voice.Error
	if errors.As(err, &e) {
		s.log.Warn("voice: upstream call", "service", e.Service, "status", e.Status, "code", e.Code, "msg", e.Message)
	}
	code, text := voice.Describe(err)
	status := http.StatusBadGateway
	if code == "voice_busy" {
		status = http.StatusServiceUnavailable
	}
	return failMsg(status, code, msg.T("语音服务出错：{reason}", "reason", text))
}

// voiceHTTPClient calls the providers' HTTP APIs (client secrets).
var voiceHTTPClient = &http.Client{Timeout: 15 * time.Second}

func (s *Server) voiceHTTP() *http.Client { return voiceHTTPClient }
