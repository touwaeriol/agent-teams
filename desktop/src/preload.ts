// Sandboxed preload. Every page can read facts about the shell (agentTeamsDesktop); the client's own
// settings live in the app menu, not in the site. Only the shell's own local pages (file://) get
// agentTeamsHost, and the main process checks the sender again before answering.
import { contextBridge, ipcRenderer } from "electron";

const arg = (name: string) => process.argv.find((a) => a.startsWith(`--${name}=`))?.slice(name.length + 3) ?? "";

contextBridge.exposeInMainWorld("agentTeamsDesktop", Object.freeze({ version: arg("agent-teams-version"), platform: process.platform }));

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
