// 设置 → 返回项目 goes back to the project (or session) page the user was last on, else to the projects page.
import { ref } from "vue";

const PAGE = /^\/(projects|sessions)\/(?!new(?:\/|$))[^/]+/;

/** The last project page after visiting `path`: kept across pages outside projects (收件箱, 新建…), dropped on the
 * projects list (where deleting a project lands). */
export const nextLastProject = (last: string | null, path: string): string | null => (path === "/projects" ? null : PAGE.test(path) ? path : last);

/** Where 返回项目 goes, given the last project page (null: none yet this page load). */
export const backTarget = (last: string | null): string => last ?? "/projects";

/** The path of the last project or session page visited; kept by the router (makeRouter). */
export const lastProject = ref<string | null>(null);
