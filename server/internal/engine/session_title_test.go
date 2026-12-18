package engine_test

import (
	"fmt"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
)

// TestSessionTitles (#83): a session starts with the first line of its message (truncated) or, with
// attachments only, 附件会话（…） (fallback); the first # heading of an employee's reply then names it
// (generated), from whichever reply has one first. A generated or typed (manual) title stays; a
// taken name gets (2); a mid-turn paragraph names it only as the turn's final text. Projects
// keep their typed names, and the title model's routes are gone.
func TestSessionTitles(t *testing.T) {
	_, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	b := w.signUp("titles@example.com")
	var node nodeCreated
	b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	b.must(200, "GET", "/api/roles", nil, nil)
	n := w.connect(node.Token, nodetest.Options{})

	type view struct {
		ID          string
		Name        string
		TitleSource string `json:"title_source"`
	}
	project := func(id string) view {
		var v view
		b.must(200, "GET", "/api/projects/"+id, nil, &v)
		return v
	}
	waitTitle := func(id, name, source string) {
		t.Helper()
		eventually(t, "title "+name, func() bool { v := project(id); return v.Name == name && v.TitleSource == source })
	}
	// start opens a session and returns it with its employee, the first message delivered.
	start := func(body map[string]any) (view, *fakeAgent) {
		t.Helper()
		body["role"], body["node_id"], body["repos"] = "dev", node.Node.ID, []any{}
		var created struct{ Project view }
		b.must(201, "POST", "/api/sessions", body, &created)
		emp, open := expectOpen(t, w, n, "lead-1")
		emp.send(protocol.TypeSessionDelivered, protocol.SessionDelivered{SessionID: protocol.SessionID(emp.session), MsgID: open.FirstMessage.MsgID})
		return created.Project, emp
	}
	reply := func(emp *fakeAgent, text string) {
		emp.event("text", func(ev *protocol.SessionEvent) { f := true; ev.Text, ev.Final = &text, &f })
	}
	// settle waits for a last reply: the session's earlier replies (and their titles) are handled by then.
	settled := 0
	settle := func(id string, emp *fakeAgent) {
		t.Helper()
		settled++
		last := fmt.Sprintf("收尾 %d", settled)
		reply(emp, last)
		eventually(t, "replies recorded", func() bool {
			return countRows(t, w, `SELECT count(*) FROM at_messages m JOIN at_threads t ON t.id = m.conversation_id
				WHERE t.project_id = $1 AND m.role = 'leader' AND m.content = $2`, id, last) == 1
		})
	}

	p, emp := start(map[string]any{"message": "修复登录后的跳转\n前端在 o/web"})
	if p.Name != "修复登录后的跳转" || p.TitleSource != "truncated" {
		t.Fatalf("created %+v", p)
	}
	reply(emp, "我先看看路由。\n```md\n# 代码块里的不算\n```\n## 二级标题也不算")
	settle(p.ID, emp)
	if v := project(p.ID); v.Name != "修复登录后的跳转" || v.TitleSource != "truncated" {
		t.Fatalf("named without a heading %+v", v)
	}
	reply(emp, "好的。\n\n# **登录**跳转修复\n\n改了 `router.ts`。")
	waitTitle(p.ID, "登录跳转修复", "generated")
	reply(emp, "# 后来的标题")
	settle(p.ID, emp)
	if v := project(p.ID); v.Name != "登录跳转修复" {
		t.Fatalf("a generated title replaced %+v", v)
	}

	twin, emp2 := start(map[string]any{"message": "另一个会话"})
	reply(emp2, "# 登录跳转修复")
	waitTitle(twin.ID, "登录跳转修复 (2)", "generated")

	typed, emp3 := start(map[string]any{"message": "先随便说说"})
	b.must(200, "PATCH", "/api/projects/"+typed.ID, map[string]any{"name": "我自己起的名字"}, nil)
	reply(emp3, "# 不该覆盖")
	settle(typed.ID, emp3)
	if v := project(typed.ID); v.Name != "我自己起的名字" || v.TitleSource != "manual" {
		t.Fatalf("a typed title replaced %+v", v)
	}

	png := b.userUpload("shot.png", onePixelPNG)
	only, emp4 := start(map[string]any{"message": "", "attachments": []string{png.ID}})
	if only.Name != "附件会话（1 张图片）" || only.TitleSource != "fallback" {
		t.Fatalf("attachments only %+v", only)
	}
	reply(emp4, "截图是登录页的报错。\n# 截图里的报错排查")
	waitTitle(only.ID, "截图里的报错排查", "generated")

	// A paragraph said mid-turn (#169) is shown but has a reply's effects only once the turn's
	// final text repeats it.
	seg, emp5 := start(map[string]any{"message": "分段会话"})
	say(emp5, "# 中途段落的标题", false)
	settle(seg.ID, emp5)
	if v := project(seg.ID); v.Name != "分段会话" || v.TitleSource != "truncated" {
		t.Fatalf("named by a segment %+v", v)
	}
	say(emp5, "# 最后一段", false)
	say(emp5, "# 最后一段", true)
	waitTitle(seg.ID, "最后一段", "generated")

	b.must(422, "POST", "/api/sessions", map[string]any{"message": " ", "role": "dev", "repos": []any{}}, nil)
	b.must(422, "POST", "/api/sessions", map[string]any{"message": "", "role": "dev", "repos": []any{}, "attachments": []string{"", " "}}, nil) // blank ids are no attachment

	var proj view
	b.must(201, "POST", "/api/projects", map[string]any{"name": "普通项目"}, &proj)
	if proj.TitleSource != "manual" {
		t.Fatalf("project %+v", proj)
	}
	for _, r := range [][2]string{{"POST", "/api/projects/" + proj.ID + "/title"}, {"GET", "/api/title-model/config"}, {"GET", "/api/admin/title-model"}} {
		if code, _ := b.do(r[0], r[1], nil); code < 400 {
			t.Fatalf("%s %s still answers %d", r[0], r[1], code)
		}
	}
}
