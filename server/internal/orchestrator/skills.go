package orchestrator

import (
	"context"
	"slices"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/skills"
)

// skillTool is the Agent SDK tool that loads a skill's instructions.
const skillTool = "Skill"

// addSkills puts the role's skills into session.open (architecture.md §6.5): a daemon with
// agent_spec gets the bundles for every runtime and loads them natively (Claude's Skill tool is
// its own to add). Legacy blocks: Claude gets the bundles (a local plugin) plus the Skill tool;
// Codex and Antigravity get the skill text appended to their instructions.
func (o *Orchestrator) addSkills(ctx context.Context, q core.DB, userID string, e core.Employee, open *protocol.SessionOpen) error {
	names := sessionSkills(e.Spec.Skills, open)
	if len(names) == 0 {
		return nil
	}
	bundles, err := skills.Bundles(ctx, q, userID, names)
	if err != nil || len(bundles) == 0 {
		return err
	}
	applySkills(open, bundles)
	return nil
}

// sessionSkills leaves out what the session cannot use: the browser skill without a browser.
func sessionSkills(names []string, open *protocol.SessionOpen) []string {
	if open.Browser != nil {
		return names
	}
	return slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == skills.Browser })
}

func applySkills(open *protocol.SessionOpen, bundles []protocol.SkillBundle) {
	if open.Agent != nil {
		open.Skills = bundles // every runtime loads them natively; the legacy block below is dropped
	}
	if field := textInstructions(open); field != nil {
		appendInstructions(field, skills.Instructions(bundles))
		return
	}
	if open.Claude == nil {
		return
	}
	open.Skills = bundles
	open.Claude.Tools = mergeLists(open.Claude.Tools, []string{skillTool})
	open.Claude.AllowedTools = mergeLists(open.Claude.AllowedTools, []string{skillTool})
}
