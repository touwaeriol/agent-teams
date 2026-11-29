package engine_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// TestThreadListIsTrimmed: the project's thread list (and the overview) cut a long brief and mark
// the thread truncated; the thread's own GET sends it in full.
func TestThreadListIsTrimmed(t *testing.T) {
	tm := startTeam(t)
	path := "/api/projects/" + tm.projectID
	brief := strings.Repeat("长", core.ListTextMax+50)
	var th core.ThreadView
	tm.b.must(201, "POST", path+"/threads", map[string]any{"title": "Long", "brief": brief}, &th)

	var list []core.ThreadView
	tm.b.must(200, "GET", path+"/threads", nil, &list)
	var ov struct{ Threads []core.ThreadView }
	tm.b.must(200, "GET", path+"/overview", nil, &ov)
	for name, vs := range map[string][]core.ThreadView{"list": list, "overview": ov.Threads} {
		v := threadIn(t, vs, th.ID)
		if !v.Truncated || utf8.RuneCountInString(v.Brief) != core.ListTextMax {
			t.Fatalf("%s: truncated %v, brief %d characters", name, v.Truncated, utf8.RuneCountInString(v.Brief))
		}
	}
	var one core.ThreadView
	tm.b.must(200, "GET", "/api/threads/"+th.ID, nil, &one)
	if one.Truncated || one.Brief != brief {
		t.Fatalf("thread GET: truncated %v, brief %d characters", one.Truncated, utf8.RuneCountInString(one.Brief))
	}
}

func threadIn(t *testing.T, vs []core.ThreadView, id string) core.ThreadView {
	t.Helper()
	for _, v := range vs {
		if v.ID == id {
			return v
		}
	}
	t.Fatalf("thread %s not listed", id)
	return core.ThreadView{}
}
