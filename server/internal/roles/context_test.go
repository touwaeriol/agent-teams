package roles

import (
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestContextDefaults: no role gets a threshold of its own (null inherits the user's default); a
// new writing member gets the default focus, a saved one keeps what it has.
func TestContextDefaults(t *testing.T) {
	list := []store.Role{
		{Tier: Coordinator, Role: "coordinator"}, {Tier: Lead, Role: "lead"},
		{Tier: Member, Role: "dev"}, {Tier: Member, Role: "review", ReadOnly: ptr(true)},
		{ID: "ro_1", Tier: Member, Role: "old"}, {Tier: Member, Role: "set", CompactAtTokens: ptr(300000)},
	}
	Normalize(list, looks)
	for i, want := range []string{"", "", DevFocus, "", "", ""} {
		if list[i].CompactFocus != want {
			t.Errorf("%s focus %q", list[i].Role, list[i].CompactFocus)
		}
		if set := list[i].CompactAtTokens != nil; set != (i == 5) {
			t.Errorf("%s threshold %v", list[i].Role, list[i].CompactAtTokens)
		}
	}
}

// TestContextValidation: a threshold is null or 100000–10000000 tokens, the focus ≤ 2000
// characters; the user's default follows the same bounds.
func TestContextValidation(t *testing.T) {
	cases := []struct {
		name string
		at   *int
		bad  bool
	}{
		{"null", nil, false}, {"min", ptr(MinCompactAt), false}, {"max", ptr(MaxCompactAt), false},
		{"below", ptr(MinCompactAt - 1), true}, {"above", ptr(MaxCompactAt + 1), true}, {"zero", ptr(0), true},
	}
	for _, c := range cases {
		list := append(Defaults(looks), store.Role{ID: "x", Tier: Member, Role: "qa", Runtime: Claude, CompactAtTokens: c.at})
		Normalize(list, looks)
		p := Validate(list, Context{Nodes: nodes(), Looks: looks})
		if got := len(p) == 1 && p[0].Path == "roles[3].compact_at_tokens"; got != c.bad || (!c.bad && len(p) > 0) {
			t.Errorf("role %s: %v", c.name, p)
		}
		d := ValidateDefaults(store.RoleDefaults{CompactAtTokens: c.at})
		if got := len(d) == 1 && d[0].Path == "defaults.compact_at_tokens"; got != c.bad || (!c.bad && len(d) > 0) {
			t.Errorf("defaults %s: %v", c.name, d)
		}
	}
	list := append(Defaults(looks), store.Role{ID: "x", Tier: Member, Role: "qa", Runtime: Claude, CompactFocus: strings.Repeat("字", MaxFocus+1)})
	Normalize(list, looks)
	if p := Validate(list, Context{Nodes: nodes(), Looks: looks}); len(p) != 1 || p[0].Path != "roles[3].compact_focus" {
		t.Fatalf("long focus: %v", p)
	}
}

// TestContextYAML: the context: block and the defaults: block round-trip; a role without settings
// writes no block; the retired keys of older exports are read and ignored.
func TestContextYAML(t *testing.T) {
	list := Defaults(looks)
	list[2].CompactAtTokens = ptr(600000)
	text, err := ToYAML(list, store.RoleDefaults{CompactAtTokens: ptr(400000)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"defaults:\n  compact_at_tokens: 400000", "compact_at_tokens: 600000"} {
		if !strings.Contains(text, want) {
			t.Fatalf("yaml lacks %q:\n%s", want, text)
		}
	}
	p, err := FromYAML(text, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Defaults == nil || *p.Defaults.CompactAtTokens != 400000 || *p.Roles[2].CompactAtTokens != 600000 || p.Roles[1].CompactAtTokens != nil {
		t.Fatalf("round trip %+v %+v", p.Defaults, p.Roles)
	}
	p, err = FromYAML("lead:\n  context:\n    limit: 600000\n    compact_in_task_pct: 90\n    compact_between_pct: 60\n    clear_after_tasks: 8\n    focus: keep\nmembers: []\n", nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Defaults != nil || p.Roles[0].CompactAtTokens != nil || p.Roles[0].CompactFocus != "keep" {
		t.Fatalf("older export: %+v %+v", p.Defaults, p.Roles[0])
	}
	if text, _ := ToYAML(p.Roles, store.RoleDefaults{}, nil); strings.Contains(text, "limit") || strings.Contains(text, "defaults") {
		t.Fatalf("retired keys written back:\n%s", text)
	}
}
