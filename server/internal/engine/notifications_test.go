package engine_test

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/engine"
	"github.com/touwaeriol/agent-teams/server/internal/notify"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// webPushSink is a browser push service: it decrypts what it receives (RFC 8291) for one subscription.
type webPushSink struct {
	srv  *httptest.Server
	ua   *ecdh.PrivateKey
	auth []byte
	mu   sync.Mutex
	got  []notify.Notification
}

func newWebPushSink(t *testing.T) *webPushSink {
	s := &webPushSink{auth: make([]byte, 16)}
	s.ua, _ = ecdh.P256().GenerateKey(rand.Reader)
	_, _ = rand.Read(s.auth)
	s.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var n notify.Notification
		if err := json.Unmarshal(s.open(t, body), &n); err != nil {
			t.Errorf("push payload: %v", err)
		}
		s.mu.Lock()
		s.got = append(s.got, n)
		s.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func (s *webPushSink) open(t *testing.T, body []byte) []byte {
	salt, asPub := body[:16], body[21:86]
	as, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := s.ua.ECDH(as)
	ikm, _ := hkdf.Key(sha256.New, secret, s.auth, "WebPush: info\x00"+string(s.ua.PublicKey().Bytes())+string(asPub), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[86:], nil)
	if err != nil {
		t.Fatal(err)
	}
	return plain[:len(plain)-1]
}

func (s *webPushSink) ops() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.got))
	for i, n := range s.got {
		out[i] = n.Op
	}
	return out
}

func (s *webPushSink) subscription() map[string]string {
	b := base64.RawURLEncoding
	return map[string]string{"endpoint": s.srv.URL + "/sub/1", "p256dh": b.EncodeToString(s.ua.PublicKey().Bytes()), "auth": b.EncodeToString(s.auth)}
}

// notes are the user events "notification" of the team's user, in order.
func (tm *team) notes(t *testing.T) []notify.Notification {
	t.Helper()
	var raw []string
	err := tm.w.e.Core.Pool.Gorm(tm.w.ctx).Table("at_user_events").Where("type = ?", notify.EventType).Order("seq").Pluck("payload", &raw).Error
	if err != nil {
		t.Fatal(err)
	}
	out := make([]notify.Notification, len(raw))
	for i, r := range raw {
		_ = json.Unmarshal([]byte(r), &out[i])
	}
	return out
}

// nextNote waits for a notification event after the first `after` with op.
func (tm *team) nextNote(t *testing.T, after int, op string) notify.Notification {
	t.Helper()
	var found notify.Notification
	eventually(t, "notification "+op, func() bool {
		for _, n := range tm.notes(t)[after:] {
			if n.Op == op {
				found = n
				return true
			}
		}
		return false
	})
	return found
}

func (tm *team) itemStatuses(t *testing.T) string {
	t.Helper()
	var s string
	if err := store.QueryRow(tm.w.ctx, tm.w.e.Core.Pool, `SELECT COALESCE(string_agg(kind || '=' || status, ',' ORDER BY created_at, id), '')
		FROM at_notification_items`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// TestSystemNotifications (#135): cards to the user, an acceptance and notify_user raise one
// notification per conversation (the cards of one turn coalesce), on the user stream and the
// registered devices; answering withdraws it once nothing is open there (a badge update before);
// the user's reply in the chat answers notify_user; muted projects stay silent.
func TestSystemNotifications(t *testing.T) {
	const window = time.Second
	w := newWorldWith(t, nil, func(e *engine.Engine) { e.Notify.CoalesceWindow = window })
	tm := teamIn(t, w)
	sink := newWebPushSink(t)
	w.e.Notify.HTTP = sink.srv.Client()

	var settings struct {
		Settings notify.Prefs `json:"settings"`
		Push     struct {
			VAPIDPublicKey string `json:"vapid_public_key"`
		} `json:"push"`
		UnreadTotal int `json:"unread_total"`
	}
	tm.b.must(200, "GET", "/api/me/notifications", nil, &settings)
	if settings.Push.VAPIDPublicKey == "" || !settings.Settings.Enabled || !settings.Settings.Types.AIRequest || settings.UnreadTotal != 0 {
		t.Fatalf("settings %+v", settings)
	}
	var dev notify.DeviceView
	tm.b.must(200, "POST", "/api/me/push-devices", map[string]any{"platform": "web", "device_name": "Chrome", "web_push": sink.subscription()}, &dev)
	if !dev.CurrentSession || dev.Platform != "web" {
		t.Fatalf("device %+v", dev)
	}
	tag := "conv:" + tm.thread.ID

	// Two cards in one turn: one notification. The windows are fixed slots of the clock, so ask at
	// the start of one: the end of a slot between the cards makes two.
	time.Sleep(time.Until(time.Now().Truncate(window).Add(window)))
	tm.lead.mustCall("ask_user", map[string]any{"question": "A 还是 B？", "options": []string{"A", "B"}})
	tm.lead.mustCall("ask_user", map[string]any{"question": "C 还是 D？", "options": []string{"C", "D"}})
	n := tm.nextNote(t, 0, notify.OpSend)
	if n.Tag != tag || n.Kind != notify.KindQuestion || !strings.HasPrefix(n.Body, "有 2 项需要你处理：lead-1 提问：C 还是 D？") ||
		n.Title != "p · #"+itoa(tm.thread.No)+" Work" || !strings.Contains(n.URL, "/threads/"+itoa(tm.thread.No)+"?card=") || n.UnreadTotal != 2 {
		t.Fatalf("send %+v", n)
	}
	eventually(t, "push sent", func() bool { return strings.Join(sink.ops(), ",") == "send" })
	if sends := len(tm.notes(t)); sends != 1 {
		t.Fatalf("%d events for two cards", sends)
	}

	cards := tm.userCards(t)
	seen := len(tm.notes(t))
	tm.b.must(200, "POST", "/api/conversations/"+tm.thread.ID+"/questions/"+cards[0].ID+"/answer", map[string]string{"answer": "A"}, nil)
	if b := tm.nextNote(t, seen, notify.OpBadge); b.Tag != tag || b.UnreadTotal != 1 {
		t.Fatalf("badge %+v", b)
	}
	seen = len(tm.notes(t))
	tm.b.must(200, "POST", "/api/conversations/"+tm.thread.ID+"/questions/"+cards[1].ID+"/answer", map[string]string{"answer": "C"}, nil)
	if d := tm.nextNote(t, seen, notify.OpDismiss); d.Tag != tag || d.UnreadTotal != 0 {
		t.Fatalf("dismiss %+v", d)
	}
	eventually(t, "push withdrawn", func() bool { return strings.Join(sink.ops(), ",") == "send,dismiss" })

	// notify_user: the lead's message asks; the user's reply in the chat answers it.
	seen = len(tm.notes(t))
	tm.lead.mustCall("notify_user", map[string]any{"text": "部署方案有两种做法，\n你倾向哪种？", "summary": "选部署方案"})
	n = tm.nextNote(t, seen, notify.OpSend)
	if n.Kind != notify.KindAIRequest || n.Body != "选部署方案" || !strings.Contains(n.URL, "?msg=") || n.Tag != tag {
		t.Fatalf("notify_user %+v", n)
	}
	seen = len(tm.notes(t))
	tm.b.must(202, "POST", "/api/conversations/"+tm.thread.ID+"/messages", map[string]any{"content": "选第一种"}, nil)
	if d := tm.nextNote(t, seen, notify.OpDismiss); d.Tag != tag {
		t.Fatalf("reply dismiss %+v", d)
	}

	// The acceptance under merge_policy manual: notified on entering review, withdrawn on leaving.
	if _, err := store.Exec(tm.w.ctx, tm.w.e.Core.Pool, `UPDATE at_projects SET merge_policy = 'manual' WHERE id = $1`, tm.projectID); err != nil {
		t.Fatal(err)
	}
	seen = len(tm.notes(t))
	tm.inTx(t, func(tx *core.Tx) error {
		_, err := core.SetThreadStatus(tm.w.ctx, tx, tm.thread.ID, "review", "")
		return err
	})
	n = tm.nextNote(t, seen, notify.OpSend)
	if n.Kind != notify.KindAcceptance || n.Body != "PR 已就绪，等你验收合并" || !strings.HasSuffix(n.URL, "?card=review") {
		t.Fatalf("acceptance %+v", n)
	}
	seen = len(tm.notes(t))
	tm.inTx(t, func(tx *core.Tx) error {
		_, err := core.SetThreadStatus(tm.w.ctx, tx, tm.thread.ID, "running", "")
		return err
	})
	tm.nextNote(t, seen, notify.OpDismiss)

	// A muted project: the card waits (resolved later) but raises nothing.
	settings.Settings.MutedProjects = []string{tm.projectID}
	tm.b.must(200, "PUT", "/api/me/notifications", settings.Settings, &settings)
	if len(settings.Settings.MutedProjects) != 1 {
		t.Fatalf("muted %v", settings.Settings.MutedProjects)
	}
	seen = len(tm.notes(t))
	tm.lead.mustCall("ask_user", map[string]any{"question": "E？"})
	eventually(t, "card suppressed", func() bool { return strings.HasSuffix(tm.itemStatuses(t), "question=suppressed") })
	for _, x := range tm.notes(t)[seen:] {
		if x.Op == notify.OpSend {
			t.Fatalf("muted project notified: %+v", x)
		}
	}
	tm.b.must(200, "GET", "/api/me/notifications", nil, &settings)
	if settings.UnreadTotal != 1 {
		t.Fatalf("muted project not counted (the inbox lists it): %d", settings.UnreadTotal)
	}
	// A new user stream starts with the badge, so a client that missed the dismissals settles.
	user := tm.b.stream("/api/events", "")
	user.wait(t, notify.EventType, `"op":"badge"`)
	user.mu.Lock()
	first := user.frames[0]
	user.mu.Unlock()
	if first.Event != notify.EventType || first.Data != `{"op":"badge","tag":"badge","unread_total":1}` {
		t.Fatalf("first frame %+v", first)
	}

	// Bad quiet hours are refused; the test notification reaches the stream and the device.
	bad := settings.Settings
	bad.DND.Timezone = "Mars/Base"
	if code, _ := tm.b.do("PUT", "/api/me/notifications", bad); code != 422 {
		t.Fatalf("bad timezone: %d", code)
	}
	var res notify.TestResult
	tm.b.must(200, "POST", "/api/me/notifications/test", map[string]any{}, &res)
	if res.Sent != 1 || !res.SSE {
		t.Fatalf("test %+v", res)
	}
	var list struct {
		Items []notify.DeviceView `json:"items"`
	}
	tm.b.must(200, "GET", "/api/me/push-devices", nil, &list)
	if len(list.Items) != 1 || !list.Items[0].CurrentSession {
		t.Fatalf("devices %+v", list.Items)
	}
	tm.b.must(204, "DELETE", "/api/me/push-devices/"+dev.ID, nil, nil)
	if code, _ := tm.b.do("DELETE", "/api/me/push-devices/"+dev.ID, nil); code != 404 {
		t.Fatalf("delete twice: %d", code)
	}

	// The admin's push settings (the first user is the admin): validated, key write-only.
	var admin notify.PushAdmin
	tm.b.must(200, "GET", "/api/admin/push", nil, &admin)
	if admin.KeySet || admin.Usable || admin.VAPIDPublicKey != settings.Push.VAPIDPublicKey {
		t.Fatalf("admin push %+v", admin)
	}
	if code, _ := tm.b.do("PUT", "/api/admin/push", map[string]any{"apns_enabled": true, "team_id": "TEAM123456"}); code != 422 {
		t.Fatalf("incomplete APNs: %d", code)
	}
}

// TestNotificationDeviceGoesWithSession: signing out removes the devices registered from that session.
func TestNotificationDeviceGoesWithSession(t *testing.T) {
	w := newWorld(t, nil)
	b := w.signUp("devices@example.com")
	sink := newWebPushSink(t)
	b.must(200, "POST", "/api/me/push-devices", map[string]any{"platform": "desktop", "desktop_id": "mac-1"}, nil)
	b.must(200, "POST", "/api/me/push-devices", map[string]any{"platform": "web", "web_push": sink.subscription()}, nil)
	var n int
	count := func() int {
		if err := store.QueryRow(w.ctx, w.e.Core.Pool, `SELECT count(*) FROM at_push_devices`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count() != 2 {
		t.Fatalf("devices %d", n)
	}
	b.must(204, "POST", "/auth/logout", nil, nil)
	if count() != 0 {
		t.Fatalf("devices after sign-out %d", n)
	}
}

// TestNotifyUserWithdrawn (#135): the coordinator's notify_user links to its message on the project
// page and the user's reply there withdraws it; a lead's is withdrawn by the user's words forwarded
// into the thread or said to a member, and goes away as soon as its thread ends, on every device.
func TestNotifyUserWithdrawn(t *testing.T) {
	w := newWorldWith(t, nil, func(e *engine.Engine) { e.Notify.CoalesceWindow = 50 * time.Millisecond })
	tm := teamIn(t, w)
	sink := newWebPushSink(t)
	w.e.Notify.HTTP = sink.srv.Client()
	tm.b.must(200, "POST", "/api/me/push-devices", map[string]any{"platform": "web", "web_push": sink.subscription()}, nil)

	var coord struct {
		ConversationID string `json:"conversation_id"`
	}
	tm.b.must(200, "GET", "/api/projects/"+tm.projectID+"/coordinator", nil, &coord)
	tm.b.must(202, "POST", "/api/conversations/"+coord.ConversationID+"/messages", map[string]any{"content": "接下来做什么？"}, nil)
	coordinator, _ := expectOpen(t, w, tm.n, "coordinator")
	coordinator.mustCall("notify_user", map[string]any{"text": "先做登录还是先做支付？", "summary": "定优先级"})
	n := tm.nextNote(t, 0, notify.OpSend)
	if n.Kind != notify.KindAIRequest || n.Tag != "conv:"+coord.ConversationID || n.ThreadNo != nil ||
		!strings.HasPrefix(n.URL, "/projects/"+tm.projectID+"?msg=") {
		t.Fatalf("coordinator notify_user %+v", n)
	}
	seen := len(tm.notes(t))
	var reply struct {
		ID int64 `json:"id"`
	}
	tm.b.must(202, "POST", "/api/conversations/"+coord.ConversationID+"/messages", map[string]any{"content": "先做登录"}, &reply)
	if d := tm.nextNote(t, seen, notify.OpDismiss); d.Tag != n.Tag {
		t.Fatalf("coordinator reply dismiss %+v", d)
	}

	// The user's words reaching the thread another way than its chat box answer the lead too:
	// forwarded from the project chat, or said straight to it (POST /members/{name}/message).
	threadTag := "conv:" + tm.thread.ID
	for _, say := range []func(){
		func() {
			tm.b.must(200, "POST", "/api/conversations/"+coord.ConversationID+"/forward", map[string]any{"message_ids": []int64{reply.ID}, "thread_no": tm.thread.No}, nil)
		},
		func() {
			tm.b.must(202, "POST", "/api/threads/"+tm.thread.ID+"/members/lead-1/message", map[string]any{"content": "按这个拆"}, nil)
		},
	} {
		seen = len(tm.notes(t))
		tm.lead.mustCall("notify_user", map[string]any{"text": "这样拆可以吗？"})
		if n := tm.nextNote(t, seen, notify.OpSend); n.Tag != threadTag {
			t.Fatalf("lead notify_user %+v", n)
		}
		seen = len(tm.notes(t))
		say()
		if d := tm.nextNote(t, seen, notify.OpDismiss); d.Tag != threadTag {
			t.Fatalf("dismiss %+v", d)
		}
	}

	seen = len(tm.notes(t))
	tm.lead.mustCall("notify_user", map[string]any{"text": "要不要顺手升级依赖？", "summary": "升级依赖"})
	n = tm.nextNote(t, seen, notify.OpSend)
	if n.Tag != "conv:"+tm.thread.ID || !strings.Contains(n.URL, "/threads/"+itoa(tm.thread.No)+"?msg=") {
		t.Fatalf("lead notify_user %+v", n)
	}
	seen = len(tm.notes(t))
	tm.inTx(t, func(tx *core.Tx) error {
		th, err := core.ThreadByID(tm.w.ctx, tx, tm.thread.ID)
		if err != nil {
			return err
		}
		return w.e.Orch.SetStatus(tm.w.ctx, tx, th, "done", "")
	})
	if d := tm.nextNote(t, seen, notify.OpDismiss); d.Tag != n.Tag || d.UnreadTotal != 0 {
		t.Fatalf("thread done dismiss %+v", d)
	}
	if s := tm.itemStatuses(t); strings.Contains(s, "ai_request=sent") {
		t.Fatalf("items after the thread ended: %s", s)
	}
	// Pushes go out concurrently and a send whose request was already answered is dropped, so only
	// the withdrawals are counted.
	eventually(t, "push withdrawn on every device", func() bool {
		return strings.Count(strings.Join(sink.ops(), ","), notify.OpDismiss) == 4
	})
}

// TestNotifyOnAskOff: with the project's "成员提问时通知我" off a card to the user stays open and
// counted but sends nothing (no event "send", no push), while notify_user still notifies; switched
// back on, the next card is notified again.
func TestNotifyOnAskOff(t *testing.T) {
	w := newWorldWith(t, nil, func(e *engine.Engine) { e.Notify.CoalesceWindow = 50 * time.Millisecond })
	tm := teamIn(t, w)
	sink := newWebPushSink(t)
	w.e.Notify.HTTP = sink.srv.Client()
	tm.b.must(200, "POST", "/api/me/push-devices", map[string]any{"platform": "web", "web_push": sink.subscription()}, nil)
	setAsk := func(on bool) {
		tm.b.must(200, "PATCH", "/api/projects/"+tm.projectID, map[string]any{"delivery": map[string]any{"notify_on_ask": on}}, nil)
	}

	setAsk(false)
	tm.lead.mustCall("ask_user", map[string]any{"question": "A 还是 B？"})
	eventually(t, "card suppressed", func() bool { return tm.itemStatuses(t) == "question=suppressed" })
	for _, x := range tm.notes(t) {
		if x.Op == notify.OpSend {
			t.Fatalf("card notified with notify_on_ask off: %+v", x)
		}
	}
	var settings struct {
		UnreadTotal int `json:"unread_total"`
	}
	tm.b.must(200, "GET", "/api/me/notifications", nil, &settings)
	if settings.UnreadTotal != 1 || len(tm.userCards(t)) != 1 {
		t.Fatalf("open count %d, cards %d", settings.UnreadTotal, len(tm.userCards(t)))
	}

	tm.lead.mustCall("notify_user", map[string]any{"text": "看一下这个方案？", "summary": "看方案"})
	if n := tm.nextNote(t, 0, notify.OpSend); n.Kind != notify.KindAIRequest {
		t.Fatalf("notify_user %+v", n)
	}
	eventually(t, "notify_user pushed", func() bool { return strings.Join(sink.ops(), ",") == "send" })

	setAsk(true)
	seen := len(tm.notes(t))
	tm.lead.mustCall("ask_user", map[string]any{"question": "C 还是 D？"})
	if n := tm.nextNote(t, seen, notify.OpSend); n.Kind != notify.KindQuestion || !strings.Contains(n.Body, "C 还是 D？") {
		t.Fatalf("card with notify_on_ask on %+v", n)
	}
}
