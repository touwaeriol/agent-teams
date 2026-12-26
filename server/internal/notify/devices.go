package notify

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/riverqueue/river"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Device platforms (at_push_devices.platform). Desktop and Android register so the user sees
// them, but get their notifications from the SSE stream: only iOS (APNs) and web (Web Push) are pushed.
const (
	PlatformIOS     = "ios"
	PlatformWeb     = "web"
	PlatformDesktop = "desktop"
	PlatformAndroid = "android"
)

// WebPushSubscription is a browser's PushSubscription (endpoint and keys).
type WebPushSubscription struct {
	Endpoint string `json:"endpoint" maxLength:"2000"`
	P256dh   string `json:"p256dh" maxLength:"200" doc:"The subscription's P-256 public key, base64url"`
	Auth     string `json:"auth" maxLength:"100" doc:"The subscription's auth secret, base64url"`
}

// DeviceInput registers a device (POST /api/me/push-devices); the field of its platform is required.
type DeviceInput struct {
	Platform   string               `json:"platform" enum:"ios,web,desktop,android"`
	DeviceName string               `json:"device_name,omitempty" maxLength:"100"`
	APNsToken  string               `json:"apns_token,omitempty" maxLength:"200" doc:"iOS: the APNs device token (hex)"`
	APNsEnv    string               `json:"apns_env,omitempty" enum:",production,sandbox" doc:"iOS: empty = the admin's default environment"`
	BundleID   string               `json:"bundle_id,omitempty" maxLength:"200" pattern:"^[A-Za-z0-9.-]*$" doc:"iOS: the app's bundle id (the apps of one team share the key); empty = the configured one"`
	WebPush    *WebPushSubscription `json:"web_push,omitempty"`
	DesktopID  string               `json:"desktop_id,omitempty" maxLength:"200"`
	FCMToken   string               `json:"fcm_token,omitempty" maxLength:"500"`
}

// DeviceView is a registered device without its address.
type DeviceView struct {
	ID             string    `json:"id"`
	Platform       string    `json:"platform"`
	DeviceName     string    `json:"device_name"`
	APNsEnv        string    `json:"apns_env,omitempty" gorm:"column:apns_env"`
	CurrentSession bool      `json:"current_session" doc:"Registered from the login session making this request"`
	LastActiveAt   time.Time `json:"last_active_at"`
	CreatedAt      time.Time `json:"created_at"`
}

// address is the sealed part of a device: where its pushes go.
type address struct {
	APNsToken string               `json:"apns_token,omitempty"`
	WebPush   *WebPushSubscription `json:"web_push,omitempty"`
	DesktopID string               `json:"desktop_id,omitempty"`
	FCMToken  string               `json:"fcm_token,omitempty"`
}

// ErrBadDevice is a registration whose address does not fit its platform.
var ErrBadDevice = msg.Err("设备推送地址不完整或格式不对")

// key is the device's identity within the user (hashed into token_hash).
func (in DeviceInput) key() (address, string, error) {
	switch in.Platform {
	case PlatformIOS:
		if _, err := hex.DecodeString(in.APNsToken); err != nil || len(in.APNsToken) < 32 || !validBundleID(strings.TrimSpace(in.BundleID)) {
			return address{}, "", ErrBadDevice
		}
		return address{APNsToken: in.APNsToken}, in.APNsToken, nil
	case PlatformWeb:
		if !validSubscription(in.WebPush) {
			return address{}, "", ErrBadDevice
		}
		return address{WebPush: in.WebPush}, in.WebPush.Endpoint, nil
	case PlatformDesktop:
		return address{DesktopID: in.DesktopID}, in.DesktopID, nonEmpty(in.DesktopID)
	case PlatformAndroid:
		return address{FCMToken: in.FCMToken}, in.FCMToken, nonEmpty(in.FCMToken)
	}
	return address{}, "", ErrBadDevice
}

func validBundleID(s string) bool {
	if len(s) > 200 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

func nonEmpty(s string) error {
	if s == "" {
		return ErrBadDevice
	}
	return nil
}

func validSubscription(s *WebPushSubscription) bool {
	if s == nil {
		return false
	}
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return false
	}
	pub, err1 := base64.RawURLEncoding.DecodeString(trimPad(s.P256dh))
	auth, err2 := base64.RawURLEncoding.DecodeString(trimPad(s.Auth))
	return err1 == nil && err2 == nil && len(pub) == 65 && pub[0] == 4 && len(auth) == 16
}

func hashKey(platform, key string) string {
	sum := sha256.Sum256([]byte(platform + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

const deviceCols = `id, platform, device_name, apns_env, COALESCE(session_id = $2, false) AS current_session, last_active_at, created_at`

// RegisterDevice stores (or refreshes) the user's device, bound to the login session sessionHash
// ("" = none): signing that session out removes it.
func (e *Engine) RegisterDevice(ctx context.Context, userID, sessionHash string, in DeviceInput) (DeviceView, error) {
	addr, key, err := in.key()
	if err != nil {
		return DeviceView{}, err
	}
	hash := hashKey(in.Platform, key)
	raw, _ := json.Marshal(addr)
	sealed, err := e.vault.Seal(credvault.PushDeviceAAD(userID, in.Platform, hash), raw)
	if err != nil {
		return DeviceView{}, err
	}
	var session *string
	if sessionHash != "" {
		session = &sessionHash
	}
	bundleID := ""
	if in.Platform == PlatformIOS {
		bundleID = strings.TrimSpace(in.BundleID)
	}
	var v DeviceView
	err = e.cs.InTx(ctx, func(tx *core.Tx) error {
		// One physical device answers to its latest account only: after switching accounts the
		// previous one's pushes must not reach it.
		if _, err := store.Exec(ctx, tx, `DELETE FROM at_push_devices WHERE token_hash = $1 AND user_id <> $2`, hash, userID); err != nil {
			return err
		}
		return store.Raw(ctx, tx, `INSERT INTO at_push_devices (id, user_id, session_id, platform, device_name, token_hash, apns_env, sealed, bundle_id)
		VALUES ($1, $3, $4, $5, $6, $7, $8, $9::jsonb, $10)
		ON CONFLICT (user_id, token_hash) DO UPDATE SET session_id = EXCLUDED.session_id, platform = EXCLUDED.platform,
			device_name = EXCLUDED.device_name, apns_env = EXCLUDED.apns_env,
			bundle_id = CASE WHEN EXCLUDED.bundle_id <> '' THEN EXCLUDED.bundle_id ELSE at_push_devices.bundle_id END,
			sealed = EXCLUDED.sealed, disabled_at = NULL,
			last_error = '', last_active_at = now(), updated_at = now()
		RETURNING `+deviceCols, core.NewID("pdev"), sessionHash, userID, session, in.Platform, in.DeviceName, hash, in.APNsEnv, jsonText(sealed), bundleID).
			Scan(&v).Error
	})
	return v, err
}

// Devices lists the user's active devices.
func (e *Engine) Devices(ctx context.Context, userID, sessionHash string) ([]DeviceView, error) {
	out := []DeviceView{}
	err := store.Raw(ctx, e.cs.Pool, `SELECT `+deviceCols+` FROM at_push_devices WHERE user_id = $1 AND disabled_at IS NULL
		ORDER BY last_active_at DESC`, userID, sessionHash).Scan(&out).Error
	return out, err
}

// DeleteDevice removes one of the user's devices (store.ErrNotFound when it has none of that id).
func (e *Engine) DeleteDevice(ctx context.Context, userID, id string) error {
	return store.Affected(store.Exec(ctx, e.cs.Pool, `DELETE FROM at_push_devices WHERE id = $1 AND user_id = $2`, id, userID))
}

// device is a stored device with its address opened.
type device struct {
	ID, UserID, Platform, TokenHash, APNsEnv, BundleID string
	addr                                               address
}

// openDevice loads an active device and opens its address.
func (e *Engine) openDevice(ctx context.Context, q core.DB, id string) (device, error) {
	var row struct {
		ID, UserID, Platform, TokenHash string
		APNsEnv                         string           `gorm:"column:apns_env"`
		BundleID                        string           `gorm:"column:bundle_id"`
		Sealed                          credvault.Sealed `gorm:"serializer:json"`
	}
	err := store.Raw(ctx, q, `SELECT id, user_id, platform, token_hash, apns_env, bundle_id, sealed FROM at_push_devices
		WHERE id = $1 AND disabled_at IS NULL`, id).Take(&row).Error
	if err != nil {
		return device{}, store.MapErr(err)
	}
	d := device{ID: row.ID, UserID: row.UserID, Platform: row.Platform, TokenHash: row.TokenHash, APNsEnv: row.APNsEnv, BundleID: row.BundleID}
	raw, err := e.vault.Open(credvault.PushDeviceAAD(row.UserID, row.Platform, row.TokenHash), row.Sealed)
	if err != nil {
		return d, err
	}
	return d, json.Unmarshal(raw, &d.addr)
}

// pushed reports whether the platform gets pushes from the server.
func pushed(platform string) bool { return platform == PlatformIOS || platform == PlatformWeb }

// pushDeviceIDs lists the user's active devices that get pushes (deviceID: only that one); a device
// whose login session has expired gets nothing until that session is gone (and the device with it).
func pushDeviceIDs(ctx context.Context, q core.DB, userID, deviceID string) ([]string, error) {
	return store.Strings(ctx, q, `SELECT id FROM at_push_devices WHERE user_id = $1 AND disabled_at IS NULL
		AND platform IN ('ios', 'web') AND ($2 = '' OR id = $2)
		AND (session_id IS NULL OR EXISTS (SELECT 1 FROM at_sessions s WHERE s.token_hash = at_push_devices.session_id AND s.expires_at > now()))
		ORDER BY created_at`, userID, deviceID)
}

// deliverArgs is a notification_deliver job: push one notification (or its withdrawal) to a device.
type deliverArgs struct {
	DeviceID string       `json:"device_id"`
	Action   string       `json:"action"`
	Note     Notification `json:"note"`
	Sources  []string     `json:"sources,omitempty"`
}

// Kind implements river.JobArgs.
func (deliverArgs) Kind() string { return "notification_deliver" }

// deliverAttempts is how often a push is tried (5xx, 429 and network errors are retried).
const deliverAttempts = 5

type deliverWorker struct {
	river.WorkerDefaults[deliverArgs]
	e *Engine
}

func (w *deliverWorker) Work(ctx context.Context, job *river.Job[deliverArgs]) error {
	return w.e.deliver(ctx, job.Args, job.Attempt >= deliverAttempts)
}

// queueDevices inserts a deliver job per device of the user that gets pushes.
func (e *Engine) queueDevices(ctx context.Context, tx *core.Tx, userID string, a deliverArgs) error {
	ids, err := pushDeviceIDs(ctx, tx, userID, "")
	if err != nil || len(ids) == 0 {
		return err
	}
	sqlTx, err := tx.SQLTx()
	if err != nil {
		return err
	}
	for _, id := range ids {
		a.DeviceID = id
		if err := e.jobs.InsertTx(ctx, sqlTx, a, &river.InsertOpts{MaxAttempts: deliverAttempts}); err != nil {
			return err
		}
	}
	return nil
}

// deliver pushes to one device: an invalid token disables the device, a retryable failure is
// returned for River to try again (recorded once the attempts are used up).
func (e *Engine) deliver(ctx context.Context, a deliverArgs, last bool) error {
	d, err := e.openDevice(ctx, e.cs.Pool, a.DeviceID)
	if errors.Is(err, store.ErrNotFound) {
		return nil // removed or disabled meanwhile
	}
	if err != nil {
		e.log.WarnContext(ctx, "open push device", "device_id", a.DeviceID, "err", err)
		return nil
	}
	if a.Action == OpSend && strings.HasPrefix(a.Note.Tag, "conv:") {
		// A retry after the user dealt with everything under the conversation tag would ring for nothing.
		var open bool
		if err := store.QueryRow(ctx, e.cs.Pool, `SELECT EXISTS (SELECT 1 FROM at_notification_items
			WHERE user_id = $1 AND collapse_key = $2 AND status <> 'resolved')`, d.UserID, a.Note.Tag).Scan(&open); err != nil {
			return err
		}
		if !open {
			return nil
		}
	}
	out := e.push(ctx, d, a.Action, a.Note)
	if out.Retry && !last {
		return out.Err
	}
	return e.record(ctx, d, a.Action, a.Note, a.Sources, out)
}

// outcome is how a push went.
type outcome struct {
	Code    int
	Body    string // the error answer (up to 2 KB)
	Err     error
	Invalid bool // the token is gone: disable the device
	Retry   bool // worth trying again (5xx, 429, network)
}

// push sends to the device's platform.
func (e *Engine) push(ctx context.Context, d device, action string, n Notification) outcome {
	switch d.Platform {
	case PlatformIOS:
		return e.sendAPNs(ctx, d, action, n)
	case PlatformWeb:
		return e.sendWebPush(ctx, d, action, n)
	}
	return outcome{Err: fmt.Errorf("platform %s gets no pushes", d.Platform)}
}

// record writes the audit row of a push and disables a device whose token is gone.
func (e *Engine) record(ctx context.Context, d device, action string, n Notification, sources []string, out outcome) error {
	status, errText := "sent", ""
	switch {
	case out.Invalid:
		status = "token_invalid"
	case out.Err != nil:
		status = "failed"
	}
	if out.Err != nil {
		errText = clip(out.Err.Error(), 500)
	}
	if sources == nil {
		sources = []string{}
	}
	var project *string
	if n.ProjectID != "" {
		project = &n.ProjectID
	}
	_, err := store.Exec(ctx, e.cs.Pool, `INSERT INTO at_notification_audit (id, user_id, device_id, platform, project_id, thread_no,
		collapse_key, action, kind, source_ids, status, status_code, error) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, $11, $12, $13)`,
		core.NewID("naud"), d.UserID, d.ID, d.Platform, project, n.ThreadNo, n.Tag, action, n.Kind, jsonText(sources), status, out.Code, errText)
	if err != nil {
		return err
	}
	switch {
	case out.Invalid:
		_, err = store.Exec(ctx, e.cs.Pool, `UPDATE at_push_devices SET disabled_at = now(), last_error = $2, updated_at = now() WHERE id = $1`, d.ID, errText)
	case out.Err != nil:
		_, err = store.Exec(ctx, e.cs.Pool, `UPDATE at_push_devices SET last_error = $2, updated_at = now() WHERE id = $1`, d.ID, errText)
	}
	return err
}

// Test notification texts (POST /api/me/notifications/test).
const (
	testTag   = "test:notification"
	testTitle = "Agent Teams · 测试通知"
	testBody  = "系统通知已连通，点击可查看通知设置。"
	testURL   = "/settings/notifications"
)

// TestResult is what a test notification reached.
type TestResult struct {
	Sent   int      `json:"sent" doc:"Devices the push was accepted for"`
	SSE    bool     `json:"sse" doc:"The event went to the user's open streams"`
	Errors []string `json:"errors"`
}

// Test sends the test notification to the user's streams and, right away, to their push devices
// (deviceID: only that one).
func (e *Engine) Test(ctx context.Context, userID, deviceID string) (TestResult, error) {
	res := TestResult{Errors: []string{}}
	ids, err := pushDeviceIDs(ctx, e.cs.Pool, userID, deviceID)
	if err != nil {
		return res, err
	}
	if deviceID != "" && len(ids) == 0 {
		return res, store.ErrNotFound
	}
	total, err := e.UnreadTotal(ctx, userID)
	if err != nil {
		return res, err
	}
	n := Notification{Op: OpSend, ID: "test", Tag: testTag, Kind: KindTest, Title: testTitle, Body: testBody, URL: testURL, UnreadTotal: total}
	if err := e.cs.InTx(ctx, func(tx *core.Tx) error { return emit(ctx, tx, userID, n) }); err != nil {
		return res, err
	}
	res.SSE = true
	for _, id := range ids {
		d, err := e.openDevice(ctx, e.cs.Pool, id)
		if err != nil {
			res.Errors = append(res.Errors, id+": "+err.Error())
			continue
		}
		out := e.push(ctx, d, KindTest, n)
		if err := e.record(ctx, d, KindTest, n, nil, out); err != nil {
			return res, err
		}
		if out.Err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s (%s): %v", d.Platform, id, out.Err))
			continue
		}
		res.Sent++
	}
	return res, nil
}
