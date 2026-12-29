package delivery

import "testing"

func TestGlobAndCoverage(t *testing.T) {
	cases := map[[2]string]bool{
		{"thread/**", "thread/12/dev-1"}: true, {"thread/*", "thread/12/dev-1"}: false, {"thread/*", "thread/12-x"}: true,
		{"mq/**", "mq/12/mq_a"}: true, {"main", "main"}: true, {"**", "anything/at/all"}: true, {"release/*", "main"}: false,
	}
	for in, want := range cases {
		if got := globMatch(in[0], in[1]); got != want {
			t.Errorf("glob %q %q = %v", in[0], in[1], got)
		}
	}
	w := parseWorkflow("ci.yml", "on:\n  push:\n    branches: [main, 'thread/**']\n  pull_request: {}\njobs: {}\n")
	if !covers(w, "thread/12-x", "thread/12/dev-1") || covers(w, "mq/1/x") {
		t.Fatalf("coverage %+v", w)
	}
	all := parseWorkflow("all.yml", "on: [push]\n")
	if !covers(all, "mq/1/x") {
		t.Fatalf("push without filters covers every branch: %+v", all)
	}
}

func TestAddPushBranches(t *testing.T) {
	out, ok := addPushBranches("name: ci\non:\n  push:\n    branches:\n      - main\njobs:\n  t: {runs-on: ubuntu-latest}\n")
	if !ok || !covers(parseWorkflow("x", out), "thread/1-a", "thread/1/dev-1", "mq/1/x") {
		t.Fatalf("not extended:\n%s", out)
	}
	if _, ok := addPushBranches("on: [push]\n"); ok {
		t.Fatal("a workflow without a branch filter needs no change")
	}
}
