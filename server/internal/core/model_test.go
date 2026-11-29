package core

import (
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Every registered runtime has its project thread model override (and nothing else does).
func TestThreadModelsCoverRegistry(t *testing.T) {
	for _, id := range runtimes.IDs() {
		if threadModels[id] == nil {
			t.Errorf("threadModels has no entry for %s", id)
		}
	}
	if len(threadModels) != len(runtimes.IDs()) {
		t.Error("an entry names a runtime the registry does not have")
	}
}

// An unknown runtime takes the default runtime's project override instead of panicking.
func TestProjectModelUnknownRuntime(t *testing.T) {
	e := Employee{Tier: "member", Runtime: "gemini"}
	if got := projectModel(e, store.Project{ThreadModel: "m", ThreadCodexModel: "c"}); got != "m" {
		t.Fatalf("projectModel(unknown) = %q", got)
	}
}
