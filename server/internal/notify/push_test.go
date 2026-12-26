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
	"time"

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
	reg := jobs.New(db.Pool, slog.Default())
	cs := core.New(db.Pool, nil)
	e := New(cs, db, reg, v, slog.Default())
	cs.Now = func() time.Time { return e.Now() }
	if err := reg.Build(); err != nil {
		t.Fatal(err)
	}
	return e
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

// openItem gives user a notification item still open under tag (a send is only pushed while one is).
func (f *pushFixture) openItem(t *testing.T, user, tag string) {
	t.Helper()
	p, err := f.db.CreateProject(f.ctx, user, store.NewProject{Name: "p-" + core.NewID("x")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(f.ctx, f.db.Pool, `INSERT INTO at_notification_items (id, user_id, project_id, conversation_id, collapse_key, kind,
		source_id, summary, url, status) VALUES ($1, $2, $3, 'c1', $4, 'question', $1, '', '', 'sent')`, core.NewID("ntf"), user, p.ID, tag); err != nil {
		t.Fatal(err)
	}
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
	status, reason := http.StatusOK, ""
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(b, &body)
		mu.Lock()
		reqs = append(reqs, got{r.Proto, r.URL.Path, r.Header.Clone(), body})
		code, why := status, reason
		mu.Unlock()
		w.WriteHeader(code)
		if why != "" {
			_, _ = w.Write([]byte(`{"reason":"` + why + `"}`))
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
	// Nothing open under the tag (answered before this try): the send is dropped.
	if err := f.e.deliver(f.ctx, deliverArgs{DeviceID: dev.ID, Action: OpSend, Note: n}, false); err != nil || len(reqs) != 0 {
		t.Fatalf("send with nothing open: %v, %d requests", err, len(reqs))
	}
	f.openItem(t, f.user, "conv:c1")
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
	if len(aps) != 1 || aps["content-available"] != float64(1) || silent.body["unread_total"] != float64(1) || silent.body["op"] != OpDismiss {
		t.Fatalf("silent body %v", silent.body)
	}

	// 403: only an expired provider token is signed again and retried; a bad one is the settings' fault.
	status, reason = http.StatusForbidden, "ExpiredProviderToken"
	if err := f.e.deliver(f.ctx, deliverArgs{DeviceID: dev.ID, Action: OpSend, Note: n}, false); err == nil || f.e.apnsJWT.token != "" {
		t.Fatalf("expired provider token: %v, cached %q", err, f.e.apnsJWT.token)
	}
	reason = "InvalidProviderToken"
	if err := f.e.deliver(f.ctx, deliverArgs{DeviceID: dev.ID, Action: OpSend, Note: n}, false); err != nil || f.e.apnsJWT.token == "" || f.disabled(t, dev.ID) {
		t.Fatalf("invalid provider token: %v, cached %q", err, f.e.apnsJWT.token)
	}

	status, reason = http.StatusGone, "Unregistered"
	if err := f.e.deliver(f.ctx, deliverArgs{DeviceID: dev.ID, Action: OpSend, Note: n}, false); err != nil {
		t.Fatal(err)
	}
	if !f.disabled(t, dev.ID) || f.audit(t) != "send/sent/200,dismiss/sent/200,send/failed/403,send/token_invalid/410" {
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
	// 403: made for another VAPID key, it will never work either.
	if _, err := f.e.RegisterDevice(f.ctx, f.user, "", DeviceInput{Platform: PlatformWeb, WebPush: sub}); err != nil || f.disabled(t, dev.ID) {
		t.Fatalf("re-register: %v", err)
	}
	status = http.StatusForbidden
	if err := f.e.deliver(f.ctx, dismiss, false); err != nil || !f.disabled(t, dev.ID) {
		t.Fatalf("403: %v disabled %v", err, f.disabled(t, dev.ID))
	}
}

// TestDeviceFollowsLatestAccount: a device token registered by another account leaves the first
// one's devices, so its pushes stop; a device whose login session expired gets none.
func TestDeviceFollowsLatestAccount(t *testing.T) {
	f := newPushFixture(t, "k1")
	other, err := f.db.CreateUser(f.ctx, "other@example.com", "h")
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("ef", 32)
	if _, err := f.e.RegisterDevice(f.ctx, f.user, "", DeviceInput{Platform: PlatformIOS, APNsToken: token}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.e.RegisterDevice(f.ctx, other.ID, "", DeviceInput{Platform: PlatformIOS, APNsToken: token}); err != nil {
		t.Fatal(err)
	}
	if list, _ := f.e.Devices(f.ctx, f.user, ""); len(list) != 0 {
		t.Fatalf("first account keeps the device: %+v", list)
	}
	if ids, err := pushDeviceIDs(f.ctx, f.db.Pool, f.user, ""); err != nil || len(ids) != 0 {
		t.Fatalf("first account still pushes to %v (%v)", ids, err)
	}
	if ids, _ := pushDeviceIDs(f.ctx, f.db.Pool, other.ID, ""); len(ids) != 1 {
		t.Fatalf("new account's devices %v", ids)
	}

	if err := f.db.CreateSession(f.ctx, store.Session{TokenHash: "expired", UserID: f.user, ExpiresAt: time.Now().Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.e.RegisterDevice(f.ctx, f.user, "expired", DeviceInput{Platform: PlatformIOS, APNsToken: strings.Repeat("12", 32)}); err != nil {
		t.Fatal(err)
	}
	if ids, _ := pushDeviceIDs(f.ctx, f.db.Pool, f.user, ""); len(ids) != 0 {
		t.Fatalf("expired session's device pushed: %v", ids)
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

// TestUnreadTotalIsTheInboxCount: the app badge counts everything waiting on the user
// (core.WaitingItems, unanswered notify_user requests included) in unarchived projects, muted ones
// included; it equals the sum of the projects' waiting counts, and the user stream's greeting
// carries it.
func TestUnreadTotalIsTheInboxCount(t *testing.T) {
	f := newPushFixture(t)
	seed := func(name, msgID string) string {
		p, err := f.db.CreateProject(f.ctx, f.user, store.NewProject{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		r := strings.NewReplacer("$1", "'"+p.ID+"'", "$2", "'th_"+name+"'", "$3", "'"+f.user+"'", "$4", "'"+name+"-c'", "$5", "'msg:"+msgID+"'")
		for _, q := range []string{`UPDATE at_projects SET merge_policy = 'manual' WHERE id = $1`,
			`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ($2, $3, 't', $1, 'thread'), ($4, $3, 'c', $1, 'coordinator')`,
			`INSERT INTO at_threads (id, project_id, user_id, no, title, status) VALUES ($2, $1, $3, 1, 't', 'review')`,
			`INSERT INTO at_questions (conversation_id, id, project_id, thread_id, asker, audience, kind, text, status) VALUES
				($4, 'q1', $1, NULL, 'lead', 'user', 'question', 'x', 'open'), ($4, 'q2', $1, NULL, 'lead', 'user', 'question', 'x', 'answered'),
				($4, 'q3', $1, $2, 'lead', 'lead', 'question', 'x', 'open')`,
			`INSERT INTO at_notification_items (id, user_id, project_id, conversation_id, collapse_key, kind, source_id, summary, url, status)
				VALUES ('ntf_' || $1, $3, $1, $4, 'conv:' || $4, 'ai_request', $5, 'ask', '', 'sent')`} {
			if _, err := store.Exec(f.ctx, f.db.Pool, r.Replace(q)); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		return p.ID
	}
	seed("live", "1")
	muted, archived := seed("muted", "2"), seed("archived", "3")
	prefs := DefaultPrefs()
	prefs.MutedProjects = []string{muted}
	if err := f.e.SavePrefs(f.ctx, f.user, prefs); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exec(f.ctx, f.db.Pool, `UPDATE at_projects SET archived = true WHERE id = $1`, archived); err != nil {
		t.Fatal(err)
	}
	total, err := f.e.UnreadTotal(f.ctx, f.user)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := f.db.ListProjects(f.ctx, f.user, "")
	if err != nil {
		t.Fatal(err)
	}
	inbox := 0
	for _, p := range ps {
		if !p.Archived {
			inbox += p.Waiting
		}
	}
	items, err := core.WaitingItems(f.ctx, f.db.Pool, f.user, "")
	if err != nil {
		t.Fatal(err)
	}
	if total != 6 || total != inbox || total != len(items) {
		t.Fatalf("badge %d, inbox %d, items %d, want 6 (card + acceptance + ai_request in the live and the muted project)", total, inbox, len(items))
	}
	typ, data, err := f.e.Badge(f.user)(f.ctx)
	if err != nil || typ != EventType || string(data) != `{"op":"badge","tag":"badge","unread_total":6}` {
		t.Fatalf("greeting %s %s %v", typ, data, err)
	}
}
