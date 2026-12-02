package runtimes

import "testing"

func TestRegistry(t *testing.T) {
	if Default().ID != Claude || Of("").ID != Claude || Of("nope").ID != Claude {
		t.Fatal("unknown and empty ids fall back to Claude")
	}
	if !Valid(Codex) || Valid("") || Valid("gemini") {
		t.Fatal("Valid")
	}
	if FromYAMLType("codex") != Codex || FromYAMLType("claude_code") != Claude || FromYAMLType("") != Claude || FromYAMLType("claude") != Claude {
		t.Fatal("FromYAMLType")
	}
	if c := Of(Codex); c.SlashCommands || c.CanLead || c.CanCoordinate || !c.NeedsIsolation || c.DefaultModel != "" {
		t.Fatalf("codex capabilities: %+v", c)
	}
	if c := Of(Claude); !c.SlashCommands || !c.CanLead || !c.CanCoordinate || c.NeedsIsolation || !c.LiveModeSwitch || !c.ModeSwitchNow {
		t.Fatalf("claude capabilities: %+v", c)
	}
	if RunsOn(Codex, false, "sandbox") || !RunsOn(Codex, false, "agent_user") || !RunsOn(Codex, true, "") || !RunsOn(Claude, false, "none") {
		t.Fatal("RunsOn")
	}
	if len(IDs()) != len(All()) || IDs()[0] != Claude {
		t.Fatal("IDs")
	}
}

func TestAntigravity(t *testing.T) {
	a, ok := Get(Antigravity)
	if !ok || !Valid("antigravity") || a.Title != "Antigravity" || a.YAMLType != "antigravity" || a.TeamType != "antigravity" {
		t.Fatalf("antigravity entry: %+v", a)
	}
	if a.DefaultModel != "" || a.SlashCommands || !a.LiveModeSwitch || a.ModeSwitchNow || !a.NeedsIsolation || !a.CanLead || a.CanCoordinate || !a.NeedsHelloReady {
		t.Fatalf("antigravity capabilities: %+v", a)
	}
	if FromYAMLType("antigravity") != Antigravity {
		t.Fatal("FromYAMLType(antigravity)")
	}
	if RunsOn(Antigravity, false, "sandbox") || !RunsOn(Antigravity, false, "agent_user") || !RunsOn(Antigravity, true, "") {
		t.Fatal("RunsOn(antigravity)")
	}
	if got := Titles(func(r Runtime) bool { return r.CanLead }); got != "Claude Code、Antigravity" {
		t.Fatalf("lead titles = %q", got)
	}
	if got := Titles(func(r Runtime) bool { return r.CanCoordinate }); got != "Claude Code" {
		t.Fatalf("coordinator titles = %q", got)
	}
	if Of(Claude).NeedsHelloReady || Of(Codex).NeedsHelloReady {
		t.Fatal("only antigravity needs a ready hello")
	}
}

// TestRuns: a model id of another runtime's family is refused; anything else is accepted (#93).
func TestRuns(t *testing.T) {
	cases := []struct {
		rt, model string
		want      bool
	}{
		{Claude, "claude-opus-5-5", true}, {Claude, "opus", true}, {Claude, "sonnet[1m]", true},
		{Claude, "gpt-5.5", false}, {Claude, "o3", false}, {Claude, "Gemini-3-pro", false},
		{Codex, "gpt-5.5", true}, {Codex, "o4-mini", true}, {Codex, "claude-opus-5-5", false}, {Codex, "sonnet", false},
		{Antigravity, "gemini-3-pro", true}, {Antigravity, "claude-sonnet-5-5", true},
	}
	for _, c := range cases {
		if got := Of(c.rt).Runs(c.model); got != c.want {
			t.Errorf("%s runs %s: %v, want %v", c.rt, c.model, got, c.want)
		}
	}
}
