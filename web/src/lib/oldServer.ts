// A server older than this build (an app updates by itself, a self-hosted server does not). Its version does not tell:
// /healthz carries whatever the image was built with. Its answers do: a field or an address it does not know.
import { $t } from "@/i18n";
import { toast } from "@/lib/toast";

/** What huma answers for a field the server's schema does not have (validation.MsgUnexpectedProperty). */
const UNKNOWN_FIELD = "unexpected property";

/** The fields newer than the servers still around, as the settings name them. */
const NAMES = (): Record<string, string> => ({
  goal: $t("项目目标"),
  delivery: $t("交付方式"),
  ci: $t("检查（CI）"),
  observer: $t("项目观察员"),
  digest: $t("每日摘要"),
  roles_disabled: $t("停用岗位"),
});

/** Why a write was refused, when it is because the server does not know a field yet; '' otherwise. */
export function tooOldText(status: number, fields: { path: string; message: string }[]): string {
  const unknown = status === 422 ? fields.filter((f) => f.message === UNKNOWN_FIELD) : [];
  if (!unknown.length) return "";
  const names = unknown.map(({ path }) => {
    const field = path.split(".").pop() ?? path;
    return NAMES()[field] ?? field;
  });
  return $t("服务端版本过旧，还不支持“{names}”。请先更新服务端，再试一次。", { names: [...new Set(names)].join("、") });
}

/** A write refused because the server does not know the field yet. */
export const fieldUnknown = (e: unknown, field: string): boolean =>
  e instanceof Error && ((e as { fields?: { path: string; message: string }[] }).fields ?? []).some((f) => f.message === UNKNOWN_FIELD && f.path.split(".").pop() === field);

/** The server has no such address (public.go's fallback), unlike a project or thread that is not there. */
export const addressMissing = (e: unknown): boolean => e instanceof Error && (e as { status?: number }).status === 404 && e.message === "Not Found";

/** The server does not know the address with this method: an older one, asked to change something it cannot yet. */
export const routeMissing = (e: unknown): boolean => addressMissing(e) || (e instanceof Error && (e as { status?: number }).status === 405);

let told = false;
/** Once per start, not at every project opened. */
export function tellNoHome() {
  if (!told) toast.info($t("服务端版本过旧，还没有项目首页，已打开统筹页。"));
  told = true;
}
