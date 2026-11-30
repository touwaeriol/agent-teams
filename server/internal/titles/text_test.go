package titles

import (
	"strings"
	"testing"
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

// TestHeading: the first "# " line outside fenced code, without inline marks and closing #s,
// shortened; ## headings, indented or fenced #s and a bare # are no title. Fences follow
// CommonMark: a block closes on its own character at least as long (a shorter or other fence
// inside is code), a backtick line with more backticks is inline code, 4 spaces is no fence.
func TestHeading(t *testing.T) {
	cases := map[string]string{
		"好的。\n\n# 登录跳转修复\n\n正文\n# 第二个标题":                "登录跳转修复",
		"## 二级标题\n### 三级\n正文":                           "",
		"```md\n# 代码块里的标题\n```\n# 真正的标题":                "真正的标题",
		"~~~\n# 也在代码块里\n~~~":                            "",
		"````md\n```bash\n# 安装依赖\n```\n````\n# 外层代码块之后": "外层代码块之后",
		"~~~\n```js\n# 注释\n~~~\n# 波浪线代码块之后":             "波浪线代码块之后",
		"```\n# 甲\n```js\n# 乙\n```\n# 丙":                "丙",
		"```# foo``` 是行内代码\n# 行内代码之后":                   "行内代码之后",
		"    ```\n# 缩进四格不是代码块":                          "缩进四格不是代码块",
		"没有标题的回复":                                       "",
		"  # 缩进的不算\n#没有空格也不算\n#\n# ":                    "",
		"# **修复** `login` 的 [跳转](https://x.y) _问题_ ##":  "修复 login 的 跳转 问题",
		"# snake_case 与 C#\r\n":                         "snake_case 与 C#",
		"# " + strings.Repeat("长", 50):                  strings.Repeat("长", TruncatedRunes) + "…",
	}
	for in, want := range cases {
		if got := Heading(in); got != want {
			t.Errorf("Heading(%q) = %q, want %q", in, got, want)
		}
	}
}
