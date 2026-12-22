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
	if c := Of(Codex); c.SlashCommands || !c.NeedsIsolation || c.DefaultModel != "" {
		t.Fatalf("codex capabilities: %+v", c)
	}
	if c := Of(Claude); c.DefaultModel != "claude-opus-5-6" {
		t.Fatalf("claude built-in model (CLAUDE.md): %q", c.DefaultModel)
	}
	if c := Of(Claude); !c.SlashCommands || c.NeedsIsolation || !c.LiveModeSwitch || !c.ModeSwitchNow {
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
	if a.DefaultModel != "" || a.SlashCommands || !a.LiveModeSwitch || a.ModeSwitchNow || !a.NeedsIsolation || !a.NeedsHelloReady {
		t.Fatalf("antigravity capabilities: %+v", a)
	}
	if FromYAMLType("antigravity") != Antigravity {
		t.Fatal("FromYAMLType(antigravity)")
	}
	if RunsOn(Antigravity, false, "sandbox") || !RunsOn(Antigravity, false, "agent_user") || !RunsOn(Antigravity, true, "") {
		t.Fatal("RunsOn(antigravity)")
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

// TestRoleEfforts (#151): Claude takes every level, Antigravity its own menu, Codex no role effort.
func TestRoleEfforts(t *testing.T) {
	cases := []struct {
		rt, effort string
		want       bool
	}{
		{Claude, "max", true}, {Claude, "", true}, {Antigravity, "xhigh", true}, {Antigravity, "max", false},
		{Codex, "high", false}, {Codex, "", true}, {Claude, "huge", false},
	}
	for _, c := range cases {
		if got := Of(c.rt).TakesEffort(c.effort); got != c.want {
			t.Errorf("%s takes %q: %v, want %v", c.rt, c.effort, got, c.want)
		}
	}
}
