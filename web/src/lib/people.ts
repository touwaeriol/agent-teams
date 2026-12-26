import { $t } from "@/i18n";

/** The names the platform itself gives a coordinator ("leader" on older projects); the interface says 统筹 instead. */
const DEFAULT_COORDINATOR = new Set(["coordinator", "leader"]);

/** The name the user gave the coordinator, "" while it has none. */
export const ownName = (name: string | null | undefined): string => (name && !DEFAULT_COORDINATOR.has(name) ? name : "");

/** Who speaks, asks or works, as shown: 统筹 for a coordinator without a name of its own, everyone else by name. */
export const personName = (name: string | null | undefined): string => ownName(name) || $t("统筹");

/** The coordinator with its title: "项目统筹", "项目统筹 · 小统" when it has a name of its own. */
export const coordinatorTitle = (name: string | null | undefined): string => [$t("项目统筹"), ownName(name)].filter(Boolean).join(" · ");
