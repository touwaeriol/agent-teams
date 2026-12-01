// Agent Teams desktop: one window on the user's Agent Teams server. Anyone can run their own, so
// the first start shows the server picker (clients/connect); after that the window opens the saved
// server directly. The page stays same-origin with its API, so cookies, CSRF, SSE and the voice
// WebSocket work as in a browser. Everything else (other sites, permissions, deep links) is decided
// by the pure modules next to this file, always against the current server.
import { BrowserWindow, ClipboardItem, Menu, app, clipboard, ipcMain, nativeImage, net, session, shell, type IpcMainInvokeEvent, type WebContents, type WebFrameMain } from "electron";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { desktopUserAgent, devServerOverride } from "./config";
import { contextMenuTemplate, validateContextTarget, type ContextTarget } from "./contextMenu";
import { copyImageFromPage } from "./copyImage";
import { PROTOCOL, deepLinkToUrl, findDeepLink } from "./deeplink";
import { menuTemplate, isDevToolsShortcut } from "./menu";
import { canOpenExternal, classifyLink, isSameOrigin, staysInWindow } from "./navigation";
import { CONNECT_PAGE, OFFLINE_PAGE, SETTINGS_PAGE, isLocalPage, showsOfflinePage } from "./offline";
import { allowPermission } from "./permissions";
import { serverStore, settingsStore } from "./serverStore";
import { servers } from "./servers";
import { checkForUpdatesNow, installNow, startAutoUpdate, updateMode, updatesEnabled } from "./updater";
import { loadWindowState, trackWindowState } from "./windowStore";

const APP_ID = "ai.prophey.agentteams";
const devServer = devServerOverride(process.env, app.isPackaged);
/** The server the window shows; null until the user picks one. */
let appOrigin: string | null = devServer ?? serverStore.load().server;
const homeUrl = () => (appOrigin ? `${appOrigin}/` : null);
const pagesDir = pathToFileURL(join(__dirname, "connect") + "/").href;
const isMac = process.platform === "darwin";
const devMode = !app.isPackaged;
/** The site's page background (web --background, light theme), shown until its first paint. */
const SITE_BACKGROUND = "#fafaf8";
const CONTEXT_TARGET_TTL_MS = 2000;

let mainWindow: BrowserWindow | null = null;
let pendingUrl: string | null = null; // a deep link that arrived before the window existed
let quitting = false; // Mac: closing the window only hides it until the app quits
/** Last `[data-ctx]` annotation sent by preload's capture-phase `contextmenu` listener, consumed once. */
const contextTargets = new WeakMap<WebContents, { target: ContextTarget; frame: WebFrameMain | null; at: number }>();

const webPreferences = (): Electron.WebPreferences => ({
  contextIsolation: true,
  sandbox: true,
  nodeIntegration: false,
  nodeIntegrationInSubFrames: false,
  webviewTag: false,
  spellcheck: true,
  preload: join(__dirname, "preload.js"),
  additionalArguments: [`--agent-teams-version=${app.getVersion()}`],
});

const origin = () => appOrigin ?? "";

function openExternal(url: string) {
  if (classifyLink(url, origin()) === "browser") void shell.openExternal(url);
}

function openInBrowser(url: string) {
  if (canOpenExternal(url)) void shell.openExternal(url);
}

/** Navigation rules for every page the app opens (main window and same-origin popups). */
function guardContents(contents: WebContents) {
  contents.on("will-navigate", (event, url) => {
    if (staysInWindow(classifyLink(url, origin()))) return;
    event.preventDefault();
    openExternal(url);
  });
  contents.setWindowOpenHandler(({ url }) => {
    if (classifyLink(url, origin()) === "app") return { action: "allow", overrideBrowserWindowOptions: childWindowOptions() };
    openExternal(url);
    return { action: "deny" };
  });
  contents.on("will-attach-webview", (event) => event.preventDefault());
  contents.on("did-fail-load", (_e, errorCode, errorDescription, validatedURL, isMainFrame) => {
    if (!showsOfflinePage(errorCode, isMainFrame, validatedURL)) return;
    void contents.loadFile(join(__dirname, OFFLINE_PAGE), { query: { url: validatedURL, error: `${errorDescription} (${errorCode})` } });
  });
  contents.on("before-input-event", (event, input) => {
    if (!isDevToolsShortcut(input, process.platform)) return;
    event.preventDefault();
    contents.toggleDevTools();
  });
  contents.on("context-menu", (_e, params) => {
    const stored = contextTargets.get(contents);
    contextTargets.delete(contents);
    const window = BrowserWindow.fromWebContents(contents);
    if (!window) return;
    const target =
      stored &&
      stored.frame === params.frame &&
      Date.now() - stored.at <= CONTEXT_TARGET_TTL_MS &&
      isSameOrigin(params.frameURL || params.pageURL, origin())
        ? stored.target
        : null;
    const items = contextMenuTemplate(params, {
      platform: process.platform,
      devTools: devMode,
      target,
      inMainFrame: params.frame === contents.mainFrame,
      replaceMisspelling: (word) => contents.replaceMisspelling(word),
      addWordToDictionary: (word) => contents.session.addWordToSpellCheckerDictionary(word),
      copyText: (text) => clipboard.writeText(text),
      openExternal: openInBrowser,
      openInNewWindow: openChildWindow,
      copyImageAt: (x, y) => contents.copyImageAt(x, y),
      downloadURL: (url) => contents.downloadURL(url),
      inspectElement: (x, y) => contents.inspectElement(x, y),
    });
    if (items.length > 0) Menu.buildFromTemplate(items).popup({ window });
  });
}

const childWindowOptions = (): Electron.BrowserWindowConstructorOptions => ({
  width: 1100,
  height: 800,
  backgroundColor: SITE_BACKGROUND,
  webPreferences: webPreferences(),
});

function openChildWindow(url: string) {
  if (classifyLink(url, origin()) !== "app") return;
  const win = new BrowserWindow(childWindowOptions());
  void win.loadURL(url);
}

function createMainWindow(url: string | null) {
  const state = loadWindowState();
  const win = new BrowserWindow({
    ...state.bounds,
    minWidth: 480,
    minHeight: 360,
    show: false,
    title: "Agent Teams",
    backgroundColor: SITE_BACKGROUND,
    webPreferences: webPreferences(),
  });
  if (state.maximized) win.maximize();
  trackWindowState(win);
  // Shown at once, not on ready-to-show: on a slow network the first paint can take seconds, and a window
  // that has not appeared yet looks like the app did not start. The site's background fills it meanwhile.
  win.show();
  // Mac keeps the page (reminders, notifications, the live session) running with the window hidden.
  win.on("close", (event) => {
    if (!isMac || quitting) return;
    event.preventDefault();
    win.hide();
  });
  win.on("closed", () => (mainWindow = null));
  mainWindow = win;
  if (url) void win.loadURL(url);
  else void win.loadFile(join(__dirname, CONNECT_PAGE));
}

/** One of the shell's local pages in the main window. */
function showLocalPage(page: string, query?: Record<string, string>) {
  if (!mainWindow) createMainWindow(null);
  void mainWindow!.loadFile(join(__dirname, page), { query });
  mainWindow!.show();
}

/** The server page: connect the first time, change the server after that. */
const showConnect = () => showLocalPage(CONNECT_PAGE);
/** Client settings (server, updates); `check` checks for updates right away. */
const showSettings = (check = false) => showLocalPage(SETTINGS_PAGE, check ? { check: "1" } : undefined);

/** Shows the window, opening `url` in it when given (deep links). */
function showApp(url?: string) {
  if (!app.isReady()) {
    pendingUrl = url ?? pendingUrl;
    return;
  }
  if (!mainWindow) return createMainWindow(url ?? homeUrl());
  if (url) void mainWindow.loadURL(url);
  if (mainWindow.isMinimized()) mainWindow.restore();
  mainWindow.show();
  mainWindow.focus();
}

const openDeepLink = (link: string | undefined) => {
  if (!appOrigin) return showApp();
  const url = link ? deepLinkToUrl(link, appOrigin) : null;
  if (url) showApp(url);
};

function setupPermissions() {
  const ses = session.defaultSession;
  ses.setPermissionRequestHandler((_wc, permission, callback, details) => {
    const mediaTypes = "mediaTypes" in details ? details.mediaTypes : undefined;
    callback(allowPermission({ permission, origin: details.requestingUrl, mediaTypes }, origin()));
  });
  ses.setPermissionCheckHandler((_wc, permission, requestingOrigin, details) => {
    const mediaTypes = details.mediaType ? [details.mediaType] : undefined;
    return allowPermission({ permission, origin: requestingOrigin, mediaTypes }, origin());
  });
}

/** The page the main window shows if it is on the site (not a local page), else the site's home. */
function currentSiteUrl(): string | null {
  const url = mainWindow?.webContents.getURL() ?? "";
  return isSameOrigin(url, origin()) ? url : homeUrl();
}

/** GET <origin>/healthz for the server picker: from here, so the page's CORS rules do not apply. */
async function probe(input: unknown) {
  const target = servers.toOrigin(input).origin;
  if (!target) return { error: "invalid address" };
  try {
    const res = await net.fetch(`${target}/healthz`, { signal: AbortSignal.timeout(10_000), cache: "no-store" });
    return { status: res.status, body: (await res.text()).slice(0, 4096), url: res.url };
  } catch (err) {
    return { error: err instanceof Error ? err.message : String(err) };
  }
}

/**
 * Saves `target` as the one server and opens it. Changing to another server signs out of the old
 * one: its cookies, storage and cache on this machine are cleared first.
 */
async function openServer(target: unknown) {
  const next = serverStore.save({ server: target }).server;
  if (!next) return;
  const previous = appOrigin;
  appOrigin = next;
  if (previous && previous !== next) {
    await session.defaultSession.clearStorageData({ origin: previous }).catch(() => undefined);
    await session.defaultSession.clearCache().catch(() => undefined);
  }
  showApp(homeUrl() ?? undefined);
}

/** IPC for agentTeamsHost (preload.ts), answered only for the shell's own local pages. */
function setupHost() {
  const handle = (channel: string, fn: (arg: unknown) => unknown) =>
    ipcMain.handle(channel, (event: IpcMainInvokeEvent, arg: unknown) => {
      if (!isLocalPage(event.senderFrame?.url, pagesDir)) throw new Error("not allowed");
      return fn(arg);
    });
  handle("host:get-state", () => serverStore.load());
  handle("host:probe", probe);
  handle("host:open", openServer);
  handle("host:show-connect", () => showConnect());
  handle("host:show-settings", () => showSettings());
  handle("host:get-info", () => ({ version: app.getVersion(), updates: updateMode(process.env) }));
  handle("host:get-settings", () => settingsStore.load());
  handle("host:set-settings", (s) => void settingsStore.save(s));
  handle("host:check-updates", () => checkForUpdatesNow());
  handle("host:install-update", () => installNow());
  handle("host:open-external", (url) => {
    if (typeof url === "string" && url.startsWith("https://github.com/")) void shell.openExternal(url);
  });
  // The site's 复制图片 (agentTeamsDesktop.copyImage): PNG bytes from a same-origin page.
  ipcMain.handle("host:copy-image", (event, raw: unknown) =>
    copyImageFromPage(raw, event.senderFrame?.url ?? "", origin(), {
      decode: (bytes) => nativeImage.createFromBuffer(Buffer.from(bytes.buffer, bytes.byteOffset, bytes.byteLength)),
      writePng: (png) => clipboard.write([new ClipboardItem({ "image/png": new Blob([new Uint8Array(png)], { type: "image/png" }) })]),
    }),
  );
  ipcMain.on("host:context-target", (event, raw: unknown) => {
    const target = validateContextTarget(raw, event.senderFrame?.url ?? "", origin());
    if (!target) {
      contextTargets.delete(event.sender);
      return;
    }
    contextTargets.set(event.sender, { target, frame: event.senderFrame, at: Date.now() });
  });
}

function setupMenu() {
  const template = menuTemplate({
    platform: process.platform,
    appName: app.name,
    devTools: devMode,
    openHome: () => (appOrigin ? showApp(homeUrl() ?? undefined) : showConnect()),
    switchServer: showConnect,
    openSettings: () => showSettings(),
    openWebsite: () => {
      const url = currentSiteUrl();
      if (url) void shell.openExternal(url);
    },
    checkForUpdates: updatesEnabled(process.env) ? () => showSettings(true) : undefined,
  });
  Menu.setApplicationMenu(Menu.buildFromTemplate(template));
}

function registerProtocol() {
  // In development the app runs as `electron .`, so the path to the app has to be passed along.
  if (process.defaultApp && process.argv[1]) app.setAsDefaultProtocolClient(PROTOCOL, process.execPath, [join(process.argv[1])]);
  else app.setAsDefaultProtocolClient(PROTOCOL);
}

function main() {
  if (!app.requestSingleInstanceLock()) return app.quit();
  app.setAppUserModelId(APP_ID); // Windows: without it notifications do not show
  app.userAgentFallback = desktopUserAgent(app.userAgentFallback, app.getVersion());
  registerProtocol();

  app.on("second-instance", (_e, argv) => {
    const link = findDeepLink(argv);
    if (link) openDeepLink(link);
    else showApp();
  });
  app.on("open-url", (event, link) => {
    event.preventDefault();
    openDeepLink(link);
  });
  app.on("web-contents-created", (_e, contents) => guardContents(contents));
  app.on("activate", () => showApp());
  app.on("before-quit", () => (quitting = true));
  app.on("window-all-closed", () => {
    if (!isMac) app.quit();
  });

  void app.whenReady().then(() => {
    if (!isMac) session.defaultSession.setSpellCheckerLanguages(["en-US"]);
    setupPermissions();
    setupHost();
    setupMenu();
    const link = findDeepLink(process.argv);
    const first = pendingUrl ?? (link && appOrigin ? deepLinkToUrl(link, appOrigin) : null);
    createMainWindow(first ?? homeUrl());
    if (updatesEnabled(process.env)) startAutoUpdate();
  });
}

main();
