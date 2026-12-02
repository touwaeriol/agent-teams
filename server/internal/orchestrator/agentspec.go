package orchestrator

import (
	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
)

// FeatureAgentSpec is the hello feature of daemons that take session.open's runtime-neutral
// agent (AgentSpec) and translate it into their runtime's native configuration (#96). They get
// no claude / codex / antigravity block and no skill text in the instructions.
const FeatureAgentSpec = "agent_spec"

// buildAgentSpec is the runtime-neutral definition of an employee's session: the same decisions the
// legacy per-runtime blocks make (claudeOptions, codexOptions, antigravityOptions), stated once.
// What the daemon derives itself is listed on protocol.AgentSpec.
func buildAgentSpec(in sessionInput) protocol.AgentSpec {
	e := in.emp
	b := e.Spec.BuiltinTools.Normalized()
	a := protocol.AgentSpec{Instructions: in.system, Model: core.Model(e, in.project), Profile: profileOf(e),
		Permission: protocol.AgentSpecPermissionAsk, Mode: agentMode(in), MaxTurns: e.Spec.MaxTurns,
		BuiltinTools:    protocol.BuiltinTools{Mode: protocol.BuiltinToolsMode(b.Mode), Tools: b.Tools},
		AllowedTools:    mergeLists(e.Spec.AllowedTools, in.rules),
		DisallowedTools: mergeLists(e.Spec.DisallowedTools)}
	if Bypass(e) {
		a.Permission = protocol.AgentSpecPermissionBypass
	}
	if eff := agentEffort(in); eff != "" {
		a.Effort = &eff
	}
	if e.Spec.Solo && in.controls && a.Profile == protocol.AgentSpecProfileWriter {
		a.Solo = ptr(true)
	}
	profileSpec[a.Profile](&a, in)
	return a
}

// profileSpec adds what only one profile carries.
var profileSpec = map[protocol.AgentSpecProfile]func(*protocol.AgentSpec, sessionInput){
	protocol.AgentSpecProfileCoordinator: func(a *protocol.AgentSpec, in sessionInput) {
		a.DenyNonPlatformTools = ptr(true)
		writableSpec(a, in)
	},
	protocol.AgentSpecProfileReadOnly: func(a *protocol.AgentSpec, in sessionInput) {
		a.BashPolicy = &protocol.BashPolicy{Mode: "argv", Allow: readOnlyBashAllow, DenyFlags: readOnlyDenyFlags, DenyMetachar: ptr(true)}
		a.Sandbox = &protocol.SandboxPolicy{Enabled: in.node.Isolation != "none", WritePaths: []string{}}
		a.ProtectedRefs = in.protRefs
	},
	protocol.AgentSpecProfileWriter: func(a *protocol.AgentSpec, in sessionInput) {
		a.ProtectedRefs = in.protRefs
		if in.node.Isolation == "sandbox" {
			a.Sandbox = &protocol.SandboxPolicy{Enabled: true, WritePaths: []string{"."},
				ExtraWritePaths: sharedGitDirs(in.emp.ProjectID, in.repos)}
		}
		writableSpec(a, in)
	},
}

// writableSpec: the shared clones' .git directories a session that may write commits into, with
// network access (Codex workspace-write).
func writableSpec(a *protocol.AgentSpec, in sessionInput) {
	a.WritableRoots = sharedGitDirs(in.emp.ProjectID, in.repos)
	a.Network = ptr(true)
}

func profileOf(e core.Employee) protocol.AgentSpecProfile {
	switch {
	case e.Tier == "coordinator":
		return protocol.AgentSpecProfileCoordinator
	case readOnly(e):
		return protocol.AgentSpecProfileReadOnly
	}
	return protocol.AgentSpecProfileWriter
}

// agentMode is the platform mode a writer opens in: the one picked in a session (daemons with
// session controls), else bypassPermissions for bypass roles and default for ask roles.
func agentMode(in sessionInput) protocol.AgentSpecMode {
	e := in.emp
	switch {
	case profileOf(e) != protocol.AgentSpecProfileWriter:
		return protocol.AgentSpecModeDefault
	case e.Spec.Solo && in.controls:
		return protocol.AgentSpecMode(soloMode(e))
	}
	return protocol.AgentSpecMode(legacyMode(e))
}

// agentEffort is the effort the session runs with: Claude's and Antigravity's (RoleEffort) is
// the session's pick, else the project's or the role's, whatever the profile; Codex only takes an
// effort picked in a session's controls, by a writer (codexOptions applies soloCodex only to
// sessions that are not read-only).
func agentEffort(in sessionInput) string {
	e := in.emp
	sessionPick := e.Spec.Solo && in.controls && profileOf(e) == protocol.AgentSpecProfileWriter
	if !runtimes.Of(e.Runtime).RoleEffort && !sessionPick {
		return ""
	}
	return soloEffort(e, in.project)
}

// agentOpen switches a session.open built for a daemon with agent_spec over to the AgentSpec:
// the legacy block (already used to record the session's mode) is dropped.
func agentOpen(open *protocol.SessionOpen) {
	if open.Agent == nil {
		return
	}
	open.Claude, open.Codex, open.Antigravity = nil, nil, nil
}

func ptr[T any](v T) *T { return &v }

// agentMemoryFiles is allowMemoryFiles for the AgentSpec: the daemon adds the file tools.
func agentMemoryFiles(e core.Employee, a *protocol.AgentSpec) {
	if a == nil || (e.Tier != "coordinator" && !readOnly(e)) {
		return
	}
	a.MemoryFiles = ptr(true)
}
