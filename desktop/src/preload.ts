// Sandboxed preload. Every page gets facts about the shell and switchServer (the site's 切换服务器
// button; the main process only honours it from the current server); only the shell's own local
// pages (server picker, offline page: file://) also get agentTeamsHost, and the main process checks
// the sender again before answering.
import { contextBridge, ipcRenderer } from "electron";

const arg = (name: string) => process.argv.find((a) => a.startsWith(`--${name}=`))?.slice(name.length + 3) ?? "";

contextBridge.exposeInMainWorld(
  "agentTeamsDesktop",
  Object.freeze({ version: arg("agent-teams-version"), platform: process.platform, switchServer: () => void ipcRenderer.invoke("desktop:switch-server") }),
);

if (location.protocol === "file:") {
  contextBridge.exposeInMainWorld(
    "agentTeamsHost",
    Object.freeze({
      getState: () => ipcRenderer.invoke("host:get-state"),
      probe: (origin: string) => ipcRenderer.invoke("host:probe", origin),
      open: (state: unknown) => ipcRenderer.invoke("host:open", state),
      save: (state: unknown) => ipcRenderer.invoke("host:save", state),
      showConnect: () => ipcRenderer.invoke("host:show-connect"),
    }),
  );
}
