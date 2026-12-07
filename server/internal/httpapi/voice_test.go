package httpapi

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/voice"
)

// fakeOpenAI records client secret requests and answers like POST /v1/realtime/client_secrets.
type fakeOpenAI struct {
	mu     sync.Mutex
	bodies []map[string]any
	auths  []string
}

func (f *fakeOpenAI) start(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v1/realtime/client_secrets" {
			w.WriteHeader(404)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(raw, &b)
		f.mu.Lock()
		f.bodies = append(f.bodies, b)
		f.auths = append(f.auths, r.Header.Get("Authorization"))
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer sk-live-abcd9876" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_api_key","message":"Incorrect API key provided"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"value":"ek_test_1","expires_at":1900000000,"session":{"id":"sess_abc","object":"realtime.transcription_session","type":"transcription"}}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (f *fakeOpenAI) last() (map[string]any, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bodies[len(f.bodies)-1], f.auths[len(f.auths)-1]
}

// voiceChannel adds a channel as admin and returns its id.
func voiceChannel(t *testing.T, admin *client, body map[string]any) string {
	t.Helper()
	var v VoiceAdmin
	admin.must(200, "POST", "/api/admin/voice/channels", body, &v)
	return v.Channels[len(v.Channels)-1].ID
}

// enableVoice adds an OpenAI channel for base and routes voice input to its first model.
func enableVoice(t *testing.T, admin *client, base, key string, extra map[string]any) string {
	t.Helper()
	body := map[string]any{"name": "OpenAI", "type": "openai", "api_key": key, "base_url": base}
	maps.Copy(body, extra)
	id := voiceChannel(t, admin, body)
	var v VoiceAdmin
	admin.must(200, "GET", "/api/admin/voice", nil, &v)
	admin.must(200, "PUT", "/api/admin/voice", map[string]any{"enabled": true, "route": map[string]any{"channel_id": id, "model": v.Route.Model}}, nil)
	return id
}

func TestVoiceAdminConfig(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.signUp("a@example.com")
	user, _ := h.signUp("b@example.com")
	oa := (&fakeOpenAI{}).start(t)

	for _, r := range []response{user.do("GET", "/api/admin/voice", nil), user.do("PUT", "/api/admin/voice", map[string]any{"enabled": false}),
		user.do("POST", "/api/admin/voice/test", map[string]any{"type": "openai"}), user.do("POST", "/api/admin/voice/channels", map[string]any{"type": "openai"}),
		user.do("PUT", "/api/admin/voice/channels/x", map[string]any{"type": "openai"}), user.do("DELETE", "/api/admin/voice/channels/x", nil)} {
		if r.Status != 403 {
			t.Fatalf("non-admin = %d", r.Status)
		}
	}
	var v VoiceAdmin
	admin.must(200, "GET", "/api/admin/voice", nil, &v)
	if v.Enabled || v.Usable || len(v.Channels) != 0 || len(v.Types) != 2 || v.Types[1].Type != "openai" || v.Types[1].DefaultModel != voice.DefaultModel ||
		v.Types[0].Type != "doubao" || len(v.Types[0].Options) != 0 || len(v.Types[1].Options) != 4 {
		t.Fatalf("defaults %+v", v)
	}
	if r := admin.do("PUT", "/api/admin/voice", map[string]any{"enabled": true}); r.Status != 422 {
		t.Fatalf("enable without channel = %d", r.Status)
	}
	for name, body := range map[string]map[string]any{
		"no key":       {"name": "x", "type": "openai"},
		"bad base url": {"name": "x", "type": "openai", "api_key": "sk-live-abcd9876", "base_url": "api.openai.com"},
		"bad type":     {"name": "x", "type": "carrier-pigeon", "api_key": "k"},
	} {
		if r := admin.do("POST", "/api/admin/voice/channels", body); r.Status != 422 {
			t.Fatalf("%s = %d %s", name, r.Status, r.Body)
		}
	}
	id := voiceChannel(t, admin, map[string]any{"name": "OpenAI", "type": "openai", "api_key": "sk-live-abcd9876", "base_url": oa.URL + "/v1"})
	admin.must(200, "GET", "/api/admin/voice", nil, &v)
	if v.Route.ChannelID != id || v.Route.Model != voice.DefaultModel || v.Enabled || v.Usable {
		t.Fatalf("first channel %+v", v)
	}
	if c := v.Channels[0]; !c.KeySet || c.KeyLast4 != "9876" || !c.Usable || c.NoiseReduction != "near_field" || c.Transport != "relay" {
		t.Fatalf("channel %+v", c)
	}
	admin.must(200, "PUT", "/api/admin/voice", map[string]any{"enabled": true, "route": map[string]any{"channel_id": id, "model": voice.DefaultModel}}, &v)
	if !v.Usable || !v.Enabled {
		t.Fatalf("enabled %+v", v)
	}
	r := admin.do("GET", "/api/admin/voice", nil)
	if strings.Contains(string(r.Body), "sk-live") || strings.Contains(string(r.Body), "sealed") {
		t.Fatalf("key leaked: %s", r.Body)
	}
	var stored voice.Settings
	if _, err := h.db.Setting(t.Context(), "voice", &stored); err != nil || stored.Channels[0].SealedKey == "" || strings.Contains(stored.Channels[0].SealedKey, "abcd9876") {
		t.Fatalf("stored %+v %v", stored, err)
	}
	if plain, err := h.server.box.Open(stored.Channels[0].SealedKey); err != nil || plain != "sk-live-abcd9876" {
		t.Fatalf("unseal %q %v", plain, err)
	}
	// Saving without api_key keeps the key.
	admin.must(200, "PUT", "/api/admin/voice/channels/"+id, map[string]any{"name": "OpenAI", "type": "openai", "base_url": oa.URL + "/v1", "delay": "low",
		"models": []string{voice.DefaultModel, "gpt-4o-transcribe"}}, &v)
	if c := v.Channels[0]; !c.KeySet || c.Delay != "low" || len(c.Models) != 2 {
		t.Fatalf("kept %+v", c)
	}
	// The saved key is only ever sent to the address it was saved for: moving the base URL (or
	// testing against another one) needs the key typed again.
	for _, r := range []response{
		admin.do("PUT", "/api/admin/voice/channels/"+id, map[string]any{"name": "OpenAI", "type": "openai", "base_url": "https://attacker.example/v1"}),
		admin.do("PUT", "/api/admin/voice/channels/"+id, map[string]any{"name": "OpenAI", "type": "openai"}),
		admin.do("POST", "/api/admin/voice/test", map[string]any{"channel_id": id, "type": "openai", "base_url": "https://attacker.example/v1"}),
	} {
		if r.Status != 422 {
			t.Fatalf("saved key sent elsewhere = %d %s", r.Status, r.Body)
		}
	}
	// The type can't change, and the routed model can't be removed.
	if r := admin.do("PUT", "/api/admin/voice/channels/"+id, map[string]any{"type": "doubao", "base_url": oa.URL + "/v1"}); r.Status != 422 {
		t.Fatalf("type change = %d", r.Status)
	}
	if r := admin.do("PUT", "/api/admin/voice/channels/"+id, map[string]any{"type": "openai", "base_url": oa.URL + "/v1", "models": []string{"gpt-4o-transcribe"}}); r.Status != 422 {
		t.Fatalf("routed model removed = %d", r.Status)
	}
	if r := admin.do("PUT", "/api/admin/voice/channels/nope", map[string]any{"type": "openai"}); r.Status != 404 {
		t.Fatalf("missing channel = %d", r.Status)
	}
	// Route to a model the channel doesn't have, or a missing channel.
	for _, route := range []map[string]any{{"channel_id": id, "model": "gpt-9"}, {"channel_id": "nope", "model": voice.DefaultModel}} {
		if r := admin.do("PUT", "/api/admin/voice", map[string]any{"enabled": true, "route": route}); r.Status != 422 {
			t.Fatalf("route %v = %d", route, r.Status)
		}
	}
	var test struct {
		OK        bool   `json:"ok"`
		Model     string `json:"model"`
		LatencyMS *int64 `json:"latency_ms"`
	}
	admin.must(200, "POST", "/api/admin/voice/test", map[string]any{"channel_id": id, "type": "openai", "model": "gpt-4o-transcribe", "base_url": oa.URL + "/v1"}, &test)
	if !test.OK || test.Model != "gpt-4o-transcribe" || test.LatencyMS == nil {
		t.Fatalf("test %+v", test)
	}
	if r := admin.do("POST", "/api/admin/voice/test", map[string]any{"type": "openai", "api_key": "sk-wrong", "base_url": oa.URL + "/v1"}); r.Status != 502 || r.apiError(t).Code != "voice_key_rejected" {
		t.Fatalf("wrong key test = %d %s", r.Status, r.Body)
	}
	if r := admin.do("POST", "/api/admin/voice/test", map[string]any{"type": "openai", "base_url": oa.URL + "/v1"}); r.Status != 422 {
		t.Fatalf("test without any key = %d", r.Status)
	}

	// A second channel; the routed one can't be deleted until the route moves.
	other := voiceChannel(t, admin, map[string]any{"name": "备用", "type": "openai", "api_key": "sk-live-abcd9876", "base_url": oa.URL + "/v1"})
	if r := admin.do("DELETE", "/api/admin/voice/channels/"+id, nil); r.Status != 409 || r.apiError(t).Code != "voice_channel_in_use" {
		t.Fatalf("delete routed = %d %s", r.Status, r.Body)
	}
	admin.must(200, "PUT", "/api/admin/voice", map[string]any{"enabled": true, "route": map[string]any{"channel_id": other, "model": voice.DefaultModel}}, nil)
	admin.must(200, "DELETE", "/api/admin/voice/channels/"+id, nil, &v)
	if len(v.Channels) != 1 || v.Channels[0].ID != other || !v.Usable {
		t.Fatalf("after delete %+v", v)
	}
	if r := admin.do("DELETE", "/api/admin/voice/channels/"+id, nil); r.Status != 404 {
		t.Fatalf("delete twice = %d", r.Status)
	}

	var audit struct {
		Items []map[string]any `json:"items"`
	}
	admin.must(200, "GET", "/api/admin/audit?action=voice_settings_change", nil, &audit)
	if len(audit.Items) != 6 || strings.Contains(string(admin.do("GET", "/api/admin/audit", nil).Body), "abcd9876") {
		t.Fatalf("audit %d %+v", len(audit.Items), audit)
	}
	admin.must(200, "GET", "/api/admin/audit?action=voice_test", nil, &audit)
	if len(audit.Items) != 2 {
		t.Fatalf("test audit %+v", audit)
	}
}

// A configuration saved before channels existed keeps working and is saved in the new shape.
func TestVoiceLegacySettings(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.signUp("a@example.com")
	user, _ := h.signUp("b@example.com")
	oa := (&fakeOpenAI{}).start(t)
	sealed, err := h.server.box.Seal("sk-live-abcd9876")
	if err != nil {
		t.Fatal(err)
	}
	legacy := map[string]any{"enabled": true, "provider": "openai", "sealed_key": sealed, "key_last4": "9876", "model": voice.DefaultModel,
		"base_url": oa.URL + "/v1", "noise_reduction": "near_field", "delay": "low", "transport": "relay"}
	if err := h.db.SaveSetting(t.Context(), "voice", legacy); err != nil {
		t.Fatal(err)
	}
	var v VoiceAdmin
	admin.must(200, "GET", "/api/admin/voice", nil, &v)
	if !v.Usable || len(v.Channels) != 1 || v.Channels[0].Name != "OpenAI" || v.Channels[0].KeyLast4 != "9876" || v.Route.ChannelID != v.Channels[0].ID {
		t.Fatalf("legacy %+v", v)
	}
	var cfg VoiceConfig
	user.must(200, "GET", "/api/voice/config", nil, &cfg)
	if !cfg.Enabled || cfg.Provider != "openai" || cfg.Transport != "relay" {
		t.Fatalf("legacy config %+v", cfg)
	}
	var s VoiceSession
	user.must(200, "POST", "/api/voice/session", map[string]any{"language": "zh"}, &s)
	admin.must(200, "PUT", "/api/admin/voice", map[string]any{"enabled": true, "route": map[string]any{"channel_id": v.Channels[0].ID, "model": voice.DefaultModel}}, nil)
	var raw map[string]any
	if _, err := h.db.Setting(t.Context(), "voice", &raw); err != nil || raw["channels"] == nil || raw["sealed_key"] != nil {
		t.Fatalf("saved %v %v", raw, err)
	}
}

func TestVoiceSession(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.signUp("a@example.com")
	user, u := h.signUp("b@example.com")
	fake := &fakeOpenAI{}
	oa := fake.start(t)

	var cfg VoiceConfig
	user.must(200, "GET", "/api/voice/config", nil, &cfg)
	if cfg.Enabled || len(cfg.Languages) != 0 {
		t.Fatalf("unconfigured %+v", cfg)
	}
	if r := user.do("POST", "/api/voice/session", map[string]any{}); r.Status != 404 {
		t.Fatalf("disabled session = %d", r.Status)
	}
	if r := h.client().do("GET", "/api/voice/config", nil); r.Status != 401 {
		t.Fatalf("anonymous config = %d", r.Status)
	}
	id := enableVoice(t, admin, oa.URL+"/v1", "sk-live-abcd9876", map[string]any{"delay": "low"})
	user.must(200, "GET", "/api/voice/config", nil, &cfg)
	if !cfg.Enabled || len(cfg.Languages) < 10 || cfg.Languages[0].Code != "zh" {
		t.Fatalf("config %+v", cfg)
	}
	r := user.do("GET", "/api/voice/config", nil)
	if strings.Contains(string(r.Body), "sk-") || strings.Contains(string(r.Body), oa.URL) {
		t.Fatalf("config leaks: %s", r.Body)
	}

	var s VoiceSession
	user.must(200, "POST", "/api/voice/session", map[string]any{"language": "zh"}, &s)
	if s.ClientSecret != "ek_test_1" || s.ExpiresAt != 1900000000 || s.Transport != "webrtc" || s.ConnectURL != oa.URL+"/v1/realtime/calls" ||
		!s.ClientCommits || s.Model != voice.DefaultModel || s.Language != "zh" {
		t.Fatalf("session %+v", s)
	}
	body, auth := fake.last()
	if auth != "Bearer sk-live-abcd9876" {
		t.Fatalf("auth %s", auth)
	}
	tr := body["session"].(map[string]any)["audio"].(map[string]any)["input"].(map[string]any)
	if tr["turn_detection"] != nil {
		t.Fatalf("turn detection %v", tr)
	}
	want := map[string]any{"model": "gpt-realtime-whisper", "language": "zh", "delay": "low"}
	got := tr["transcription"].(map[string]any)
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("transcription %v", got)
		}
	}
	user.must(200, "POST", "/api/voice/session", map[string]any{"language": "auto"}, &s)
	body, _ = fake.last()
	got = body["session"].(map[string]any)["audio"].(map[string]any)["input"].(map[string]any)["transcription"].(map[string]any)
	if _, ok := got["language"]; ok || s.Language != "auto" {
		t.Fatalf("auto sent a language: %v", got)
	}
	if r := user.do("POST", "/api/voice/session", map[string]any{"language": "klingon"}); r.Status != 422 {
		t.Fatalf("unknown language = %d", r.Status)
	}
	var audit struct {
		Items []map[string]any `json:"items"`
	}
	admin.must(200, "GET", "/api/admin/audit?action=voice_session&user="+u.ID, nil, &audit)
	if len(audit.Items) != 2 || strings.Contains(string(admin.do("GET", "/api/admin/audit?action=voice_session", nil).Body), "ek_test") {
		t.Fatalf("audit %+v", audit)
	}

	// Per-user rate limit: 20 per minute (2 used above).
	for i := 0; i < 18; i++ {
		user.must(200, "POST", "/api/voice/session", map[string]any{}, nil)
	}
	if r := user.do("POST", "/api/voice/session", map[string]any{}); r.Status != 429 || r.Header.Get("Retry-After") == "" {
		t.Fatalf("21st session = %d", r.Status)
	}
	admin.must(200, "POST", "/api/voice/session", map[string]any{}, nil) // another user's budget

	admin.must(200, "PUT", "/api/admin/voice", map[string]any{"enabled": false, "route": map[string]any{"channel_id": id, "model": voice.DefaultModel}}, nil)
	user.must(200, "GET", "/api/voice/config", nil, &cfg)
	if cfg.Enabled {
		t.Fatal("still enabled")
	}
}

func TestVoiceUpstreamRejectsKey(t *testing.T) {
	h := newHarness(t)
	admin, _ := h.signUp("a@example.com")
	oa := (&fakeOpenAI{}).start(t)
	enableVoice(t, admin, oa.URL+"/v1", "sk-revoked-0000", nil)
	r := admin.do("POST", "/api/voice/session", map[string]any{"language": "en"})
	if r.Status != 502 || r.apiError(t).Code != "voice_key_rejected" || strings.Contains(string(r.Body), "sk-") {
		t.Fatalf("rejected = %d %s", r.Status, r.Body)
	}
}
