package orchestrator

// RunTools are the platform tools a sub-agent run's session has (docs/v2/subagents.md §3.3): it
// hands in with report_result and talks to the lead; it has no task, team or mail tools.
// platformTools filters a run's list by it and toolsvc refuses the rest.
var RunTools = []string{"report_result", "report_progress", "push_branch", "ask_lead", "ask_user", "publish_file",
	"publish_deliverable", "read_deliverable", "list_deliverables", "read_attachment", "memory_list", "memory_read",
	"schedule_create", "schedule_list", "schedule_update", "schedule_cancel", "server_git_access"}
