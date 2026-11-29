// Sandboxed preload. Every page gets facts about the shell and the site's client buttons (更换服务器,
// 客户端设置, the "new version downloaded" bar; the main process only honours them from the current
// server); only the shell's own local pages (file://) also get agentTeamsHost, and the main process
// checks the sender again before answering.
import { contextBridge, ipcRenderer } from "electron";

const arg = (name: string) => process.argv.find((a) => a.startsWith(`--${name}=`))?.slice(name.length + 3) ?? "";

contextBridge.exposeInMainWorld(
  "agentTeamsDesktop",
  Object.freeze({
    version: arg("agent-teams-version"),
    platform: process.platform,
    switchServer: () => void ipcRenderer.invoke("desktop:switch-server"),
    openSettings: () => void ipcRenderer.invoke("desktop:open-settings"),
    installUpdate: () => void ipcRenderer.invoke("desktop:install-update"),
    /** Calls `cb` with { state: "ready", version } once an update has downloaded (now, if it already has). */
    onUpdate: (cb: (e: { state: string; version: string }) => void) => {
      ipcRenderer.on("desktop:update", (_e, data) => cb(data));
      void ipcRenderer.invoke("desktop:ready-update").then((data) => data && cb(data));
    },
  }),
);

if (location.protocol === "file:") {
  contextBridge.exposeInMainWorld(
    "agentTeamsHost",
    Object.freeze({
      getState: () => ipcRenderer.invoke("host:get-state"),
      probe: (origin: string) => ipcRenderer.invoke("host:probe", origin),
      open: (origin: string) => ipcRenderer.invoke("host:open", origin),
      showConnect: () => ipcRenderer.invoke("host:show-connect"),
      showSettings: () => ipcRenderer.invoke("host:show-settings"),
      getInfo: () => ipcRenderer.invoke("host:get-info"),
      getSettings: () => ipcRenderer.invoke("host:get-settings"),
      setSettings: (s: unknown) => ipcRenderer.invoke("host:set-settings", s),
      checkForUpdates: () => ipcRenderer.invoke("host:check-updates"),
      installUpdate: () => ipcRenderer.invoke("host:install-update"),
      openExternal: (url: string) => ipcRenderer.invoke("host:open-external", url),
    }),
  );
}
