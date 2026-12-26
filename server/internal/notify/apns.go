package notify

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// APNs provider API over HTTP/2 with token-based (.p8, ES256) authentication.

// APNsKey is the at_settings key of the APNs configuration.
const APNsKey = "push_apns"

// APNs environments and their hosts.
const (
	EnvProduction = "production"
	EnvSandbox    = "sandbox"
)

var apnsHosts = map[string]string{EnvProduction: "https://api.push.apple.com", EnvSandbox: "https://api.sandbox.push.apple.com"}

// apnsSetting is the stored APNs configuration; the .p8 key is sealed with SettingAAD(APNsKey).
type apnsSetting struct {
	Enabled    bool              `json:"apns_enabled"`
	TeamID     string            `json:"team_id"`
	KeyID      string            `json:"key_id"`
	BundleID   string            `json:"bundle_id"`
	DefaultEnv string            `json:"default_env"`
	SealedP8   *credvault.Sealed `json:"sealed_p8,omitempty"`
	UpdatedAt  time.Time         `json:"updated_at"`
}

// PushAdmin is GET /api/admin/push: the configuration without the key.
type PushAdmin struct {
	APNsEnabled    bool      `json:"apns_enabled"`
	TeamID         string    `json:"team_id"`
	KeyID          string    `json:"key_id"`
	BundleID       string    `json:"bundle_id"`
	DefaultEnv     string    `json:"default_env" enum:"production,sandbox"`
	KeySet         bool      `json:"key_set"`
	Usable         bool      `json:"usable" doc:"Enabled, complete, and the server can unseal the key"`
	VAPIDPublicKey string    `json:"vapid_public_key" doc:"The Web Push application server key (base64url)"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// PushAdminInput is PUT /api/admin/push. PrivateKeyP8 is write-only: empty keeps the saved key.
type PushAdminInput struct {
	APNsEnabled  bool   `json:"apns_enabled"`
	TeamID       string `json:"team_id,omitempty" maxLength:"10"`
	KeyID        string `json:"key_id,omitempty" maxLength:"10"`
	BundleID     string `json:"bundle_id,omitempty" maxLength:"200"`
	DefaultEnv   string `json:"default_env,omitempty" enum:",production,sandbox" doc:"Empty = production"`
	PrivateKeyP8 string `json:"private_key_p8,omitempty" maxLength:"4000" doc:"The .p8 key (PEM); omit to keep the saved one"`
	ClearKey     bool   `json:"clear_key,omitempty"`
}

// Errors of the APNs settings.
var (
	ErrAPNsIDs        = msg.Err("Team ID 和 Key ID 都是 10 位字母或数字")
	ErrAPNsIncomplete = msg.Err("启用 APNs 需要 Team ID、Key ID、Bundle ID 和 .p8 私钥")
	ErrAPNsKey        = msg.Err(".p8 私钥无法解析：要是 PEM 格式的 ECDSA P-256 PKCS#8 私钥")
	errAPNsOff        = errors.New("APNs is not configured")
)

var appleID = regexp.MustCompile(`^[A-Za-z0-9]{10}$`)

func (e *Engine) apnsSetting(ctx context.Context) (apnsSetting, error) {
	s := apnsSetting{DefaultEnv: EnvProduction}
	_, err := e.st.Setting(ctx, APNsKey, &s)
	return s, err
}

// PushSettings is the APNs configuration for the admin page.
func (e *Engine) PushSettings(ctx context.Context) (PushAdmin, error) {
	s, err := e.apnsSetting(ctx)
	if err != nil {
		return PushAdmin{}, err
	}
	_, keyErr := e.apnsKey(s)
	return PushAdmin{APNsEnabled: s.Enabled, TeamID: s.TeamID, KeyID: s.KeyID, BundleID: s.BundleID, DefaultEnv: s.DefaultEnv,
		KeySet: s.SealedP8 != nil, Usable: s.Enabled && keyErr == nil && s.BundleID != "", VAPIDPublicKey: e.VAPIDPublicKey(ctx),
		UpdatedAt: s.UpdatedAt}, nil
}

// APNsConfigured reports whether iOS devices can be pushed to.
func (e *Engine) APNsConfigured(ctx context.Context) bool {
	a, err := e.PushSettings(ctx)
	return err == nil && a.Usable
}

// SavePushSettings validates and stores the APNs configuration.
func (e *Engine) SavePushSettings(ctx context.Context, in PushAdminInput) (PushAdmin, error) {
	s, err := e.apnsSetting(ctx)
	if err != nil {
		return PushAdmin{}, err
	}
	s.Enabled, s.TeamID, s.KeyID, s.BundleID = in.APNsEnabled, strings.TrimSpace(in.TeamID), strings.TrimSpace(in.KeyID), strings.TrimSpace(in.BundleID)
	s.DefaultEnv = in.DefaultEnv
	if s.DefaultEnv == "" {
		s.DefaultEnv = EnvProduction
	}
	if in.ClearKey {
		s.SealedP8 = nil
	}
	if in.PrivateKeyP8 != "" {
		sealed, err := e.sealP8(in.PrivateKeyP8)
		if err != nil {
			return PushAdmin{}, err
		}
		s.SealedP8 = &sealed
	}
	if err := checkAPNs(s); err != nil {
		return PushAdmin{}, err
	}
	s.UpdatedAt = e.Now().UTC()
	if err := e.st.SaveSetting(ctx, APNsKey, s); err != nil {
		return PushAdmin{}, err
	}
	e.apnsJWT.reset()
	return e.PushSettings(ctx)
}

func checkAPNs(s apnsSetting) error {
	for _, id := range []string{s.TeamID, s.KeyID} {
		if id != "" && !appleID.MatchString(id) {
			return ErrAPNsIDs
		}
	}
	if s.Enabled && (s.TeamID == "" || s.KeyID == "" || s.BundleID == "" || s.SealedP8 == nil) {
		return ErrAPNsIncomplete
	}
	return nil
}

func (e *Engine) sealP8(p8 string) (credvault.Sealed, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(p8)))
	if block == nil {
		return credvault.Sealed{}, ErrAPNsKey
	}
	if _, err := parseP256(block.Bytes); err != nil {
		return credvault.Sealed{}, ErrAPNsKey
	}
	return e.vault.Seal(credvault.SettingAAD(APNsKey), block.Bytes)
}

// apnsKey opens the saved .p8 key.
func (e *Engine) apnsKey(s apnsSetting) (*ecdsa.PrivateKey, error) {
	if s.SealedP8 == nil {
		return nil, errAPNsOff
	}
	der, err := e.vault.Open(credvault.SettingAAD(APNsKey), *s.SealedP8)
	if err != nil {
		return nil, err
	}
	defer clear(der)
	return parseP256(der)
}

// providerTokenTTL is how long a provider token is reused (Apple accepts one for up to an hour).
const providerTokenTTL = 50 * time.Minute

// tokenCache keeps the signed provider token of one configuration.
type tokenCache struct {
	mu    sync.Mutex
	key   string
	token string
	at    time.Time
}

func (c *tokenCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.token = ""
}

// providerToken returns the cached provider JWT of s, signing a new one when it is old.
func (e *Engine) providerToken(s apnsSetting) (string, error) {
	c := &e.apnsJWT
	c.mu.Lock()
	defer c.mu.Unlock()
	key := s.TeamID + "|" + s.KeyID + "|" + s.UpdatedAt.String()
	now := e.Now()
	if c.token != "" && c.key == key && now.Sub(c.at) < providerTokenTTL {
		return c.token, nil
	}
	priv, err := e.apnsKey(s)
	if err != nil {
		return "", err
	}
	token, err := signJWT(priv, map[string]any{"kid": s.KeyID}, map[string]any{"iss": s.TeamID, "iat": now.Unix()})
	if err != nil {
		return "", err
	}
	c.key, c.token, c.at = key, token, now
	return token, nil
}

// apnsPayload is the notification as APNs takes it: an alert, or a silent badge update with the
// withdrawal (the app removes the delivered notification of that tag).
func apnsPayload(action string, n Notification) []byte {
	var v map[string]any
	if action == OpDismiss {
		// A background push carries content-available alone in aps (Apple); the app sets its badge from unread_total.
		v = map[string]any{"aps": map[string]any{"content-available": 1}, "op": OpDismiss, "tag": n.Tag, "unread_total": n.UnreadTotal}
	} else {
		v = map[string]any{"aps": map[string]any{"alert": map[string]string{"title": n.Title, "body": n.Body}, "sound": "default",
			"badge": n.UnreadTotal, "mutable-content": 0}, "url": n.URL, "tag": n.Tag, "kind": n.Kind}
	}
	b, _ := json.Marshal(v)
	return b
}

// sendAPNs pushes to an iOS device.
func (e *Engine) sendAPNs(ctx context.Context, d device, action string, n Notification) outcome {
	s, err := e.apnsSetting(ctx)
	if err != nil {
		return outcome{Err: err, Retry: true}
	}
	topic := cmp.Or(d.BundleID, s.BundleID)
	if !s.Enabled || topic == "" {
		return outcome{Err: errAPNsOff}
	}
	token, err := e.providerToken(s)
	if err != nil {
		return outcome{Err: err}
	}
	env := d.APNsEnv
	if env == "" {
		env = s.DefaultEnv
	}
	host := e.APNsHosts[env]
	if host == "" {
		host = apnsHosts[env]
	}
	if host == "" {
		host = apnsHosts[EnvProduction]
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, host+"/3/device/"+d.addr.APNsToken, bytes.NewReader(apnsPayload(action, n)))
	if err != nil {
		return outcome{Err: err}
	}
	pushType, priority := "alert", "10"
	if action == OpDismiss {
		pushType, priority = "background", "5"
	}
	for k, v := range map[string]string{"authorization": "bearer " + token, "apns-topic": topic, "apns-collapse-id": n.Tag,
		"apns-push-type": pushType, "apns-priority": priority, "content-type": "application/json"} {
		req.Header.Set(k, v)
	}
	hasBundleID := d.BundleID != ""
	out := e.doPush(req, func(code int, body string) bool { return apnsTokenGone(code, body, hasBundleID) })
	if out.Code == http.StatusForbidden && apnsReason(out.Body) == "ExpiredProviderToken" {
		// Sign again on the next try; any other 403 (InvalidProviderToken…) is the admin's settings,
		// and signing again at once would only earn TooManyProviderTokenUpdates.
		e.apnsJWT.reset()
		out.Retry = true
	}
	return out
}

// apnsReason is the reason of an APNs error answer ({"reason": "..."}).
func apnsReason(body string) string {
	var r struct{ Reason string }
	_ = json.Unmarshal([]byte(body), &r)
	return r.Reason
}

// apnsTokenGone tells an answer meaning the device token no longer works (410 Unregistered, 400
// BadDeviceToken, or 400 DeviceTokenNotForTopic when the device reported its own bundle_id).
// Legacy iOS app builds registered without bundle_id, so sendAPNs falls back to the admin's one
// configured BundleID; an old client of the other edition (Global vs China) then gets 400
// DeviceTokenNotForTopic even though its APNs token is valid. Keeping such a device active avoids
// silently disabling its pushes: once the admin switches the fallback topic or the user updates
// the app (which refreshes its registration with bundle_id on launch), pushes work right away.
func apnsTokenGone(code int, body string, hasBundleID bool) bool {
	if code == http.StatusGone {
		return true
	}
	reason := apnsReason(body)
	return code == http.StatusBadRequest && (reason == "BadDeviceToken" || hasBundleID && reason == "DeviceTokenNotForTopic")
}

// ResealKeys re-wraps the DEKs of the VAPID and APNs keys and of every push device with the
// current master key (atctl admin reseal); it reports how many values changed.
func ResealKeys(ctx context.Context, st *store.Store, v *credvault.Vault) (int, error) {
	n := 0
	var vs vapidSetting
	changed, err := resealSetting(ctx, st, v, VAPIDKey, &vs, func() *credvault.Sealed { return &vs.Sealed })
	if err != nil {
		return n, err
	}
	n += changed
	var as apnsSetting
	if changed, err = resealSetting(ctx, st, v, APNsKey, &as, func() *credvault.Sealed { return as.SealedP8 }); err != nil {
		return n, err
	}
	n += changed
	devices, err := st.SealedPushDevices(ctx)
	if err != nil {
		return n, err
	}
	for _, d := range devices {
		out, changed, err := v.Rewrap(credvault.PushDeviceAAD(d.UserID, d.Platform, d.TokenHash), d.Sealed)
		if err != nil {
			return n, fmt.Errorf("push device %s: %w", d.ID, err)
		}
		if !changed {
			continue
		}
		if err := st.ResealPushDevice(ctx, d.ID, out); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// resealSetting re-wraps the sealed value field() points into in the at_settings value of key.
func resealSetting(ctx context.Context, st *store.Store, v *credvault.Vault, key string, value any, field func() *credvault.Sealed) (int, error) {
	found, err := st.Setting(ctx, key, value)
	if err != nil || !found || field() == nil {
		return 0, err
	}
	out, changed, err := v.Rewrap(credvault.SettingAAD(key), *field())
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	if !changed {
		return 0, nil
	}
	*field() = out
	return 1, st.SaveSetting(ctx, key, value)
}
