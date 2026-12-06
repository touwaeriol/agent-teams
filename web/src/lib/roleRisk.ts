// What a role's settings open up, said next to the switch that opens it (never stops the user):
// the built-in roles (coordinator, lead) start without write tools or servers, so turning those on
// is worth a line; a role that cannot run ssh but is given servers is told why they will not work.
import { $t } from "@/i18n";
import type { RoleView } from "@/api/views";
import { canWrite, isBuiltinRole, isPlatformOnly, isReadOnly, roleName, type PlatformOnlyOf } from "./roles";

export type RiskOf = Pick<RoleView, "tier" | "read_only"> & PlatformOnlyOf;

/** A built-in role with write tools (platform-only and read-only both off). */
export const toolsRisk = (r: RiskOf): string => (isBuiltinRole(r) && canWrite(r) ? $t("打开后这个岗位能直接修改文件、执行命令。") : "");

/** One line for a role given server access ("" = nothing to say). */
export function serverNote(r: RiskOf): string {
  if (isPlatformOnly(r) || isReadOnly(r)) return $t("只读或只用平台工具的岗位执行不了 ssh，要用服务器请先关掉。");
  return isBuiltinRole(r) ? $t("打开后这个岗位能直接登录服务器执行命令。") : "";
}

/** The notes of the ticked roles of a server, each prefixed with the role's name. */
export function grantNotes(roles: (RiskOf & Pick<RoleView, "title" | "role">)[], ticked: string[]): string[] {
  return roles.filter((r) => ticked.includes(r.role) && serverNote(r)).map((r) => `${roleName(r)}：${serverNote(r)}`);
}
