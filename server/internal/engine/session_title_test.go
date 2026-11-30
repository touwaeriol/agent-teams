package engine_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestSessionTitles (#83): a session starts with the first line of its message (truncated), then
// the admin's title model names it (generated). A rename is manual; the menu's regenerate writes
// over it. A session with attachments only is 附件会话（…） (fallback) until the employee replies.
// Projects get no generated titles.
func TestSessionTitles(t *testing.T) {
	_, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	admin := w.signUp("title-admin@example.com")
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Content string } `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		title := "登录跳转修复"
		if strings.Contains(body.Messages[len(body.Messages)-1].Content, "截图") {
			title = "截图里的报错排查"
		}
		calls.Add(1)
		_ = json.NewEncoder(rw).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": title}}}})
	}))
	t.Cleanup(model.Close)

	b := w.signUp("titles@example.com")
	var cfg struct{ Enabled bool }
	b.must(200, "GET", "/api/title-model/config", nil, &cfg)
	if cfg.Enabled {
		t.Fatal("title model on before the admin set it up")
	}
	b.must(403, "PUT", "/api/admin/title-model", map[string]any{"enabled": true}, nil)
	admin.must(422, "PUT", "/api/admin/title-model", map[string]any{"enabled": true, "model": "light"}, nil)                      // no key
	admin.must(422, "POST", "/api/admin/title-model/test", map[string]any{"base_url": model.URL + "/v1", "api_key": "sk-x"}, nil) // no model saved or typed
	var saved struct {
		Usable   bool
		KeyLast4 string `json:"key_last4"`
	}
	admin.must(200, "PUT", "/api/admin/title-model", map[string]any{"enabled": true, "model": "light", "base_url": model.URL + "/v1", "api_key": "sk-title-9876"}, &saved)
	if !saved.Usable || saved.KeyLast4 != "9876" {
		t.Fatalf("saved %+v", saved)
	}
	var tested struct{ Title string }
	admin.must(200, "POST", "/api/admin/title-model/test", map[string]any{"base_url": model.URL + "/v1"}, &tested)
	if tested.Title != "登录跳转修复" {
		t.Fatalf("test title %q", tested.Title)
	}
	b.must(200, "GET", "/api/title-model/config", nil, &cfg)
	if !cfg.Enabled {
		t.Fatal("title model off after setup")
	}

	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	b.must(200, "GET", "/api/roles", nil, nil)
	n := w.connect(node.Token, nodetest.Options{})

	type view struct {
		ID          string
		Name        string
		TitleSource string `json:"title_source"`
		TitleState  string `json:"title_state"`
	}
	project := func(id string) view {
		var v view
		b.must(200, "GET", "/api/projects/"+id, nil, &v)
		return v
	}
	waitTitle := func(id, name, source string) {
		t.Helper()
		eventually(t, "title "+name, func() bool {
			v := project(id)
			return v.Name == name && v.TitleSource == source && v.TitleState == "idle"
		})
	}

	var created struct{ Project view }
	b.must(201, "POST", "/api/sessions", map[string]any{"message": "修复登录后的跳转\n前端在 o/web", "role": "dev", "node_id": node.Node.ID, "repos": []any{}}, &created)
	p := created.Project
	if (p.Name != "修复登录后的跳转" || p.TitleSource != "truncated") && p.TitleSource != "generated" { // the model may already be done
		t.Fatalf("created %+v", p)
	}
	emp, open := expectOpen(t, w, n, "lead-1")
	emp.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(emp.session), MsgID: open.FirstMessage.MsgID})
	waitTitle(p.ID, "登录跳转修复", "generated")

	if _, err := store.Exec(w.ctx, w.db.Pool, `UPDATE at_projects SET title_state = 'failed' WHERE id = $1`, p.ID); err != nil {
		t.Fatal(err)
	}
	b.must(200, "PATCH", "/api/projects/"+p.ID, map[string]any{"name": "我自己起的名字"}, nil)
	if v := project(p.ID); v.TitleSource != "manual" || v.TitleState != "idle" { // a typed name ends a failed generation
		t.Fatalf("renamed %+v", v)
	}
	emp.event("text", func(ev *protocol.SessionEvent) { s, f := "改好了", true; ev.Text, ev.Final = &s, &f })
	before := calls.Load()
	var regen view
	b.must(200, "POST", "/api/projects/"+p.ID+"/title", nil, &regen)
	if regen.TitleState != "pending" {
		t.Fatalf("regenerate %+v", regen)
	}
	waitTitle(p.ID, "登录跳转修复", "generated")
	if calls.Load() != before+1 {
		t.Fatalf("model calls %d → %d", before, calls.Load())
	}

	png := b.userUpload("shot.png", onePixelPNG)
	b.must(201, "POST", "/api/sessions", map[string]any{"message": "", "role": "dev", "node_id": node.Node.ID, "repos": []any{}, "attachments": []string{png.ID}}, &created)
	only := created.Project
	if only.Name != "附件会话（1 张图片）" || only.TitleSource != "fallback" {
		t.Fatalf("attachments only %+v", only)
	}
	b.must(422, "POST", "/api/sessions", map[string]any{"message": " ", "role": "dev", "repos": []any{}}, nil)
	b.must(422, "POST", "/api/sessions", map[string]any{"message": "", "role": "dev", "repos": []any{}, "attachments": []string{"", " "}}, nil) // blank ids are no attachment
	emp2, open2 := expectOpen(t, w, n, "lead-1")
	emp2.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(emp2.session), MsgID: open2.FirstMessage.MsgID})
	if v := project(only.ID); v.TitleSource != "fallback" || v.TitleState != "idle" {
		t.Fatalf("named before the reply %+v", v)
	}
	emp2.event("text", func(ev *protocol.SessionEvent) {
		s, f := "截图是登录页的报错，我先查表单。", true
		ev.Text, ev.Final = &s, &f
	})
	waitTitle(only.ID, "截图里的报错排查", "generated")

	var proj view
	b.must(201, "POST", "/api/projects", map[string]any{"name": "普通项目"}, &proj)
	if proj.TitleSource != "manual" {
		t.Fatalf("project %+v", proj)
	}
	b.must(400, "POST", "/api/projects/"+proj.ID+"/title", nil, nil)
}
