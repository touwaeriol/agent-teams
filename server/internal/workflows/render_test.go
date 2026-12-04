package workflows

import (
	"strings"
	"testing"
)

// TestRenderParallelGuide: every rendering (one flow or several) tells the lead that review steps
// only reviewing earlier code belong to the review gate while audits, tests and verifications stay
// tasks, lead and decision steps are not tasks, "then" is an order rather than a dependency, and
// independent subproblems run their own flows at the same time.
func TestRenderParallelGuide(t *testing.T) {
	d := devTestReview()
	Normalize(&d)
	w := Flow{Name: d.Name, Steps: d.Steps, Edges: d.Edges}
	for name, text := range map[string]string{"one": Render(w, nil), "several": RenderAll([]Flow{w, w}, nil)} {
		for _, want := range []string{
			"yours to do, not tasks", `A "then" arrow is an order, not a dependency`,
			"only when the next step needs the previous one's output", "express real dependencies with depends_on",
			"only reviews the code of the work steps before it is covered by the platform's review gate when the project has one",
			"A review step that is work of its own (an audit, a test, a verification, checks on the merged result) is still a task",
			"a rejection by the review gate already sends the task back", "Independent subproblems of one thread may each follow a flow",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s: rendering lacks %q", name, want)
			}
		}
	}
}
