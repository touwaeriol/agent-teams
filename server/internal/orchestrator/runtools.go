package orchestrator

import "github.com/touwaeriol/agent-teams/server/internal/core"

// RunTools are the platform tools a sub-agent run's session has (docs/v2/subagents.md §3.3): it
// hands in with report_result and talks to the lead; it has no task, team or mail tools.
// platformTools filters a run's list by it and toolsvc refuses the rest.
var RunTools = []string{"report_result", "report_progress", "push_branch", "ask_lead", "ask_user", "publish_file",
	"publish_deliverable", "read_deliverable", "list_deliverables", "read_attachment", "memory_list", "memory_read",
	"schedule_create", "schedule_list", "schedule_update", "schedule_cancel", "server_git_access",
	"request_browser_help", "use_browser"}

// observerTools are the observer's: it reads and hands in, nothing else.
var observerTools = []string{"report_result", "memory_list", "memory_read", "list_deliverables"}

// RunToolsOf are the platform tools of e, a run's subject.
func RunToolsOf(e core.Employee) []string {
	if e.Observer() {
		return observerTools
	}
	return RunTools
}
