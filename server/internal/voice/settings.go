package voice

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// Settings is the admin configuration kept in at_settings["voice"]: the channels (each a
// provider type with its own sealed key) and the route the composers use.
type Settings struct {
	Enabled   bool      `json:"enabled"`
	Route     Route     `json:"route"`
	Channels  []Channel `json:"channels"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Route is the channel and model voice input currently goes to.
type Route struct {
	ChannelID string `json:"channel_id"`
	Model     string `json:"model"`
}

// Channel is one configured speech-to-text service. SealedKey is the API key sealed with the
// server's SecretBox; BaseURL, NoiseReduction, Delay and Transport are only kept for types whose
// TypeInfo.Options name them.
type Channel struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	Models         []string `json:"models"`
	SealedKey      string   `json:"sealed_key,omitempty"`
	KeyLast4       string   `json:"key_last4,omitempty"`
	BaseURL        string   `json:"base_url,omitempty"`
	NoiseReduction string   `json:"noise_reduction,omitempty"`
	Delay          string   `json:"delay,omitempty"`
	Transport      string   `json:"transport,omitempty"`
}

// legacyChannelID is the id the single OpenAI configuration gets when it is read as a channel
// (fixed, so the route stays valid across reads until the settings are saved in the new shape).
const legacyChannelID = "openai"

// UnmarshalJSON reads the current shape and the old single-OpenAI one (top-level sealed_key,
// model, base_url…, no channels), which becomes a channel named OpenAI that the route points to.
func (s *Settings) UnmarshalJSON(b []byte) error {
	type current Settings
	var raw struct {
		current
		SealedKey      string `json:"sealed_key"`
		KeyLast4       string `json:"key_last4"`
		Model          string `json:"model"`
		BaseURL        string `json:"base_url"`
		NoiseReduction string `json:"noise_reduction"`
		Delay          string `json:"delay"`
		Transport      string `json:"transport"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*s = Settings(raw.current)
	if s.Channels != nil || (raw.SealedKey == "" && raw.Model == "") {
		return nil
	}
	ch := Channel{ID: legacyChannelID, Name: "OpenAI", Type: "openai", Models: []string{raw.Model}, SealedKey: raw.SealedKey, KeyLast4: raw.KeyLast4,
		BaseURL: raw.BaseURL, NoiseReduction: raw.NoiseReduction, Delay: raw.Delay, Transport: raw.Transport}
	if raw.Model == "" {
		ch.Models = nil
	}
	_ = normalize(&ch) // the old form only held values it validated itself
	s.Channels = []Channel{ch}
	s.Route = Route{ChannelID: ch.ID, Model: ch.Models[0]}
	return nil
}

// RuleKind is how a refused change maps to an HTTP status.
type RuleKind int

const (
	Invalid  RuleKind = iota // 422, on Field
	NotFound                 // 404
	Conflict                 // 409
)

// RuleError is a configuration change the rules refuse.
type RuleError struct {
	Kind  RuleKind
	Field string
	Text  msg.Text
}

func (e *RuleError) Error() string { return e.Text.String() }

func invalid(field, key string, kv ...any) error {
	return &RuleError{Kind: Invalid, Field: field, Text: msg.T(key, kv...)}
}

var errNoChannel = &RuleError{Kind: NotFound, Text: msg.T("没有这个语音渠道")}

// ErrKeyMoved: the saved key is only ever sent to the address it was saved for.
var ErrKeyMoved = invalid("api_key", "改了服务地址，要重新填写 API Key（已保存的 Key 只发往保存时的地址）")

var modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,99}$`)

const maxModels = 20

// normalize checks the fields every type shares, then lets the type fill and check its own.
func normalize(ch *Channel) error {
	p, ok := Lookup(ch.Type)
	if !ok {
		return invalid("type", "不支持这个渠道类型：{type}", "type", ch.Type)
	}
	ch.Name = strings.TrimSpace(ch.Name)
	if ch.Name == "" {
		ch.Name = p.Info().Name
	}
	if utf8.RuneCountInString(ch.Name) > 60 {
		return invalid("name", "名称最多 60 个字")
	}
	models := make([]string, 0, len(ch.Models))
	for _, m := range ch.Models {
		m = strings.TrimSpace(m)
		if m == "" || slices.Contains(models, m) {
			continue
		}
		if !modelID.MatchString(m) {
			return invalid("models", "模型名不对：{model}", "model", m)
		}
		models = append(models, m)
	}
	if len(models) == 0 {
		models = []string{p.Info().DefaultModel}
	}
	if len(models) > maxModels {
		return invalid("models", "最多 {n} 个模型", "n", maxModels)
	}
	ch.Models = models
	return p.Normalize(ch)
}

func newID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Channel finds a channel by id.
func (s Settings) Channel(id string) (Channel, bool) {
	i := s.index(id)
	if i < 0 {
		return Channel{}, false
	}
	return s.Channels[i], true
}

func (s Settings) index(id string) int {
	return slices.IndexFunc(s.Channels, func(c Channel) bool { return c.ID == id })
}

// Routed is the channel and model voice input uses; ok is false when the route is unset or broken.
func (s Settings) Routed() (Channel, string, bool) {
	ch, ok := s.Channel(s.Route.ChannelID)
	if !ok || !slices.Contains(ch.Models, s.Route.Model) {
		return Channel{}, "", false
	}
	return ch, s.Route.Model, true
}

// Usable: the channel's type is known and it has a key.
func (c Channel) Usable() bool {
	_, ok := Lookup(c.Type)
	return ok && c.SealedKey != ""
}

// AddChannel adds a channel (its key already sealed into ch); the first one becomes the route.
func (s *Settings) AddChannel(ch Channel) (Channel, error) {
	ch.ID = newID()
	if err := normalize(&ch); err != nil {
		return Channel{}, err
	}
	if ch.SealedKey == "" {
		return Channel{}, invalid("api_key", "要填 API Key")
	}
	s.Channels = append(s.Channels, ch)
	if s.Route.ChannelID == "" {
		s.Route = Route{ChannelID: ch.ID, Model: ch.Models[0]}
	}
	return ch, nil
}

// UpdateChannel replaces channel id's settings with ch; keyGiven = ch carries a new sealed key
// (otherwise the saved one stays, and only for the same address). The type can't change, and
// the routed model can't be removed.
func (s *Settings) UpdateChannel(id string, ch Channel, keyGiven bool) (Channel, error) {
	i := s.index(id)
	if i < 0 {
		return Channel{}, errNoChannel
	}
	old := s.Channels[i]
	if ch.Type != "" && ch.Type != old.Type {
		return Channel{}, invalid("type", "渠道类型不能改，请新建一个渠道")
	}
	ch.ID, ch.Type = id, old.Type
	if err := normalize(&ch); err != nil {
		return Channel{}, err
	}
	if !keyGiven {
		if old.SealedKey != "" && !SameAPI(old.BaseURL, ch.BaseURL) {
			return Channel{}, ErrKeyMoved
		}
		ch.SealedKey, ch.KeyLast4 = old.SealedKey, old.KeyLast4
	}
	if s.Route.ChannelID == id && !slices.Contains(ch.Models, s.Route.Model) {
		return Channel{}, invalid("models", "{model} 正在使用，先切换到其他模型再删除", "model", s.Route.Model)
	}
	s.Channels[i] = ch
	return ch, nil
}

// DeleteChannel removes a channel that the route doesn't use.
func (s *Settings) DeleteChannel(id string) error {
	i := s.index(id)
	if i < 0 {
		return errNoChannel
	}
	if s.Route.ChannelID == id {
		return &RuleError{Kind: Conflict, Text: msg.T("这个渠道正在使用，先切换到其他渠道")}
	}
	s.Channels = slices.Delete(s.Channels, i, i+1)
	return nil
}

// SetRoute switches voice input on or off and points it at a channel's model. A route must name
// an existing channel and one of its models; switching on also needs that channel's key.
func (s *Settings) SetRoute(enabled bool, r Route) error {
	if r.ChannelID != "" {
		ch, ok := s.Channel(r.ChannelID)
		if !ok {
			return invalid("route.channel_id", "没有这个语音渠道")
		}
		if !slices.Contains(ch.Models, r.Model) {
			return invalid("route.model", "渠道 {name} 里没有模型 {model}", "name", ch.Name, "model", r.Model)
		}
		if enabled && ch.SealedKey == "" {
			return invalid("route.channel_id", "渠道 {name} 还没有 API Key", "name", ch.Name)
		}
	} else if enabled {
		return invalid("route.channel_id", "先选一个语音渠道再启用")
	}
	s.Enabled, s.Route = enabled, r
	return nil
}

// TestTarget is the channel a test call uses: ch as typed in, with a new key (keyGiven, sealed
// in ch) or the saved key of channel id, which only goes to the address it was saved for.
func (s Settings) TestTarget(id string, ch Channel, keyGiven bool) (Channel, error) {
	if err := normalize(&ch); err != nil {
		return Channel{}, err
	}
	if keyGiven {
		return ch, nil
	}
	saved, ok := s.Channel(id)
	switch {
	case id == "" || !ok:
		return Channel{}, invalid("api_key", "要填 API Key")
	case saved.Type != ch.Type:
		return Channel{}, invalid("type", "渠道类型不能改，请新建一个渠道")
	case saved.SealedKey == "":
		return Channel{}, invalid("api_key", "要填 API Key")
	case !SameAPI(saved.BaseURL, ch.BaseURL):
		return Channel{}, ErrKeyMoved
	}
	ch.SealedKey, ch.KeyLast4 = saved.SealedKey, saved.KeyLast4
	return ch, nil
}
