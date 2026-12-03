package core

import (
	"reflect"
	"strings"
	"testing"
)

func TestEventRecord(t *testing.T) {
	meta := map[string]any{"to": "lead-1", "stalled": true}
	ev := SystemEvent{Type: EventCheck, Title: "  第一行\n第二行", Ref: &SystemEventRef{ThreadNo: 3}}
	rec := EventRecord("c1", "原文\n全部保留", ev, meta)
	if rec.ConversationID != "c1" || rec.Role != "system" || rec.Author != "platform" || rec.Kind != EventKind || rec.Content != "原文\n全部保留" {
		t.Fatalf("record %+v", rec)
	}
	if rec.Meta["to"] != "lead-1" || rec.Meta["stalled"] != true {
		t.Fatalf("caller meta lost: %+v", rec.Meta)
	}
	got := rec.Meta[EventMeta].(SystemEvent)
	if got.Title != "第一行" || got.Type != EventCheck || got.Ref.ThreadNo != 3 {
		t.Fatalf("event %+v", got)
	}
	if _, ok := meta[EventMeta]; ok {
		t.Fatal("the caller's meta must not be changed")
	}
	long := EventRecord("c1", "x", SystemEvent{Type: EventNotice, Title: strings.Repeat("长", 100)}, nil)
	if title := long.Meta[EventMeta].(SystemEvent).Title; len([]rune(title)) != EventTitleMax || !strings.HasSuffix(title, "…") {
		t.Fatalf("long title %q", title)
	}
}

func TestEventOf(t *testing.T) {
	m := Message{Kind: EventKind, Meta: map[string]any{EventMeta: map[string]any{"type": "task", "title": "t3", "status": "done",
		"ref": map[string]any{"task_id": "t3"}}}}
	ev, ok := EventOf(m)
	if !ok || !reflect.DeepEqual(ev, SystemEvent{Type: "task", Title: "t3", Status: "done", Ref: &SystemEventRef{TaskID: "t3"}}) {
		t.Fatalf("EventOf %+v %v", ev, ok)
	}
	if _, ok := EventOf(Message{Kind: "note", Meta: m.Meta}); ok {
		t.Fatal("a note is not an event")
	}
}

func TestEventFromText(t *testing.T) {
	cases := []struct {
		text string
		want SystemEvent
	}{
		{"【定时唤醒：检查 CI】（你用 schedule_create 设置的，id sc_1）\n看看", SystemEvent{Type: EventWake, Title: "检查 CI"}},
		{"【定时任务：日报】（统筹设置的定时任务）\n汇总", SystemEvent{Type: EventSchedule, Title: "日报"}},
		{"[Thread #12 · 修复时区 · done] 已部署", SystemEvent{Type: EventThreadStatus, Title: "#12 修复时区", Status: "done", Ref: &SystemEventRef{ThreadNo: 12}}},
		{"[Thread #7 · 系统事件]\n简报", SystemEvent{Type: EventBrief, Title: "#7 系统事件", Ref: &SystemEventRef{ThreadNo: 7}}},
		{"[Thread #7 · 修复 · 时区]\n简报", SystemEvent{Type: EventBrief, Title: "#7 修复 · 时区", Ref: &SystemEventRef{ThreadNo: 7}}},
		{"[Thread #7 · 修复 · 时区]", SystemEvent{Type: EventBrief, Title: "#7 修复 · 时区", Ref: &SystemEventRef{ThreadNo: 7}}},
		{"[Thread #7 · 验收未通过] 少测试", SystemEvent{Type: EventCheck, Title: "#7 验收未通过", Ref: &SystemEventRef{ThreadNo: 7}}},
		{"（平台）[Thread #7 · 可以收尾] 写报告", SystemEvent{Type: EventCheck, Title: "#7 可以收尾", Ref: &SystemEventRef{ThreadNo: 7}}},
		{"[Task t3 · dev-2 · failed] 测试挂了", SystemEvent{Type: EventTask, Title: "t3 · dev-2", Status: "failed", Ref: &SystemEventRef{TaskID: "t3"}}},
		{"[Task t3 · cancelled] (group g) 收尾", SystemEvent{Type: EventTask, Title: "t3", Status: "cancelled", Ref: &SystemEventRef{TaskID: "t3"}}},
		{"[Meeting m2 · 开会] 到场：a、b", SystemEvent{Type: EventMeeting, Title: "m2 · 开会", Ref: &SystemEventRef{MeetingID: "m2"}}},
		{"[Answer to q5] 今晚\n22:00", SystemEvent{Type: EventAnswer, Title: "q5", Quote: "今晚\n22:00", Ref: &SystemEventRef{QuestionID: "q5"}}},
		{"[Question q6 from dev-1 · t2]\n用哪个？", SystemEvent{Type: EventQuestion, Title: "q6 · dev-1 · t2", Ref: &SystemEventRef{QuestionID: "q6"}}},
		{"[Permission request q7 from dev-1]\n工具：Bash", SystemEvent{Type: EventPermission, Title: "q7 · dev-1", Ref: &SystemEventRef{QuestionID: "q7"}}},
		{"[交付物批注] 对「稿」的批注：改灰色\n（这一版由 dev-4 发布，dev-4 已不在，批注转给你；需要改稿就派给合适的成员。）",
			SystemEvent{Type: EventComment, Title: "「稿」", Quote: "改灰色"}},
		{"（平台）Claude 使用限额已重置。\n继续", SystemEvent{Type: EventNotice, Title: "Claude 使用限额已重置。"}},
		{"[平台] 岗位编制缩减：t1 → dev", SystemEvent{Type: EventNotice, Title: "岗位编制缩减：t1 → dev"}},
		{"[Merge · t3 · dev-2 · merged] 已合并", SystemEvent{Type: EventNotice, Title: "Merge · t3 · dev-2 · merged"}},
	}
	for _, c := range cases {
		if got := EventFromText(c.text); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q:\n got %+v %+v\nwant %+v %+v", c.text, got, got.Ref, c.want, c.want.Ref)
		}
	}
}
