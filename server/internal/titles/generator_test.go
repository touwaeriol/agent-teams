package titles

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/auth"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// fixture is a store with a user, a fake chat completions API and a generator using it.
type fixture struct {
	t      *testing.T
	ctx    context.Context
	s      *store.Store
	g      *Generator
	user   string
	events *recorder
	mu     sync.Mutex
	answer func(transcript string) (int, string) // status, title
	asked  []string
}

type recorder struct {
	mu   sync.Mutex
	seen []string
}

func (r *recorder) User(_ context.Context, _, typ string, payload any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, typ+":"+payload.(map[string]any)["project_id"].(string))
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.seen)
}

func newFixture(t *testing.T, configured bool) *fixture {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	u, err := s.CreateUser(ctx, "t@example.com", "h")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, ctx: ctx, s: s, user: u.ID, events: &recorder{}}
	f.answer = func(string) (int, string) { return 200, "会话导航条与刻度压缩方案" }
	api := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(api.Close)
	box := auth.NewSecretBox("test-secret")
	f.g = &Generator{Store: s, Box: box, Events: f.events, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if configured {
		sealed, _ := box.Seal("sk-test-key-1234")
		if err := s.SaveSetting(ctx, SettingKey, Settings{Enabled: true, BaseURL: api.URL + "/v1", Model: "light", SealedKey: sealed}); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *fixture) serve(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model    string `json:"model"`
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer sk-test-key-1234" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	raw, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(raw, &body)
	var fields map[string]any
	_ = json.Unmarshal(raw, &fields)
	if _, ok := fields["temperature"]; ok || fields["max_tokens"] != nil { // reasoning models refuse them
		http.Error(w, `{"error":{"message":"unsupported parameter"}}`, http.StatusBadRequest)
		return
	}
	transcript := body.Messages[len(body.Messages)-1].Content
	f.mu.Lock()
	f.asked = append(f.asked, transcript)
	answer := f.answer
	f.mu.Unlock()
	status, title := answer(transcript)
	if status != 200 {
		http.Error(w, `{"error":{"message":"overloaded"}}`, status)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": title}}}})
}

func (f *fixture) setAnswer(fn func(string) (int, string)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answer = fn
}

func (f *fixture) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.asked)
}

// session stores a session named name (from source) with its thread and the given messages
// (role:content; role user, leader or system).
func (f *fixture) session(name, source string, messages ...string) store.Project {
	f.t.Helper()
	p, err := f.s.CreateProject(f.ctx, f.user, store.NewProject{Name: name, WorkMode: "worktree", Kind: store.KindSession, TitleSource: source})
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec(`INSERT INTO at_conversations (id, user_id, project_id, kind) VALUES ($1, $2, $3, 'thread')`, p.ID, f.user, p.ID)
	f.exec(`INSERT INTO at_threads (id, project_id, user_id, no, title, brief, status, branch) VALUES ($1, $2, $3, 1, $4, '', 'running', 'b')`, p.ID, p.ID, f.user, name)
	for _, m := range messages {
		f.say(p.ID, m)
	}
	return p
}

func (f *fixture) say(projectID, m string) {
	f.t.Helper()
	role, content, _ := strings.Cut(m, ":")
	f.exec(`INSERT INTO at_messages (conversation_id, role, author, content) VALUES ($1, $2, $2, $3)`, projectID, role, content)
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := store.Exec(f.ctx, f.s.Pool, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) project(id string) store.Project {
	f.t.Helper()
	p, err := f.s.ProjectByID(f.ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *fixture) expect(id, name, source, state string) {
	f.t.Helper()
	f.g.Wait()
	if p := f.project(id); p.Name != name || p.TitleSource != source || p.TitleState != state {
		f.t.Fatalf("got %q %s %s, want %q %s %s", p.Name, p.TitleSource, p.TitleState, name, source, state)
	}
}

// TestGenerateAfterFirstMessage: the truncated title is replaced by the model's, which read the
// user's own words (the @ context left out); the change is pushed as a project event.
func TestGenerateAfterFirstMessage(t *testing.T) {
	f := newFixture(t, true)
	p := f.session("把导航条改成", store.TitleTruncated, "user:把导航条改成刻度\n\n---\n[用户用 @ 引用的上下文]\n\n文件内容")
	f.g.Kick(p.ID, store.TitleTruncated)
	f.expect(p.ID, "会话导航条与刻度压缩方案", store.TitleGenerated, store.TitleIdle)
	if f.asked[0] != "用户：把导航条改成刻度" {
		t.Fatalf("model read %q", f.asked[0])
	}
	if f.events.count() != 2 { // pending, then done
		t.Fatalf("events %v", f.events.seen)
	}
	f.g.Kick(p.ID, store.TitleTruncated) // already generated: nothing more
	f.g.Wait()
	if f.calls() != 1 {
		t.Fatalf("asked again: %d", f.calls())
	}
}

// TestManualWins: a title the user typed is never replaced, neither before the generation nor
// when the user renames the session while the model is writing.
func TestManualWins(t *testing.T) {
	f := newFixture(t, true)
	typed := f.session("我的名字", store.TitleManual, "user:做点什么")
	f.g.Kick(typed.ID, store.TitleTruncated)
	f.expect(typed.ID, "我的名字", store.TitleManual, store.TitleIdle)
	if f.calls() != 0 {
		t.Fatal("model asked for a typed title")
	}

	p := f.session("做点别的", store.TitleTruncated, "user:做点别的")
	f.setAnswer(func(string) (int, string) {
		f.exec(`UPDATE at_projects SET name = '用户改的', title_source = 'manual' WHERE id = $1`, p.ID)
		return 200, "模型的标题"
	})
	f.g.Kick(p.ID, store.TitleTruncated)
	f.expect(p.ID, "用户改的", store.TitleManual, store.TitleIdle)
}

// TestRegenerateOverManual: the menu's 用模型重新生成标题 replaces a typed title.
func TestRegenerateOverManual(t *testing.T) {
	f := newFixture(t, true)
	p := f.session("我的名字", store.TitleManual, "user:修登录页")
	got, err := f.g.Regenerate(f.ctx, p)
	if err != nil || got.TitleState != store.TitlePending {
		t.Fatalf("regenerate %+v %v", got.TitleState, err)
	}
	f.expect(p.ID, "会话导航条与刻度压缩方案", store.TitleGenerated, store.TitleIdle)

	proj, err := f.s.CreateProject(f.ctx, f.user, store.NewProject{Name: "项目", WorkMode: "worktree"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.g.Regenerate(f.ctx, proj); err != ErrNotSession {
		t.Fatalf("project: %v", err)
	}
}

// TestTakenNameGetsNumber: a generated title the user already has gets " (N)".
func TestTakenNameGetsNumber(t *testing.T) {
	f := newFixture(t, true)
	f.session("会话导航条与刻度压缩方案", store.TitleManual)
	f.session("会话导航条与刻度压缩方案 (2)", store.TitleManual)
	p := f.session("改导航", store.TitleTruncated, "user:改导航")
	f.g.Kick(p.ID, store.TitleTruncated)
	f.expect(p.ID, "会话导航条与刻度压缩方案 (3)", store.TitleGenerated, store.TitleIdle)
}

// TestFailureKeepsTitle: a failing model leaves the truncated title and marks the generation
// failed; it is not retried on the next trigger.
func TestFailureKeepsTitle(t *testing.T) {
	f := newFixture(t, true)
	f.setAnswer(func(string) (int, string) { return 503, "" })
	p := f.session("修登录页", store.TitleTruncated, "user:修登录页")
	f.g.Kick(p.ID, store.TitleTruncated)
	f.expect(p.ID, "修登录页", store.TitleTruncated, store.TitleFailed)
	f.g.Kick(p.ID, store.TitleTruncated)
	f.g.Wait()
	if f.calls() != 1 {
		t.Fatalf("retried: %d calls", f.calls())
	}
}

// TestNotConfigured: without a title model the truncated title stays and nothing is marked.
func TestNotConfigured(t *testing.T) {
	f := newFixture(t, false)
	p := f.session("修登录页", store.TitleTruncated, "user:修登录页")
	f.g.Kick(p.ID, store.TitleTruncated)
	f.expect(p.ID, "修登录页", store.TitleTruncated, store.TitleIdle)
	if _, err := f.g.Regenerate(f.ctx, p); err != ErrNotConfigured {
		t.Fatalf("regenerate: %v", err)
	}
}

// TestFallbackWaitsForReply: a session started with attachments only is named once the employee
// replied, from the reply (system notes left out).
func TestFallbackWaitsForReply(t *testing.T) {
	f := newFixture(t, true)
	p := f.session("附件会话（2 张图片）", store.TitleFallback, "user:", "system:会话已开始")
	f.g.Kick(p.ID, store.TitleFallback)
	f.expect(p.ID, "附件会话（2 张图片）", store.TitleFallback, store.TitleIdle)
	if f.calls() != 0 {
		t.Fatal("model asked before the reply")
	}
	f.say(p.ID, "leader:两张截图都是登录页的报错，我先查表单校验。")
	f.g.Kick(p.ID, store.TitleFallback)
	f.expect(p.ID, "会话导航条与刻度压缩方案", store.TitleGenerated, store.TitleIdle)
	if f.asked[0] != "员工：两张截图都是登录页的报错，我先查表单校验。" {
		t.Fatalf("model read %q", f.asked[0])
	}
}

// TestRestartEndsPending: a generation a stopped process left pending is marked failed at start,
// so the session can be named again (the menu's regenerate) instead of showing 生成中 forever.
func TestRestartEndsPending(t *testing.T) {
	f := newFixture(t, true)
	p := f.session("修登录页", store.TitleTruncated, "user:修登录页")
	f.exec(`UPDATE at_projects SET title_state = 'pending' WHERE id = $1`, p.ID)
	if _, err := f.g.Regenerate(f.ctx, f.project(p.ID)); err != nil {
		t.Fatal(err)
	}
	f.g.Wait()
	if f.calls() != 0 {
		t.Fatal("a pending title was claimed twice")
	}
	f.g.Recover(f.ctx)
	f.expect(p.ID, "修登录页", store.TitleTruncated, store.TitleFailed)
	if _, err := f.g.Regenerate(f.ctx, f.project(p.ID)); err != nil {
		t.Fatal(err)
	}
	f.expect(p.ID, "会话导航条与刻度压缩方案", store.TitleGenerated, store.TitleIdle)
}

// TestRenameDuringFailedGeneration: the user renames the session while the model is writing (the
// rename resets the state to idle, as PATCH does) and the model then fails: manual + idle stays.
func TestRenameDuringFailedGeneration(t *testing.T) {
	f := newFixture(t, true)
	p := f.session("修登录页", store.TitleTruncated, "user:修登录页")
	f.setAnswer(func(string) (int, string) {
		f.exec(`UPDATE at_projects SET name = '用户改的', title_source = 'manual', title_state = 'idle' WHERE id = $1`, p.ID)
		return 503, ""
	})
	f.g.Kick(p.ID, store.TitleTruncated)
	f.expect(p.ID, "用户改的", store.TitleManual, store.TitleIdle)
}
