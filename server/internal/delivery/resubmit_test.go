package delivery

import (
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// TestOpenWhy: no reminder claims that the checks passed; each says what the workflow asks about them.
func TestOpenWhy(t *testing.T) {
	for ci, want := range map[string]string{core.CIModeChecks: "先自己确认 PR 的检查全部通过", core.CIModeBackground: "收尾前看一眼", core.CIModeOff: "不要求看"} {
		th := core.Thread{PRNumber: new(int), PRState: "open", Flows: []core.ThreadFlow{{Name: "f", Delivery: "auto", CI: ci}}}
		for _, got := range []string{nudgeText(th, true), nudgeText(th, false)} {
			if !strings.Contains(got, want) || strings.Contains(got, "检查已通过") {
				t.Errorf("%s: %q", ci, got)
			}
		}
	}
}
