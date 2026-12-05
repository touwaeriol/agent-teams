package workflows

import (
	"strings"
	"testing"
)

// TestRenderParallelGuide (#119): every rendering (one flow or several) tells the lead to run the
// steps as subagents, parallel ones in the same turn, that "then" is an order rather than a
// dependency, that the platform does not review (a read-only subagent does when needed), lead and
// decision steps are its own, and independent subproblems run their own flows at the same time.
func TestRenderParallelGuide(t *testing.T) {
	d := devTestReview()
	Normalize(&d)
	w := Flow{Name: d.Name, Steps: d.Steps, Edges: d.Edges}
	for name, text := range map[string]string{"one": Render(w, nil), "several": RenderAll([]Flow{w, w}, nil)} {
		if strings.Contains(text, "assign_task") || strings.Contains(text, "review gate") {
			t.Fatalf("%s: rendering still speaks of tasks or the review gate", name)
		}
		for _, want := range []string{
			"yours to do", "Spawn a subagent (spawn_agent) for each work step", "spawn them in the same turn",
			`A "then" arrow is an order, not always a dependency`, "The platform does not review the work",
			"spawn a read-only subagent (read_only=true)", "Independent subproblems of one thread may each follow a flow",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s: rendering lacks %q", name, want)
			}
		}
	}
}
