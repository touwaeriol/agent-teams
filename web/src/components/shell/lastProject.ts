// 设置 → 返回项目 goes back to the project (or session) the user was last in, else to the projects page.
import { ref } from "vue";

/** The project or session page `path` belongs to (`/projects/p1/threads/3` → `/projects/p1`), null for any other page. */
export function projectHome(path: string): string | null {
  const m = /^\/(projects|sessions)\/([^/]+)/.exec(path);
  return m && m[2] !== "new" ? `/${m[1]}/${m[2]}` : null;
}

/** The last project after visiting `path`: kept across pages outside projects (收件箱, 新建…), dropped on the
 * projects list (where deleting a project lands). */
export const nextLastProject = (last: string | null, path: string): string | null => (path === "/projects" ? null : (projectHome(path) ?? last));

/** Where 返回项目 goes, given the last project page (null: none yet this page load). */
export const backTarget = (last: string | null): string => last ?? "/projects";

/** The last project or session page visited, as its projectHome; kept by the router (makeRouter). */
export const lastProject = ref<string | null>(null);
