package observer

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

func ptr[T any](v T) *T { return &v }

// TestDue: one check each morning (the user's 08:00) and one for each completed milestone; a
// running one is left alone, a failed one is tried again as the same check after ChecksRetry.
func TestDue(t *testing.T) {
	now := time.Date(2026, 12, 26, 2, 0, 0, 0, time.UTC) // 10:00 in Shanghai
	e := &Engine{Limits: DefaultLimits(), Now: func() time.Time { return now }}
	check := func(status string, ago time.Duration) *core.ObserverCheck {
		at := now.Add(-ago)
		return &core.ObserverCheck{ID: "oc_old", Status: status, CreatedAt: at, FinishedAt: &at}
	}
	for name, c := range map[string]struct {
		zone      string
		since     time.Duration // ago; 0: long ago
		milestone *time.Time
		last      *core.ObserverCheck
		want      string // trigger; "" = not due
		again     bool   // the same check
	}{
		"never checked":              {want: triggerDaily},
		"checked this morning":       {last: check(core.CheckCompleted, time.Hour)},
		"skipped this morning":       {last: check(core.CheckSkipped, time.Hour)},
		"checked yesterday":          {last: check(core.CheckCompleted, 20*time.Hour), want: triggerDaily},
		"running since yesterday":    {last: check(core.CheckRunning, 20*time.Hour)},
		"milestone after the check":  {last: check(core.CheckCompleted, time.Hour), milestone: ptr(now.Add(-time.Minute)), want: triggerMilestone},
		"milestone before the check": {last: check(core.CheckCompleted, time.Hour), milestone: ptr(now.Add(-90 * time.Minute))},
		"failed just now":            {last: check(core.CheckFailed, 10*time.Minute)},
		"failed a while ago":         {last: check(core.CheckFailed, 70*time.Minute), want: "", again: true},
		"failed yesterday":           {last: check(core.CheckFailed, 20*time.Hour), want: triggerDaily},
		// 21:00 the day before in New York: that day's 08:00 was 13 hours ago.
		"another time zone":                {zone: "America/New_York", last: check(core.CheckCompleted, 12*time.Hour)},
		"on before this morning":           {since: 3 * time.Hour, want: triggerDaily},
		"on after this morning":            {since: time.Hour},
		"on again after a failed check":    {since: time.Minute, last: check(core.CheckFailed, 70*time.Minute)},
		"on after this morning, long idle": {since: time.Hour, last: check(core.CheckCompleted, 72*time.Hour)},
		"on 11:00 yesterday in New York":   {zone: "America/New_York", since: 10 * time.Hour},
		"on 07:00 yesterday in New York":   {zone: "America/New_York", since: 14 * time.Hour, want: triggerDaily},
		"milestone before it was on":       {since: time.Hour, milestone: ptr(now.Add(-90 * time.Minute))},
		"milestone after it was on":        {since: time.Hour, milestone: ptr(now.Add(-time.Minute)), want: triggerMilestone},
		"unknown time zone":                {zone: "Mars/Base", last: check(core.CheckCompleted, 12*time.Hour), want: triggerDaily},
	} {
		var since time.Time
		if c.since > 0 {
			since = now.Add(-c.since)
		}
		got, at := e.schedule(candidate{ID: "p", Timezone: c.zone, Since: since, MilestoneAt: c.milestone}, c.last, 1)
		due := !at.IsZero() && !at.After(now)
		if !due {
			got = core.ObserverCheck{}
		}
		if due != (c.want != "" || c.again) || got.Trigger != c.want || (got.ID == "oc_old") != c.again {
			t.Errorf("%s: due %v, check %+v", name, due, got)
		}
	}
}

// TestNextTry: when a failed check is made again: an hour later while it has sessions left, else (or
// when that comes first) the next morning at the user's 08:00.
func TestNextTry(t *testing.T) {
	now := time.Date(2026, 12, 26, 2, 0, 0, 0, time.UTC) // 10:00 in Shanghai
	e := &Engine{Limits: DefaultLimits(), Now: func() time.Time { return now }}
	morning := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	late := now.Add(21*time.Hour + 30*time.Minute) // 07:30
	for name, c := range map[string]struct {
		now       time.Time
		zone      string
		milestone *time.Time
		tried     int
		want      time.Time
	}{
		"first failure":             {now: now, tried: 1, want: now.Add(time.Hour)},
		"no session could start":    {now: now, want: now.Add(time.Hour)},
		"both sessions failed":      {now: now, tried: 2, want: morning},
		"another time zone":         {now: now, zone: "America/New_York", tried: 2, want: morning.Add(-11 * time.Hour)},
		"the morning comes first":   {now: late, tried: 1, want: morning},
		"a milestone completed now": {now: now, milestone: ptr(now), tried: 2, want: now},
	} {
		now = c.now
		failed := c.now.Add(-time.Second)
		if c.milestone == nil {
			failed = c.now
		}
		_, at := e.schedule(candidate{Timezone: c.zone, MilestoneAt: c.milestone}, &core.ObserverCheck{Status: core.CheckFailed, CreatedAt: failed, FinishedAt: &failed}, c.tried)
		if !at.Equal(c.want) {
			t.Errorf("%s: %v, want %v", name, at, c.want)
		}
	}
}

// TestSinceNextMorning: switched on after 08:00, the first check is the next morning's.
func TestSinceNextMorning(t *testing.T) {
	now := time.Date(2026, 12, 26, 2, 0, 0, 0, time.UTC) // 10:00 in Shanghai
	e := &Engine{Limits: DefaultLimits(), Now: func() time.Time { return now }}
	want := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
	if check, at := e.schedule(candidate{Since: now}, nil, 0); !at.Equal(want) || check.Trigger != triggerDaily {
		t.Fatalf("%v %q, want %v", at, check.Trigger, want)
	}
}

// TestSettleItem: an item with a thread is never missing: it is as far as its threads.
func TestSettleItem(t *testing.T) {
	threads := map[int]thread{1: {ID: "a", Status: "done"}, 2: {ID: "b", Status: "running"}, 3: {ID: "c", Status: "review"}, 4: {ID: "d", Status: "paused"}}
	for _, c := range []struct {
		status string
		nos    []int
		want   string
		left   int
	}{
		{"missing", nil, "missing", 0}, {"missing", []int{77}, "missing", 0}, {"missing", []int{1}, "todo", 1}, {"missing", []int{1, 2, 3}, "active", 3},
		{"missing", []int{3}, "review", 1}, {"missing", []int{4, 77}, "waiting", 1}, {"done", []int{2}, "done", 1}, {"todo", nil, "todo", 0},
	} {
		it := core.GoalItem{Status: c.status, Threads: c.nos}
		settleItem(&it, threads)
		if it.Status != c.want || it.Threads == nil || len(it.Threads) != c.left {
			t.Errorf("%s %v: %+v, want %s", c.status, c.nos, it, c.want)
		}
	}
}

// TestIssueKey: a problem keeps its key in other words; another kind, thread or point is another.
func TestIssueKey(t *testing.T) {
	threads := map[int]thread{3: {ID: "th_3"}, 4: {ID: "th_4"}}
	base := issue{Kind: "uncovered", Item: "支付 功能", Title: "没人做支付"}
	same := issue{Kind: "uncovered", Item: "「支付」功能", Title: "支付这一块还没有任务负责"}
	if base.key(threads) != same.key(threads) {
		t.Errorf("reworded: %q, %q", base.key(threads), same.key(threads))
	}
	seen := map[string]bool{base.key(threads): true}
	for _, i := range []issue{{Kind: "at_risk", Item: base.Item}, {Kind: "uncovered", Item: "登录"},
		{Kind: "off_goal", Thread: ptr(3), Item: "登录"}, {Kind: "off_goal", Thread: ptr(4)}, {Kind: "off_goal", Thread: ptr(99), Title: "没有的任务"}} {
		if k := i.key(threads); seen[k] {
			t.Errorf("%+v shares key %q", i, k)
		} else {
			seen[k] = true
		}
	}
}

// TestResultOf: what does not hold a usable result says why, in words for the user.
func TestResultOf(t *testing.T) {
	good := map[string]any{"items": []any{map[string]any{"title": "登录", "status": "done", "threads": []int{1}}}, "issues": []any{}, "conclusion": "正常"}
	for name, c := range map[string]struct {
		status string
		res    protocol.AgentResult
		why    string
	}{
		"complete":        {core.RunCompleted, protocol.AgentResult{Data: good}, ""},
		"no data":         {core.RunCompleted, protocol.AgentResult{}, "检查结果的格式不对"},
		"text":            {core.RunCompleted, protocol.AgentResult{Data: "都挺好"}, "检查结果的格式不对"},
		"off the schema":  {core.RunCompleted, protocol.AgentResult{Data: good, SchemaError: ptr("x")}, "检查结果的格式不对"},
		"timed out":       {core.RunTimedOut, protocol.AgentResult{ErrorKind: ptr(protocol.AgentErrorKindTimeout)}, "检查超时"},
		"agent gave up":   {core.RunFailed, protocol.AgentResult{ErrorKind: ptr(protocol.AgentErrorKindAgentFailed)}, "检查没有完成"},
		"failed, no kind": {core.RunFailed, protocol.AgentResult{}, "检查没有完成"},
	} {
		if _, why := resultOf(core.AgentRun{Status: c.status}, c.res); why != c.why {
			t.Errorf("%s: %q, want %q", name, why, c.why)
		}
	}
	if !json.Valid(resultSchema) {
		t.Error("resultSchema is not JSON")
	}
}

// TestGrouped: the threads one node stopped are one problem in each project.
func TestGrouped(t *testing.T) {
	hits := []hit{{ProjectID: "p1", No: 1, Title: "甲", GroupID: "n1"}, {ProjectID: "p1", No: 2, Title: "乙", GroupID: "n1"}, {ProjectID: "p2", No: 1, Title: "丙", GroupID: "n1"}}
	got := grouped(hits, func(h hit, tasks any) problem { return problem{Key: h.GroupID, Detail: tasks} })
	if len(got) != 2 || got[0].ProjectID != "p1" || got[0].Key != "n1" || fmt.Sprint(got[0].Detail) != "#1「甲」、#2「乙」" || fmt.Sprint(got[1].Detail) != "#1「丙」" {
		t.Fatalf("grouped %+v", got)
	}
}

// TestWaitingProblems: what waits in one conversation is one problem, the oldest first, the first few
// named; the user's own words stay plain, the platform's among them are translatable.
func TestWaitingProblems(t *testing.T) {
	item := func(id, conv, title string, no *int) core.WaitingItem {
		return core.WaitingItem{ID: id, ConversationID: conv, ProjectID: "p1", Title: title, ThreadNo: no, ThreadTitle: "记账"}
	}
	plan := item("m", "c", "确认 3 个里程碑", nil)
	plan.TitleText = &msg.Text{Key: "确认 {n} 个里程碑", Params: map[string]string{"n": "3"}}
	items := []core.WaitingItem{plan, item("c1", "c", "用哪个库？", nil), item("t1", "t", "叫什么？", ptr(2))} // newest first
	for i := range 7 {
		items = append(items, item(fmt.Sprint("x", i), "x", fmt.Sprint("问", i), ptr(3)))
	}
	got := map[string]core.NewFinding{}
	for _, p := range waitingProblems(items) {
		got[p.Key] = p.finding()
	}
	one := got["waiting:t1"]
	if len(got) != 3 || one.Words.TitleText.String() != "任务 #2「记账」一直等你处理" || one.Detail != "叫什么？" || one.Words.DetailText != nil {
		t.Fatalf("one question %+v of %d", one, len(got))
	}
	if d := got["waiting:c1"].Words.DetailText; d == nil || d.String() != "用哪个库？；确认 3 个里程碑" || d.Nested["item"].Key != "确认 {n} 个里程碑" {
		t.Fatalf("the coordinator's %+v", d)
	}
	if d := got["waiting:x6"].Words.DetailText; d == nil || d.String() != "问6；问5；问4；问3；问2；…" {
		t.Fatalf("many %+v", d)
	}
}
