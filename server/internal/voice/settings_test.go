package voice

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

func load(t *testing.T, raw string) Settings {
	t.Helper()
	var s Settings
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func ruleKind(t *testing.T, err error) (RuleKind, string) {
	t.Helper()
	var e *RuleError
	if !errors.As(err, &e) {
		t.Fatalf("not a rule error: %v", err)
	}
	return e.Kind, e.Field
}

func TestLegacySettingsBecomeAChannel(t *testing.T) {
	s := load(t, `{"enabled":true,"provider":"openai","sealed_key":"sealed-1","key_last4":"9876","model":"gpt-live-transcribe",
		"base_url":"https://proxy.example/v1","noise_reduction":"far_field","delay":"low","transport":"webrtc","updated_at":"2026-12-01T00:00:00Z"}`)
	want := Channel{ID: "openai", Name: "OpenAI", Type: "openai", Models: []string{"gpt-live-transcribe"}, SealedKey: "sealed-1", KeyLast4: "9876",
		BaseURL: "https://proxy.example/v1", NoiseReduction: "far_field", Delay: "low", Transport: "webrtc"}
	if !s.Enabled || len(s.Channels) != 1 || !channelEqual(s.Channels[0], want) || s.Route != (Route{ChannelID: "openai", Model: "gpt-live-transcribe"}) || s.UpdatedAt.IsZero() {
		t.Fatalf("migrated %+v", s)
	}
	if ch, model, ok := s.Routed(); !ok || ch.ID != "openai" || model != "gpt-live-transcribe" {
		t.Fatalf("routed %+v %s %v", ch, model, ok)
	}
	// Saved again, it is the new shape and reads back the same.
	raw, _ := json.Marshal(s)
	again := load(t, string(raw))
	if len(again.Channels) != 1 || !channelEqual(again.Channels[0], want) || again.Route != s.Route {
		t.Fatalf("round trip %s", raw)
	}
	var top map[string]json.RawMessage
	_ = json.Unmarshal(raw, &top)
	if _, ok := top["sealed_key"]; ok {
		t.Fatalf("old fields written: %s", raw)
	}

	// The old form without a key (saved switched off): a channel without key, route set, defaults filled.
	s = load(t, `{"enabled":false,"provider":"openai","model":"gpt-realtime-whisper","noise_reduction":"near_field"}`)
	if len(s.Channels) != 1 || s.Channels[0].SealedKey != "" || s.Channels[0].Transport != TransportRelay || s.Route.ChannelID != "openai" || s.Enabled {
		t.Fatalf("keyless %+v", s)
	}
	if s.Channels[0].Usable() {
		t.Fatal("keyless channel usable")
	}
	// Nothing saved yet, or an empty object: no channels, no route.
	for _, raw := range []string{`{}`, `{"enabled":false,"route":{"channel_id":"","model":""},"channels":[]}`} {
		s = load(t, raw)
		if len(s.Channels) != 0 || s.Route != (Route{}) {
			t.Fatalf("%s → %+v", raw, s)
		}
		if _, _, ok := s.Routed(); ok {
			t.Fatal("empty settings routed")
		}
	}
}

func channelEqual(a, b Channel) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Type == b.Type && slices.Equal(a.Models, b.Models) && a.SealedKey == b.SealedKey &&
		a.KeyLast4 == b.KeyLast4 && a.BaseURL == b.BaseURL && a.NoiseReduction == b.NoiseReduction && a.Delay == b.Delay && a.Transport == b.Transport
}

func TestChannelRules(t *testing.T) {
	var s Settings
	if _, err := s.AddChannel(Channel{Type: "openai"}); err == nil {
		t.Fatal("added without a key")
	}
	if _, err := s.AddChannel(Channel{Type: "carrier-pigeon", SealedKey: "k"}); err == nil {
		t.Fatal("unknown type")
	}
	if _, err := s.AddChannel(Channel{Type: "openai", SealedKey: "k", BaseURL: "api.openai.com"}); err == nil {
		t.Fatal("bad base url")
	}
	if _, err := s.AddChannel(Channel{Type: "openai", SealedKey: "k", Models: []string{"bad model!"}}); err == nil {
		t.Fatal("bad model")
	}
	oa, err := s.AddChannel(Channel{Name: " 主 ", Type: "openai", SealedKey: "k1", KeyLast4: "aaaa"})
	if err != nil || len(oa.ID) != 8 || oa.Name != "主" || !slices.Equal(oa.Models, []string{DefaultModel}) || oa.NoiseReduction != NoiseNear || oa.Transport != TransportRelay {
		t.Fatalf("openai %+v %v", oa, err)
	}
	if s.Route != (Route{ChannelID: oa.ID, Model: DefaultModel}) {
		t.Fatalf("first channel not routed: %+v", s.Route)
	}
	db, err := s.AddChannel(Channel{Type: "doubao", SealedKey: "k2", Models: []string{"volc.seedasr.sauc.duration", " volc.bigasr.sauc.duration", "volc.seedasr.sauc.duration"},
		BaseURL: "https://x.example", NoiseReduction: NoiseFar, Delay: "low", Transport: TransportWebRTC})
	if err != nil || db.Name != "豆包（火山引擎）" || len(db.Models) != 2 || db.BaseURL != "" || db.NoiseReduction != "" || db.Delay != "" || db.Transport != TransportRelay {
		t.Fatalf("doubao %+v %v", db, err)
	}
	if s.Route.ChannelID != oa.ID {
		t.Fatal("second channel took the route")
	}

	// Update: the key stays unless a new one is given, but not for another address; the type is fixed.
	if _, err := s.UpdateChannel(oa.ID, Channel{Type: "doubao"}, false); err == nil {
		t.Fatal("type changed")
	}
	if _, err := s.UpdateChannel(oa.ID, Channel{Type: "openai", BaseURL: "https://attacker.example/v1"}, false); !errors.Is(err, ErrKeyMoved) {
		t.Fatalf("key moved: %v", err)
	}
	up, err := s.UpdateChannel(oa.ID, Channel{Name: "OpenAI 2", Models: []string{DefaultModel, "gpt-4o-transcribe"}, Delay: "low"}, false)
	if err != nil || up.SealedKey != "k1" || up.KeyLast4 != "aaaa" || up.Name != "OpenAI 2" || up.Delay != "low" {
		t.Fatalf("update %+v %v", up, err)
	}
	if up, err = s.UpdateChannel(oa.ID, Channel{Type: "openai", Models: up.Models, BaseURL: "https://proxy.example/v1", SealedKey: "k3", KeyLast4: "cccc"}, true); err != nil || up.SealedKey != "k3" {
		t.Fatalf("new key %+v %v", up, err)
	}
	if _, err := s.UpdateChannel(oa.ID, Channel{Type: "openai", Models: []string{"gpt-4o-transcribe"}, BaseURL: up.BaseURL}, false); err == nil {
		t.Fatal("removed the routed model")
	} else if k, f := ruleKind(t, err); k != Invalid || f != "models" {
		t.Fatalf("routed model %v %s", k, f)
	}
	if _, err := s.UpdateChannel("nope", Channel{}, false); err == nil {
		t.Fatal("updated a missing channel")
	} else if k, _ := ruleKind(t, err); k != NotFound {
		t.Fatal("missing channel kind")
	}

	// Route: an existing channel's model; switching on needs its key.
	for _, r := range []Route{{ChannelID: "nope", Model: DefaultModel}, {ChannelID: db.ID, Model: DefaultModel}, {}} {
		if err := s.SetRoute(true, r); err == nil {
			t.Fatalf("route %+v accepted", r)
		}
	}
	if err := s.SetRoute(true, Route{ChannelID: db.ID, Model: "volc.bigasr.sauc.duration"}); err != nil || !s.Enabled || s.Route.ChannelID != db.ID {
		t.Fatalf("switch %v %+v", err, s)
	}
	if err := s.SetRoute(false, Route{}); err != nil || s.Enabled {
		t.Fatalf("off %v", err)
	}
	_ = s.SetRoute(true, Route{ChannelID: db.ID, Model: "volc.bigasr.sauc.duration"})

	// Delete: never the routed channel.
	if err := s.DeleteChannel(db.ID); err == nil {
		t.Fatal("deleted the routed channel")
	} else if k, _ := ruleKind(t, err); k != Conflict {
		t.Fatal("routed delete kind")
	}
	if err := s.DeleteChannel(oa.ID); err != nil || len(s.Channels) != 1 {
		t.Fatalf("delete %v %+v", err, s.Channels)
	}
	if err := s.DeleteChannel(oa.ID); err == nil {
		t.Fatal("deleted twice")
	}
	keyless := Settings{Channels: []Channel{{ID: "x", Type: "openai", Models: []string{DefaultModel}}}}
	if err := keyless.SetRoute(true, Route{ChannelID: "x", Model: DefaultModel}); err == nil {
		t.Fatal("enabled a channel without key")
	}
	if err := keyless.SetRoute(false, Route{ChannelID: "x", Model: DefaultModel}); err != nil {
		t.Fatalf("route while off: %v", err)
	}
}

func TestTestTarget(t *testing.T) {
	var s Settings
	oa, _ := s.AddChannel(Channel{Type: "openai", SealedKey: "k1", BaseURL: "https://proxy.example/v1"})
	cases := []struct {
		id   string
		ch   Channel
		key  bool
		want string // sealed key used, "" = refused
	}{
		{"", Channel{Type: "openai", SealedKey: "typed"}, true, "typed"},
		{"", Channel{Type: "openai"}, false, ""},
		{oa.ID, Channel{Type: "openai", BaseURL: "https://proxy.example/v1/"}, false, "k1"},
		{oa.ID, Channel{Type: "openai"}, false, ""}, // another address
		{oa.ID, Channel{Type: "doubao"}, false, ""}, // another type
		{"nope", Channel{Type: "openai"}, false, ""},
	}
	for _, c := range cases {
		got, err := s.TestTarget(c.id, c.ch, c.key)
		if (c.want == "") != (err != nil) || got.SealedKey != c.want {
			t.Errorf("%+v → %+v %v", c, got, err)
		}
	}
}

func TestTypes(t *testing.T) {
	types := Types()
	if len(types) != 2 || types[0].Type != "doubao" || types[1].Type != "openai" {
		t.Fatalf("types %+v", types)
	}
	db, oa := types[0], types[1]
	if db.DefaultModel != "volc.seedasr.sauc.duration" || len(db.Models) != 4 || len(db.Languages) != 0 || len(db.Options) != 0 ||
		!slices.Equal(db.Transports, []string{TransportRelay}) {
		t.Fatalf("doubao %+v", db)
	}
	if !slices.Contains(oa.Options, OptBaseURL) || !slices.Contains(oa.Transports, TransportWebRTC) || len(oa.Languages) < 10 {
		t.Fatalf("openai %+v", oa)
	}
	if _, ok := DirectFor(Channel{Type: "openai"}); !ok {
		t.Fatal("openai has no direct mode")
	}
	if _, ok := DirectFor(Channel{Type: "doubao"}); ok {
		t.Fatal("doubao has a direct mode")
	}
}
