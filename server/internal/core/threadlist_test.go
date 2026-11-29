package core

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestListed: long texts are cut to ListTextMax characters (runes, not bytes) with Truncated set,
// short ones and the full view stay as they are, and an ended thread's members lose their status.
func TestListed(t *testing.T) {
	long := strings.Repeat("讨", ListTextMax+5)
	st := &EmployeeStatusView{State: "working"}
	full := ThreadView{Status: "running", Brief: long, Summary: long, LeadLast: &LeadLast{Text: long},
		Dispatch: &ThreadDispatch{Source: &DispatchSource{Content: long}}, Members: []EmployeeBrief{{ID: "e1", Status: st}}}

	l := full.Listed()
	for name, s := range map[string]string{"brief": l.Brief, "summary": l.Summary, "lead_last": l.LeadLast.Text, "dispatch": l.Dispatch.Source.Content} {
		if utf8.RuneCountInString(s) != ListTextMax || !utf8.ValidString(s) {
			t.Fatalf("%s kept %d characters", name, utf8.RuneCountInString(s))
		}
	}
	if !l.Truncated || l.Members[0].Status != st {
		t.Fatalf("listed running thread: truncated %v status %v", l.Truncated, l.Members[0].Status)
	}
	if full.Brief != long || full.LeadLast.Text != long || full.Dispatch.Source.Content != long || full.Truncated {
		t.Fatal("Listed changed the full view")
	}

	short := ThreadView{Status: "done", Brief: "short", LeadLast: &LeadLast{Text: strings.Repeat("a", ListTextMax)},
		Members: []EmployeeBrief{{ID: "e1", Status: st}}}
	s := short.Listed()
	if s.Truncated || s.Brief != "short" || len(s.LeadLast.Text) != ListTextMax || s.Members[0].Status != nil {
		t.Fatalf("listed ended thread %+v", s)
	}
	if short.Members[0].Status != st {
		t.Fatal("Listed changed the full view's members")
	}
	if got := ListedViews([]ThreadView{full, short}); len(got) != 2 || !got[0].Truncated || got[1].Truncated {
		t.Fatalf("ListedViews %+v", got)
	}
}
