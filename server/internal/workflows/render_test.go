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
			"spawn a read-only subagent (read_only=true)", "check it yourself only when the step does not ask for an independent review", "Independent subproblems of one thread may each follow a flow",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s: rendering lacks %q", name, want)
			}
		}
	}
}

// TestRenderDelivery: the last step says how a thread by the flow is delivered and who merges.
func TestRenderDelivery(t *testing.T) {
	d := devTestReview()
	Normalize(&d)
	for delivery, want := range map[string]string{
		"pr":     "pr: A person merges",
		"auto":   "auto: You, the lead, merge: call merge_pr",
		"manual": "manual: The user accepts the PR on the page; only then the platform merges it",
		"report": "report: Your final report (finish) is the result, no PR is needed",
	} {
		text := Render(Flow{Name: d.Name, Steps: d.Steps, Edges: d.Edges, Delivery: delivery}, nil)
		if !strings.Contains(text, "you can neither change nor skip it)\n   "+want) {
			t.Errorf("%s: %q", delivery, text[strings.LastIndex(text, "\n6. "):])
		}
		if strings.Contains(text, "project is set up") {
			t.Errorf("%s: still speaks of the project's setting", delivery)
		}
	}
}

// TestRenderNoDelivery: a flow without a delivery step ends with finish, and says nothing of who merges or of checks.
func TestRenderNoDelivery(t *testing.T) {
	d := devTestReview()
	Normalize(&d)
	text := Render(Flow{Name: d.Name, Steps: d.Steps, Edges: d.Edges, Delivery: "report", CI: "off", NoDelivery: true}, nil)
	last := text[strings.LastIndex(text, "\n6. "):]
	if !strings.HasPrefix(last, "\n6. No delivery step: when the work is done, end the thread with finish") || strings.Contains(last, "set by the user") {
		t.Fatalf("%q", last)
	}
}

// TestRenderCI: the last step also says what the lead does about GitHub CI, and the guide what holds without a flow.
func TestRenderCI(t *testing.T) {
	d := devTestReview()
	Normalize(&d)
	for ci, want := range map[string]string{
		"checks":     "Before you merge or wrap up, see the PR's GitHub checks pass yourself",
		"background": "Do not wait for GitHub CI",
		"off":        "Neither look at GitHub CI",
	} {
		text := Render(Flow{Name: d.Name, Steps: d.Steps, Edges: d.Edges, Delivery: "pr", CI: ci}, nil)
		if !strings.Contains(text, "\n   GitHub CI "+ci+": "+want) || !strings.Contains(text, "nothing is asked of you about GitHub CI (off)") {
			t.Errorf("%s: %q", ci, text[strings.LastIndex(text, "\n6. "):])
		}
	}
}
