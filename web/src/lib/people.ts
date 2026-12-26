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

const ASCII_END = /[A-Za-z0-9]$/;
const ASCII_START = /^[A-Za-z0-9]/;

/** Joins a display name with a following phrase ("统筹提问", "统筹在线", "a2 请求权限"): space only across an ASCII boundary. */
export const personAction = (who: string, action: string): string =>
  who && action && (ASCII_END.test(who) || ASCII_START.test(action)) ? `${who} ${action}` : `${who}${action}`;

/** Prefix form of a display name before Chinese text ("统筹" → "统筹", "Alice" → "Alice "). */
export const personPrefix = (who: string): string => (ASCII_END.test(who) ? `${who} ` : who);

/** The coordinator with its title: "项目统筹", "项目统筹 · 小统" when it has a name of its own. */
export const coordinatorTitle = (name: string | null | undefined): string => [$t("项目统筹"), ownName(name)].filter(Boolean).join(" · ");
