package workflows

import (
	"strings"
	"testing"
)

// TestRenderParallelGuide: every rendering (one flow or several) tells the lead that review steps
// belong to the platform's review gate, lead and decision steps are not tasks, "then" is an order
// rather than a dependency, and independent subproblems run their own flows at the same time.
func TestRenderParallelGuide(t *testing.T) {
	d := devTestReview()
	Normalize(&d)
	w := Flow{Name: d.Name, Steps: d.Steps, Edges: d.Edges}
	for name, text := range map[string]string{"one": Render(w, nil), "several": RenderAll([]Flow{w, w}, nil)} {
		for _, want := range []string{
			"yours to do, not tasks", `A "then" arrow is an order, not a dependency`,
			"only when the next step needs the previous one's output", "platform's review gate",
			"do not create a separate review task", "Independent subproblems of one thread may each follow a flow",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s: rendering lacks %q", name, want)
			}
		}
	}
}
