import { $t } from "@/i18n";

/** The names the platform itself gives a coordinator ("leader" on older projects); the interface says 统筹 instead. */
const DEFAULT_COORDINATOR = new Set(["coordinator", "leader"]);

/** Whether an employee handle is a thread's default lead ("lead", "lead-13", "lead_1"), excluding "leader". */
export const isLeadHandle = (name: string | null | undefined): boolean => Boolean(name && /^lead(?:$|[-_])/i.test(name));

/** The name the user gave the coordinator, "" while it has none. */
export const ownName = (name: string | null | undefined): string => (name && !DEFAULT_COORDINATOR.has(name) ? name : "");

/** Who speaks, asks or works, as shown: 统筹 for a coordinator without a name of its own, everyone else by name. */
export const personName = (name: string | null | undefined): string => ownName(name) || $t("统筹");

/** Role-friendly speaker label in cards and prompts: 组长 for a thread lead handle, 统筹 for the coordinator, else the person's name. */
export const speakerLabel = (name: string | null | undefined, leadName?: string | null): string =>
  (leadName && name === leadName) || isLeadHandle(name) ? $t("组长") : personName(name);

/** Joins a display name with a Chinese action ("统筹提问", "组长提问", "a2 请求权限"): space only after ASCII letters/digits. */
export const personAction = (who: string, action: string): string => (/[A-Za-z0-9]$/.test(who) ? `${who} ${action}` : `${who}${action}`);

/** The coordinator with its title: "项目统筹", "项目统筹 · 小统" when it has a name of its own. */
export const coordinatorTitle = (name: string | null | undefined): string => [$t("项目统筹"), ownName(name)].filter(Boolean).join(" · ");
