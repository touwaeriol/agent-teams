// Sandboxed preload. Every page can read facts about the shell (agentTeamsDesktop); the client's own
// settings live in the app menu, not in the site. Only the shell's own local pages (file://) get
// agentTeamsHost, and the main process checks the sender again before answering.
// Note: sandbox: true forbids relative require("./..."), so keep this file self-contained.
import { contextBridge, ipcRenderer } from "electron";

const arg = (name: string) => process.argv.find((a) => a.startsWith(`--${name}=`))?.slice(name.length + 3) ?? "";

const isSite = location.protocol === "app:" || location.protocol === "http:" || location.protocol === "https:";
const isHostPage = location.protocol === "app:" || location.protocol === "file:";

// Notifications, the badge and in-app navigation (host:navigate, sent when a notification or a deep
// link is opened while the SPA is loaded); main answers only frames on the bundled UI's origin.
function siteApi() {
  return {
    copyImage: (png: Uint8Array): Promise<boolean> => ipcRenderer.invoke("host:copy-image", png),
    deviceId: (): Promise<string> => ipcRenderer.invoke("host:desktop-device-id"),
    showNotification: (payload: { tag: string; title: string; body: string; url: string }): Promise<boolean> =>
      ipcRenderer.invoke("host:notify-show", payload),
    dismissNotification: (tag: string): Promise<void> => ipcRenderer.invoke("host:notify-dismiss", tag),
    setBadgeCount: (count: number): Promise<void> => ipcRenderer.invoke("host:notify-badge", count),
    onNavigate: (fn: (url: string) => void): (() => void) => {
      const listener = (_e: unknown, url: unknown) => {
        if (typeof url === "string") fn(url);
      };
      ipcRenderer.on("host:navigate", listener);
      return () => void ipcRenderer.removeListener("host:navigate", listener);
    },
  };
}

// copyImage: the site's 复制图片 hands PNG bytes to main (clipboard.writeImage); main checks the sender's origin again.
contextBridge.exposeInMainWorld(
  "agentTeamsDesktop",
  Object.freeze({
    version: arg("agent-teams-version"),
    platform: process.platform,
    ...(isSite ? siteApi() : {}),
  }),
);

if (isHostPage) {
  contextBridge.exposeInMainWorld(
    "agentTeamsHost",
    Object.freeze({
      getState: () => ipcRenderer.invoke("host:get-state"),
      setAuth: (auth: unknown) => ipcRenderer.invoke("host:set-auth", auth),
      probe: (origin: string) => ipcRenderer.invoke("host:probe", origin),
      open: (origin: string) => ipcRenderer.invoke("host:open", origin),
      showConnect: () => ipcRenderer.invoke("host:show-connect"),
      showSettings: () => ipcRenderer.invoke("host:show-settings"),
      getInfo: () => ipcRenderer.invoke("host:get-info"),
      getSettings: () => ipcRenderer.invoke("host:get-settings"),
      setSettings: (s: unknown) => ipcRenderer.invoke("host:set-settings", s),
      checkForUpdates: () => ipcRenderer.invoke("host:check-updates"),
      installUpdate: () => ipcRenderer.invoke("host:install-update"),
      // Only the status object reaches the page, never the IPC event.
      onUpdateStatus: (fn: (status: unknown) => void) => void ipcRenderer.on("host:update-status", (_e, status: unknown) => fn(status)),
      openExternal: (url: string) => ipcRenderer.invoke("host:open-external", url),
    }),
  );
}

// Forward semantic [data-ctx] annotations on right-click in the capture phase, before Blink finishes
// dispatching DOM `contextmenu` and invokes LocalFrameHost::ShowContextMenu. Both travel on the same
// RenderFrame-associated Mojo pipe, so the main process receives `host:context-target` before `context-menu`.
if (isSite) {
  // Keep in sync with MAX_CONTEXT_TEXT in contextMenu.ts (sandboxed preload cannot require local modules).
  const MAX_TEXT = 20_000;
  const resolveUrl = (raw: string | null): string | undefined => {
    if (!raw) return undefined;
    try {
      return new URL(raw, location.origin).href;
    } catch {
      return undefined;
    }
  };
  document.addEventListener(
    "contextmenu",
    (event) => {
      const el = event.target instanceof Element ? event.target.closest("[data-ctx]") : null;
      const kind = el?.getAttribute("data-ctx");
      if (!el || (kind !== "message" && kind !== "thread" && kind !== "deliverable")) {
        ipcRenderer.send("host:context-target", null);
        return;
      }
      const body = kind === "message" ? el.querySelector<HTMLElement>("[data-ctx-body]") : null;
      ipcRenderer.send("host:context-target", {
        kind,
        url: resolveUrl(el.getAttribute("data-ctx-url")),
        openUrl: resolveUrl(el.getAttribute("data-ctx-open-url")),
        text: body ? (body.innerText ?? "").slice(0, MAX_TEXT) : undefined,
      });
    },
    true,
  );
}
