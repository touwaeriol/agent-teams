package timers

import (
	"strings"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// TestScheduledEvent: a run is stored as a schedule event (the user's, or the coordinator's for a
// lead) or a wake event (an agent's own), linking the schedule, late when 2 minutes late; the text
// the target gets is unchanged.
func TestScheduledEvent(t *testing.T) {
	planned := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		s    Schedule
		late time.Duration
		want string // type
		head string // ScheduledText head
	}{
		{Schedule{ID: "sc_1", Name: "日报", CreatedBy: ByUser, Target: TargetCoordinator}, 0, core.EventSchedule, "【定时任务：日报】\n"},
		{Schedule{ID: "sc_2", Name: "同步", CreatedBy: ByCoordinator, Target: TargetLead}, 0, core.EventSchedule, "【定时任务：同步】（统筹设置的定时任务）"},
		{Schedule{ID: "sc_3", Name: "查 CI", CreatedBy: ByCoordinator, Target: TargetCoordinator}, 0, core.EventWake, "【定时唤醒：查 CI】"},
		{Schedule{ID: "sc_4", Name: "等部署", CreatedBy: ByLead, Target: TargetLead}, 6 * time.Minute, core.EventWake, "【定时唤醒：等部署】"},
	}
	for _, c := range cases {
		now := planned.Add(c.late)
		ev := ScheduledEvent(c.s, now, planned, true)
		if ev.Type != c.want || ev.Title != c.s.Name || ev.Ref == nil || ev.Ref.ScheduleID != c.s.ID {
			t.Errorf("%s: %+v", c.s.ID, ev)
		}
		if late := ev.Status == "late"; late != (c.late > 0) {
			t.Errorf("%s: status %q", c.s.ID, ev.Status)
		}
		if text := ScheduledText(c.s, now, planned, true); !strings.HasPrefix(text, c.head) {
			t.Errorf("%s: text %q", c.s.ID, text)
		}
	}
	if ev := ScheduledEvent(cases[3].s, planned.Add(time.Hour), planned, false); ev.Status != "" {
		t.Errorf("a run now is never late: %+v", ev)
	}
}
