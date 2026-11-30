package titles

import (
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func TestClean(t *testing.T) {
	cases := map[string]string{
		"修一下登录页": "修一下登录页",
		"看看 @README.md\n\n---\n[用户用 @ 引用的上下文]\n\n文件内容": "看看 @README.md",
		"这张图里的报错\n\n[附件]\n- img_1 shot.png":            "这张图里的报错",
		"[附件]\n- img_1 shot.png":                       "",
		"  \n ":                                        "",
	}
	for in, want := range cases {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTruncated(t *testing.T) {
	if got := Truncated("\n  第一行  \n第二行"); got != "第一行" {
		t.Fatalf("first line %q", got)
	}
	long := strings.Repeat("长", 50)
	if got := Truncated(long); got != strings.Repeat("长", TruncatedRunes)+"…" {
		t.Fatalf("long %q", got)
	}
	if got := Truncated("[附件]\n- img_1 a.png"); got != "" {
		t.Fatalf("attachments only %q", got)
	}
}

func TestFallback(t *testing.T) {
	cases := []struct {
		images, files int
		want          string
	}{
		{2, 0, "附件会话（2 张图片）"},
		{0, 1, "附件会话（1 个文件）"},
		{1, 3, "附件会话（1 张图片、3 个文件）"},
		{0, 0, "附件会话"},
	}
	for _, c := range cases {
		if got := Fallback(c.images, c.files); got != c.want {
			t.Errorf("Fallback(%d,%d) = %q", c.images, c.files, got)
		}
	}
}

// TestTranscript: only the user's words (interrupts too) and the employee's replies, cleaned; cards,
// system notes, relayed messages, schedule notes and scheduled posts written as the user are left out.
func TestTranscript(t *testing.T) {
	lines := []store.ChatLine{
		{Role: "user", Kind: "chat", Content: "把导航条改成刻度\n\n---\n[用户用 @ 引用的上下文]\n\n秘密内容"},
		{Role: "system", Kind: "chat", Content: "会话已开始"},
		{Role: "user", Kind: "relay", Content: "转来的消息"},
		{Role: "leader", Kind: "chat", Content: "定时提醒", Meta: map[string]any{"schedule_note": true}},
		{Role: "leader", Kind: "question", Content: "选哪种？"},
		{Role: "user", Kind: "chat", Content: "定时任务：每天汇报", Meta: map[string]any{"system_post": true, "schedule_id": "s1"}},
		{Role: "user", Kind: "chat", Content: "旧的定时任务消息", Meta: map[string]any{"schedule_id": "s0"}},
		{Role: "leader", Kind: "chat", Content: "好的，我先看看 Rail 组件。"},
		{Role: "user", Kind: "interrupt", Content: "先停一下，改成右侧"},
		{Role: "leader", Kind: "interrupt", Content: "不该有的"},
	}
	text, replied := Transcript(lines)
	if !replied {
		t.Fatal("reply not seen")
	}
	want := "用户：把导航条改成刻度\n\n员工：好的，我先看看 Rail 组件。\n\n用户：先停一下，改成右侧"
	if text != want {
		t.Fatalf("transcript %q", text)
	}
	if _, replied := Transcript(lines[:3]); replied {
		t.Fatal("no reply yet")
	}
}

func TestTidy(t *testing.T) {
	cases := map[string]string{
		"会话导航条与刻度压缩方案":                   "会话导航条与刻度压缩方案",
		"标题：「登录页表单校验统一提示」。\n解释一下":        "登录页表单校验统一提示",
		"\"Fix login form validation.\"": "Fix login form validation",
		"  ":                             "",
	}
	for in, want := range cases {
		if got := Tidy(in); got != want {
			t.Errorf("Tidy(%q) = %q, want %q", in, got, want)
		}
	}
}
