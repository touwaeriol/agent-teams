// What the static demo changes in the running app: addresses live in memory (a sandboxed page may not touch the
// browser's history), and the host page around it switches page and theme by message.
import { createMemoryHistory, type Router, type RouterHistory } from "vue-router";
import { $t } from "@/i18n";
import { useTheme } from "@/lib/theme";
import { toast } from "@/lib/toast";
import { designOptions } from "./env";
import { playScene } from "./scenes";

/** A memory history whose entries know the one before them, as the browser one does (lib/back.ts reads state.back). */
export function demoHistory(): RouterHistory | undefined {
  const o = designOptions();
  if (!o) return undefined;
  const h = createMemoryHistory();
  const { push, replace } = h;
  h.push = (to, data) => push(to, { ...data, back: h.location });
  h.replace = (to, data) => replace(to, { back: h.state.back ?? null, ...data });
  replace(o.path || "/");
  return h;
}

type HostMessage = { type?: string; path?: string; dark?: boolean };

export function attachDemo(router: Router): void {
  if (!designOptions()) return;
  const { setTheme } = useTheme();
  window.addEventListener("message", (e: MessageEvent<HostMessage>) => {
    if (e.source !== window.parent || e.data?.type !== "design:set") return;
    if (typeof e.data.dark === "boolean") setTheme(e.data.dark ? "dark" : "light");
    if (e.data.path) void router.push(e.data.path);
  });
  const tell = () => window.parent !== window && window.parent.postMessage({ type: "design:path", path: router.currentRoute.value.fullPath }, "*");
  router.afterEach(tell);
  void router.isReady().then(() => playScene(designOptions()?.scene));
  // A plain link would leave the demo for the server it is hosted on.
  window.addEventListener("click", (e) => {
    const a = (e.target as Element | null)?.closest?.("a[href]");
    const href = a?.getAttribute("href") ?? "";
    if (e.defaultPrevented || !/^[/#]/.test(href)) return;
    e.preventDefault();
    if (/^\/(api|auth)\//.test(href)) toast.info($t("演示里不能下载" as never));
    else if (href.startsWith("/")) void router.push(href);
  });
}
