package status

import "testing"

func TestDecidePriority(t *testing.T) {
	cases := []struct {
		name string
		f    Facts
		want Decision
	}{
		{"idle", Facts{}, Decision{State: "idle"}},
		{"offline beats all", Facts{NodeOffline: true, Broken: true, RaisedHand: true, ToolCat: "edit"}, Decision{State: "offline"}},
		{"broken", Facts{Broken: true, RaisedHand: true}, Decision{State: "broken"}},
		{"raising hand over tool", Facts{RaisedHand: true, ToolCat: "shell"}, Decision{State: "raising_hand"}},
		{"queued", Facts{Queued: true, Turn: true}, Decision{State: "queued"}},
		{"queued for a slot with a note", Facts{Queued: true, QueueNote: "waiting for a slot"}, Decision{State: "queued"}},
		{"queued while the node is held", Facts{Queued: true, QueueNote: "node is held for maintenance"}, Decision{State: "queued", Substate: SubstateMaintenance}},
		{"queued while the node drains", Facts{Queued: true, QueueNote: "node is draining for an update"}, Decision{State: "queued", Substate: SubstateMaintenance}},
		{"typing", Facts{ToolCat: "edit", Turn: true}, Decision{State: "typing"}},
		{"reading", Facts{ToolCat: "read"}, Decision{State: "reading"}},
		{"web fetch reads", Facts{ToolCat: "web", Turn: true}, Decision{State: "reading"}},
		{"running test", Facts{ToolCat: "shell", ToolSub: "test"}, Decision{State: "running", Substate: "test"}},
		{"thinking", Facts{Turn: true}, Decision{State: "thinking"}},
		{"waking", Facts{Waking: true}, Decision{State: "thinking", Substate: "waking"}},
		{"turn beats waking", Facts{Waking: true, Turn: true}, Decision{State: "thinking"}},
		{"offline beats waking", Facts{Waking: true, NodeOffline: true}, Decision{State: "offline"}},
		{"platform tool = thinking", Facts{ToolCat: "platform", Turn: true}, Decision{State: "thinking"}},
	}
	for _, c := range cases {
		if got := Decide(c.f); got != c.want {
			t.Errorf("%s: got %+v want %+v", c.name, got, c.want)
		}
	}
}

func TestCategory(t *testing.T) {
	for tool, want := range map[string]string{"Edit": "edit", "Write": "edit", "fileChange": "edit", "Grep": "read",
		"Bash": "shell", "commandExecution": "shell", "mcp__platform__set_status": "platform", "WebSearch": ""} {
		if got := Category(tool); got != want {
			t.Errorf("%s: %q want %q", tool, got, want)
		}
	}
}

func TestDefaultBubble(t *testing.T) {
	if b, k := defaultBubble(Decision{State: "raising_hand"}, ""); b != "等你处理" || k != "ask" {
		t.Fatal(b, k)
	}
	long := "pytest -q tests/test_comms.py tests/test_tasks.py tests/test_more.py tests/test_even_more.py"
	if b, _ := defaultBubble(Decision{State: "running"}, long); len([]rune(b)) != 61 {
		t.Fatalf("not clipped: %q", b)
	}
}

func TestQueuedBubble(t *testing.T) {
	if b, _ := defaultBubble(Decision{State: "queued", Substate: SubstateMaintenance}, ""); b != "节点维护中，结束后就送达" {
		t.Fatal(b)
	}
	if b, _ := defaultBubble(Decision{State: "queued"}, ""); b != "排队等工位" {
		t.Fatal(b)
	}
}

func TestToolOf(t *testing.T) {
	for cause, want := range map[string]string{"tool_started:Bash": "Bash", "tool_started:mcp__platform__open_thread": "mcp__platform__open_thread",
		"tool_ended:Bash": "", "session.state:queued": "", "": ""} {
		if got := toolOf(cause); got != want {
			t.Errorf("%q: %q want %q", cause, got, want)
		}
	}
}
