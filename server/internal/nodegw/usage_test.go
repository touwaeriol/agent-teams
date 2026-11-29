package nodegw

import (
	"strings"
	"testing"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/platform"
)

func TestUsageFresh(t *testing.T) {
	at := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	u := &platform.NodeUsage{Claude: &platform.RuntimeUsage{ReceivedAt: at.Add(-10 * time.Minute)},
		Codex: &platform.RuntimeUsage{ReceivedAt: at}}
	if !usageFresh(u, at.Add(59*time.Second)) {
		t.Fatal("59 s should hit the cache")
	}
	if usageFresh(u, at.Add(61*time.Second)) {
		t.Fatal("61 s should ask the node again")
	}
	if usageFresh(nil, at) || usageFresh(&platform.NodeUsage{}, at) {
		t.Fatal("no report is never fresh")
	}
}

func TestSanitizeUsageLabel(t *testing.T) {
	long := strings.Repeat("模", 50)
	short := " Fable "
	b := &protocol.NodeUsage{Runtimes: protocol.NodeUsageRuntimes{Claude: &protocol.RuntimeUsage{Auth: "subscription", Status: "ok",
		Windows: []protocol.UsageWindow{{Key: "weekly_model", Label: &long, UsedPercent: 5}, {Key: "weekly_model", Label: &short}, {Key: "weekly"}}}}}
	w := sanitizeUsage(b, time.Now()).Claude.Windows
	if got := []rune(w[0].Label); len(got) != 40 || w[0].Key != "weekly_model" {
		t.Fatalf("label %q (%d chars)", w[0].Label, len(got))
	}
	if w[1].Label != "Fable" || w[2].Label != "" {
		t.Fatalf("labels %+v", w)
	}
}

func TestSanitizeUsageAccount(t *testing.T) {
	s := func(v string) *string { return &v }
	long := strings.Repeat("a", 400) + "@example.com"
	b := &protocol.NodeUsage{Runtimes: protocol.NodeUsageRuntimes{
		Claude: &protocol.RuntimeUsage{Auth: "subscription", Status: "ok", Plan: s("max"), PlanTier: s(" max_20x\n"), Email: s(" me@example.com ")},
		Codex:  &protocol.RuntimeUsage{Auth: "chatgpt", Status: "ok", Email: s(long)},
	}}
	u := sanitizeUsage(b, time.Now())
	if c := u.Claude; c.Email != "me@example.com" || c.PlanTier != "max_20x" || c.Plan != "max" {
		t.Fatalf("claude %+v", c)
	}
	if e := u.Codex.Email; len(e) > maxUsageEmail {
		t.Fatalf("codex email %d bytes", len(e))
	}
	for _, r := range []*protocol.RuntimeUsage{
		{Auth: "api_key", Status: "unsupported", PlanTier: s("max_5x"), Email: s("me@example.com")},
		{Auth: "none", Status: "unsupported", Email: s("me@example.com")},
		{Auth: "subscription", Status: "ok", Email: s("no-at-sign")},
		{Auth: "subscription", Status: "ok", Email: s("a b@example.com")},
	} {
		got := sanitizeUsage(&protocol.NodeUsage{Runtimes: protocol.NodeUsageRuntimes{Claude: r}}, time.Now()).Claude
		if got.Email != "" || (r.Auth != "subscription" && got.PlanTier != "") {
			t.Fatalf("%s %+v kept %+v", r.Auth, ptrValue(r.Email), got)
		}
	}
}

// TestSanitizeUsageAntigravity: agy's group windows are kept like Claude's, and its report alone keeps the cache fresh.
func TestSanitizeUsageAntigravity(t *testing.T) {
	label, minutes := "Claude/GPT", 10080
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	b := &protocol.NodeUsage{Runtimes: protocol.NodeUsageRuntimes{Antigravity: &protocol.RuntimeUsage{Auth: "subscription", Status: "ok",
		Windows: []protocol.UsageWindow{{Key: "weekly_model", Label: &label, UsedPercent: 97.5, WindowMinutes: &minutes}}}}}
	u := sanitizeUsage(b, at)
	if u.Antigravity == nil || len(u.Antigravity.Windows) != 1 || u.Antigravity.Windows[0].Label != "Claude/GPT" || u.Antigravity.Windows[0].UsedPercent != 97.5 {
		t.Fatalf("antigravity %+v", u.Antigravity)
	}
	if u.Claude != nil || u.Codex != nil || !usageFresh(u, at.Add(time.Second)) {
		t.Fatalf("usage %+v", u)
	}
}
