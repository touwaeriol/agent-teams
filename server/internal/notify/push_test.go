package notify

import (
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/jobs"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

type pushFixture struct {
	ctx  context.Context
	db   *store.Store
	e    *Engine
	user string
}

func newPushFixture(t *testing.T, keys ...string) *pushFixture {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	u, err := db.CreateUser(ctx, "push@example.com", "h")
	if err != nil {
		t.Fatal(err)
	}
	return &pushFixture{ctx: ctx, db: db, e: engineOn(t, db, keys...), user: u.ID}
}

func engineOn(t *testing.T, db *store.Store, keys ...string) *Engine {
	t.Helper()
	v, err := credvault.New(keys...)
	if err != nil {
		t.Fatal(err)
	}
	return New(core.New(db.Pool, nil), db, jobs.New(db.Pool, slog.Default()), v, slog.Default())
}

func (f *pushFixture) audit(t *testing.T) string {
	t.Helper()
	var s string
	if err := store.QueryRow(f.ctx, f.db.Pool, `SELECT COALESCE(string_agg(action || '/' || status || '/' || status_code, ',' ORDER BY created_at), '')
		FROM at_notification_audit`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *pushFixture) disabled(t *testing.T, id string) bool {
	t.Helper()
	var off bool
	if err := store.QueryRow(f.ctx, f.db.Pool, `SELECT disabled_at IS NOT NULL FROM at_push_devices WHERE id = $1`, id).Scan(&off); err != nil {
		t.Fatal(err)
	}
	return off
}

func p8(t *testing.T) (string, *ecdsa.PrivateKey) {
	t.Helper()
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(priv)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), priv
}

// TestAPNsDelivery: an alert goes over HTTP/2 with the provider token (reused), the topic, the
// collapse id and the badge; a withdrawal is a silent background push; 410 disables the device.
func TestAPNsDelivery(t *testing.T) {
	f := newPushFixture(t, "k1")
	key, priv := p8(t)
	if _, err := f.e.SavePushSettings(f.ctx, PushAdminInput{APNsEnabled: true, TeamID: "TEAM123456", KeyID: "KEY1234567"}); !errors.Is(err, ErrAPNsIncomplete) {
		t.Fatalf("incomplete settings: %v", err)
	}
	if _, err := f.e.SavePushSettings(f.ctx, PushAdminInput{TeamID: "short", PrivateKeyP8: key}); !errors.Is(err, ErrAPNsIDs) {
		t.Fatalf("bad team id: %v", err)
	}
	if _, err := f.e.SavePushSettings(f.ctx, PushAdminInput{PrivateKeyP8: "nope"}); !errors.Is(err, ErrAPNsKey) {
		t.Fatalf("bad key: %v", err)
	}
	admin, err := f.e.SavePushSettings(f.ctx, PushAdminInput{APNsEnabled: true, TeamID: "TEAM123456", KeyID: "KEY1234567",
		BundleID: "dev.agent-teams.app", DefaultEnv: EnvSandbox, PrivateKeyP8: key})
	if err != nil || !admin.Usable || !admin.KeySet || admin.VAPIDPublicKey == "" {
		t.Fatalf("settings %+v %v", admin, err)
	}

	type got struct {
		proto, path string
		header      http.Header
		body        map[string]any
	}
	var mu sync.Mutex
	var reqs []got
	status := http.StatusOK
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		reqs = append(reqs, got{r.Proto, r.URL.Path, r.Header.Clone(), body})
		code := status
		mu.Unlock()
		w.WriteHeader(code)
		if code == http.StatusGone {
			_, _ = w.Write([]byte(`{"reason":"Unregistered"}`))
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	f.e.HTTP = srv.Client()
	f.e.APNsHosts = map[string]string{EnvSandbox: srv.URL}

	token := strings.Repeat("ab", 32)
	dev, err := f.e.RegisterDevice(f.ctx, f.user, "", DeviceInput{Platform: PlatformIOS, DeviceName: "iPhone", APNsToken: token})
	if err != nil {
		t.Fatal(err)
	}
	n := Notification{Op: OpSend, Tag: "conv:c1", Kind: KindQuestion, Title: "P · #1 T", Body: "lead-1 提问：A？", URL: "/projects/p/threads/1?card=q1", UnreadTotal: 2}
	for _, a := range []deliverArgs{{DeviceID: dev.ID, Action: OpSend, Note: n}, {DeviceID: dev.ID, Action: OpDismiss, Note: Notification{Op: OpDismiss, Tag: "conv:c1", UnreadTotal: 1}}} {
		if err := f.e.deliver(f.ctx, a, false); err != nil {
			t.Fatal(err)
		}
	}
	if len(reqs) != 2 {
		t.Fatalf("requests %d", len(reqs))
	}
	alert, silent := reqs[0], reqs[1]
	if alert.proto != "HTTP/2.0" || alert.path != "/3/device/"+token {
		t.Fatalf("alert %s %s", alert.proto, alert.path)
	}
	for k, want := range map[string]string{"apns-topic": "dev.agent-teams.app", "apns-collapse-id": "conv:c1", "apns-push-type": "alert", "apns-priority": "10"} {
		if alert.header.Get(k) != want {
			t.Errorf("alert %s = %q", k, alert.header.Get(k))
		}
	}
	h, c := verifyJWT(t, strings.TrimPrefix(alert.header.Get("authorization"), "bearer "), &priv.PublicKey)
	if h["kid"] != "KEY1234567" || c["iss"] != "TEAM123456" || c["iat"] == nil {
		t.Fatalf("provider token %v %v", h, c)
	}
	aps, _ := alert.body["aps"].(map[string]any)
	if aps["badge"] != float64(2) || aps["sound"] != "default" || alert.body["url"] != n.URL || alert.body["tag"] != "conv:c1" {
		t.Fatalf("alert body %v", alert.body)
	}
	if silent.header.Get("apns-push-type") != "background" || silent.header.Get("apns-priority") != "5" ||
		silent.header.Get("authorization") != alert.header.Get("authorization") {
		t.Fatalf("silent headers %v", silent.header)
	}
	aps, _ = silent.body["aps"].(map[string]any)
	if aps["content-available"] != float64(1) || aps["badge"] != float64(1) || silent.body["op"] != OpDismiss || aps["alert"] != nil {
		t.Fatalf("silent body %v", silent.body)
	}

	status = http.StatusGone
	if err := f.e.deliver(f.ctx, deliverArgs{DeviceID: dev.ID, Action: OpSend, Note: n}, false); err != nil {
		t.Fatal(err)
	}
	if !f.disabled(t, dev.ID) || f.audit(t) != "send/sent/200,dismiss/sent/200,send/token_invalid/410" {
		t.Fatalf("after 410: disabled %v audit %s", f.disabled(t, dev.ID), f.audit(t))
	}
	if list, _ := f.e.Devices(f.ctx, f.user, ""); len(list) != 0 {
		t.Fatalf("disabled device listed %v", list)
	}
	// Registering again brings it back.
	if again, err := f.e.RegisterDevice(f.ctx, f.user, "", DeviceInput{Platform: PlatformIOS, APNsToken: token}); err != nil || again.ID != dev.ID || f.disabled(t, dev.ID) {
		t.Fatalf("re-register %+v %v", again, err)
	}
}

// TestWebPushDelivery: the push is encrypted for the subscription and signed with the VAPID key;
// 5xx asks River to retry (recorded on the last attempt), 404 disables the subscription.
func TestWebPushDelivery(t *testing.T) {
	f := newPushFixture(t, "k1")
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	var mu sync.Mutex
	var plain []string
	var headers []http.Header
	status := http.StatusCreated
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		plain = append(plain, decryptWebPush(t, b, ua, auth))
		headers = append(headers, r.Header.Clone())
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	f.e.HTTP = srv.Client()
	f.e.Subject = "mailto:noreply@console.test"
	sub := &WebPushSubscription{Endpoint: srv.URL + "/push/abc", P256dh: b64.EncodeToString(ua.PublicKey().Bytes()), Auth: b64.EncodeToString(auth)}
	if _, err := f.e.RegisterDevice(f.ctx, f.user, "", DeviceInput{Platform: PlatformWeb, WebPush: &WebPushSubscription{Endpoint: "http://x", P256dh: sub.P256dh, Auth: sub.Auth}}); !errors.Is(err, ErrBadDevice) {
		t.Fatalf("http endpoint accepted: %v", err)
	}
	dev, err := f.e.RegisterDevice(f.ctx, f.user, "", DeviceInput{Platform: PlatformWeb, DeviceName: "Chrome", WebPush: sub})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.e.Test(f.ctx, f.user, "")
	if err != nil || res.Sent != 1 || !res.SSE || len(res.Errors) != 0 {
		t.Fatalf("test %+v %v", res, err)
	}
	var n Notification
	if err := json.Unmarshal([]byte(plain[0]), &n); err != nil || n.Kind != KindTest || n.Title != testTitle || n.URL != testURL {
		t.Fatalf("test payload %s %v", plain[0], err)
	}
	vapid := headers[0].Get("Authorization")
	parts := strings.SplitN(strings.TrimPrefix(vapid, "vapid t="), ", k=", 2)
	pubBytes, _ := b64.DecodeString(parts[1])
	x, y := elliptic.Unmarshal(elliptic.P256(), pubBytes) //nolint:staticcheck // test only: rebuild the VAPID public key
	_, claims := verifyJWT(t, parts[0], &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y})
	if claims["aud"] != srv.URL || claims["sub"] != "mailto:noreply@console.test" || headers[0].Get("Content-Encoding") != "aes128gcm" ||
		headers[0].Get("TTL") == "" || len(headers[0].Get("Topic")) != 32 {
		t.Fatalf("vapid claims %v headers %v", claims, headers[0])
	}

	dismiss := deliverArgs{DeviceID: dev.ID, Action: OpDismiss, Note: Notification{Op: OpDismiss, Tag: "conv:c1", ProjectID: "p", UnreadTotal: 0}}
	if err := f.e.deliver(f.ctx, dismiss, false); err != nil || plain[1] != `{"op":"dismiss","tag":"conv:c1","unread_total":0}` {
		t.Fatalf("dismiss %q %v", plain[1], err)
	}
	status = http.StatusBadGateway
	if err := f.e.deliver(f.ctx, dismiss, false); err == nil {
		t.Fatal("5xx not retried")
	}
	if err := f.e.deliver(f.ctx, dismiss, true); err != nil {
		t.Fatal(err)
	}
	status = http.StatusNotFound
	if err := f.e.deliver(f.ctx, dismiss, false); err != nil || !f.disabled(t, dev.ID) {
		t.Fatalf("404: %v disabled %v", err, f.disabled(t, dev.ID))
	}
	if got := f.audit(t); got != "test/sent/201,dismiss/sent/201,dismiss/failed/502,dismiss/token_invalid/404" {
		t.Fatalf("audit %s", got)
	}
}

// TestResealKeys: after AGENT_TEAMS_SECRET_KEYS=new,old and reseal, the VAPID key, the APNs key and
// the devices open with the new key alone; a second reseal writes nothing.
func TestResealKeys(t *testing.T) {
	f := newPushFixture(t, "old")
	key, _ := p8(t)
	pub := f.e.VAPIDPublicKey(f.ctx)
	if _, err := f.e.SavePushSettings(f.ctx, PushAdminInput{APNsEnabled: true, TeamID: "TEAM123456", KeyID: "KEY1234567", BundleID: "b", PrivateKeyP8: key}); err != nil {
		t.Fatal(err)
	}
	dev, err := f.e.RegisterDevice(f.ctx, f.user, "", DeviceInput{Platform: PlatformIOS, APNsToken: strings.Repeat("cd", 32)})
	if err != nil {
		t.Fatal(err)
	}
	both, _ := credvault.New("new", "old")
	for want := 3; want >= 0; want -= 3 {
		err := f.db.Tx(f.ctx, func(tx *store.Store) error {
			n, err := ResealKeys(f.ctx, tx, both)
			if n != want {
				t.Errorf("resealed %d, want %d", n, want)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	fresh := engineOn(t, f.db, "new")
	if fresh.VAPIDPublicKey(f.ctx) != pub || !fresh.APNsConfigured(f.ctx) {
		t.Fatal("keys do not open with the new key")
	}
	if d, err := fresh.openDevice(f.ctx, f.db.Pool, dev.ID); err != nil || d.addr.APNsToken != strings.Repeat("cd", 32) {
		t.Fatalf("device %+v %v", d, err)
	}
}
