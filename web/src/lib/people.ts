import { $t, currentLocale } from "@/i18n";

/** The names the platform itself gives a coordinator ("leader" on older projects) and its title: the interface says 统筹, translated. */
const DEFAULT_COORDINATOR = new Set(["coordinator", "leader", "统筹"]);

/** Whether an employee handle is a thread's default lead ("lead", "lead-13", "lead_1"), excluding "leader". */
export const isLeadHandle = (name: string | null | undefined): boolean => Boolean(name && /^lead(?:$|[-_])/i.test(name));

/** The name the user gave the coordinator, "" while it has none. */
export const ownName = (name: string | null | undefined): string => (name && !DEFAULT_COORDINATOR.has(name) ? name : "");

/** Who speaks, asks or works, as shown: 统筹 for a coordinator without a name of its own, everyone else by name. */
export const personName = (name: string | null | undefined): string => ownName(name) || $t("统筹");

/** Role-friendly speaker label in cards and prompts: 组长 for a thread lead handle, 统筹 for the coordinator, else the person's name. */
export const speakerLabel = (name: string | null | undefined, leadName?: string | null): string =>
  (leadName && name === leadName) || isLeadHandle(name) ? $t("组长") : personName(name);

/** A name before Chinese text: a Latin one takes a space after it ("统筹" → "统筹", "Alice" → "Alice "). */
export const personPrefix = (who: string): string => (currentLocale() === "zh-CN" && /[A-Za-z0-9]$/.test(who) ? `${who} ` : who);

// Who does what is one sentence in each language: a name and a verb translated apart do not join.
const LINES = {
  question: (who: string) => $t("{who}提问", { who }),
  approval: (who: string) => $t("{who}请求权限", { who }),
  ai_request: (who: string) => $t("{who}请你回复", { who }),
  credential: (who: string) => $t("{who}凭据确认", { who }),
  plan: (who: string) => $t("{who}的计划", { who }),
  standby: (who: string) => $t("{who}待命", { who }),
  online: (who: string) => $t("{who}在线", { who }),
  offline: (who: string) => $t("{who}离线", { who }),
};

/** "统筹提问", "a2 请求权限", "统筹在线". */
export const personLine = (who: string, what: keyof typeof LINES): string => LINES[what](personPrefix(who));

/** The coordinator with its title: "项目统筹", "项目统筹 · 小统" when it has a name of its own. */
export const coordinatorTitle = (name: string | null | undefined): string => [$t("项目统筹"), ownName(name)].filter(Boolean).join(" · ");
