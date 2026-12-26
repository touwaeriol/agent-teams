// 新建项目 (pure): the form, its draft in the browser and what is sent.
import type { components } from "@/api/schema";
import type { ProjectView } from "@/api/views";
import { reposPayload, type RepoRef } from "@/components/app/repo/repo";
import { $t } from "@/i18n";
import { AUTO_PICK, type AgentPick } from "./agentPick";
import type { MergePolicy } from "./delivery";

export interface NewProjectForm {
  goal: string;
  name: string;
  repos: RepoRef[];
  context: string;
  merge_policy: MergePolicy;
  work_mode: ProjectView["work_mode"];
  coordinator_pick: AgentPick;
  lead_pick: AgentPick;
}

export const emptyForm = (): NewProjectForm => ({
  goal: "",
  name: "",
  repos: [],
  context: "",
  merge_policy: "pr",
  work_mode: "worktree",
  coordinator_pick: { ...AUTO_PICK },
  lead_pick: { ...AUTO_PICK },
});

/** Worth keeping: something the user wrote or added (the picks alone fill themselves in). */
export const hasContent = (f: NewProjectForm): boolean => Boolean(f.goal.trim() || f.name.trim() || f.context.trim() || f.repos.length);

/** The draft's text ('' = nothing to keep). */
export const draftText = (f: NewProjectForm): string => (hasContent(f) ? JSON.stringify(f) : "");

/** The form a draft left behind; null when there is none or it cannot be read. */
export function formOf(text: string): NewProjectForm | null {
  if (!text) return null;
  try {
    const kept = JSON.parse(text) as Partial<NewProjectForm>;
    return { ...emptyForm(), ...kept };
  } catch {
    return null;
  }
}

/** What POST /api/projects gets. The goal is also the coordinator's first message, so it starts on the milestones. */
export function projectInput(f: NewProjectForm): components["schemas"]["ProjectInput"] {
  const goal = f.goal.trim();
  return {
    name: f.name.trim(),
    // Without a goal the field is left out: a server from before it refuses the field, even empty.
    ...(goal ? { goal, first_message: $t("{goal}\n\n这是这个项目的目标，请先按它拆里程碑，拆好给我确认。", { goal }) } : {}),
    context: f.context,
    merge_policy: f.merge_policy,
    work_mode: f.work_mode,
    repos: reposPayload(f.repos),
    coordinator_pick: f.coordinator_pick,
    lead_pick: f.lead_pick,
  };
}
