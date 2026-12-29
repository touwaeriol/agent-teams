package delivery

import (
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// TestReviewWait: only a thread that waits for GitHub CI is told to wait for its checks, whoever merges.
func TestReviewWait(t *testing.T) {
	for _, delivery := range []string{core.DeliverPR, core.DeliverAuto, core.DeliverManual} {
		for ci, want := range map[string]string{core.CIModeChecks: "once the", core.CIModeBackground: "GitHub CI", core.CIModeOff: "GitHub CI"} {
			th := core.Thread{PRState: "open", Flows: []core.ThreadFlow{{Name: "f", Delivery: delivery, CI: ci}}}
			got := ReviewWait(th)
			if !strings.Contains(got, want) || strings.Contains(got, "checks pass") != (ci == core.CIModeChecks && delivery == core.DeliverManual) ||
				strings.Contains(got, "checks all pass") != (ci == core.CIModeChecks && delivery != core.DeliverManual) {
				t.Errorf("%s/%s: %q", delivery, ci, got)
			}
			if why := readyWhy(core.Thread{PRNumber: new(int), PRState: "open", Flows: th.Flows}); strings.Contains(why, "检查已通过") != (ci == core.CIModeChecks) {
				t.Errorf("%s: %q", ci, why)
			}
		}
	}
}
