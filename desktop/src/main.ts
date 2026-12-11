// Agent Teams desktop: bundles the Vue SPA (`dist/web/`) under `app://bundle` and talks to the
// user's chosen Agent Teams server over HTTPS/WSS with `Authorization: Bearer`. First start shows
// the server picker (`clients/connect`); after that the window stays on `app://bundle` locally.
import {
  BrowserWindow,
  ClipboardItem,
  Menu,
  Notification,
  app,
  clipboard,
  dialog,
  ipcMain,
  nativeImage,
  net,
  protocol,
  safeStorage,
  session,
  shell,
  type IpcMainInvokeEvent,
  type WebContents,
  type WebFrameMain,
} from "electron";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { BUNDLE_ORIGIN, BUNDLE_SCHEME, resolveBundleFile, toPublicUrl } from "./bundleProtocol";
import { desktopUserAgent, devServerOverride } from "./config";
import { contextMenuTemplate, validateContextTarget, type ContextTarget } from "./contextMenu";
import { copyImageFromPage } from "./copyImage";
import { PROTOCOL, deepLinkToUrl, findDeepLink } from "./deeplink";
import { isDevToolsShortcut, menuTemplate } from "./menu";
import { canOpenExternal, classifyLink, isSameOrigin, staysInWindow } from "./navigation";
import { createNotificationCenter, deviceId, normalizeBadgeCount, normalizeDevice, openAction, validateNotificationPayload } from "./notifications";
import { CONNECT_PAGE, OFFLINE_PAGE, SETTINGS_PAGE, isLocalPage, showsOfflinePage } from "./offline";
import { allowPermission } from "./permissions";
import { jsonStore } from "./jsonStore";
import { resumeUrl, sitePath } from "./lastPage";
import { authStore, lastPageStore, serverStore, settingsStore } from "./serverStore";
import { servers } from "./servers";
import { checkForUpdatesNow, installNow, startAutoUpdate, updateMode, updateStatus, updatesEnabled } from "./updater";
import { updateDialog, type UpdateAction, type UpdateStatus } from "./updateState";
import { loadWindowState, trackWindowState } from "./windowStore";

protocol.registerSchemesAsPrivileged([
  { scheme: BUNDLE_SCHEME, privileges: { standard: true, secure: true, supportFetchAPI: true, corsEnabled: true, stream: true } },
]);

const APP_ID = "ai.prophey.agentteams";
const devServer = devServerOverride(process.env, app.isPackaged);
/** The remote Agent Teams server API origin; null until the user picks one. */
let appOrigin: string | null = devServer ?? serverStore.load().server;
/** Origin of the UI loaded inside the Electron window (`app://bundle`, or `AGENT_TEAMS_URL` in dev). */
const uiOrigin = () => devServer ?? BUNDLE_ORIGIN;
const homeUrl = () => (appOrigin ? `${uiOrigin()}/` : null);
/** The page left on this server (设置 → 返回, the next start), else its home. */
const resumeHere = () => resumeUrl(lastPageStore.load(), appOrigin, uiOrigin());
const pagesDir = pathToFileURL(join(__dirname, "connect") + "/").href;
const webDir = join(__dirname, "web");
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

function sealToken(token: string): string {
  if (safeStorage.isEncryptionAvailable()) {
    return `enc:${safeStorage.encryptString(token).toString("base64")}`;
  }
  return `plain:${token}`;
}

function openToken(sealed: string | null): string | null {
  if (!sealed) return null;
  if (sealed.startsWith("plain:")) return sealed.slice(6) || null;
  if (sealed.startsWith("enc:") && safeStorage.isEncryptionAvailable()) {
    try {
      return safeStorage.decryptString(Buffer.from(sealed.slice(4), "base64"));
    } catch {
      return null;
    }
  }
  return null;
}

function openExternal(url: string) {
  const pub = toPublicUrl(url, appOrigin);
  if (classifyLink(pub, uiOrigin()) === "browser") void shell.openExternal(pub);
}

function openInBrowser(url: string) {
  const pub = toPublicUrl(url, appOrigin);
  if (canOpenExternal(pub)) void shell.openExternal(pub);
}

/** Navigation rules for every page the app opens (main window and same-origin popups). */
function guardContents(contents: WebContents) {
  contents.on("will-navigate", (event, url) => {
    if (staysInWindow(classifyLink(url, uiOrigin()))) return;
    event.preventDefault();
    openExternal(url);
  });
  contents.setWindowOpenHandler(({ url }) => {
    if (classifyLink(url, uiOrigin()) === "app") return { action: "allow", overrideBrowserWindowOptions: childWindowOptions() };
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
      isSameOrigin(params.frameURL || params.pageURL, uiOrigin())
        ? stored.target
        : null;
    const items = contextMenuTemplate(params, {
      platform: process.platform,
      devTools: devMode,
      target,
      inMainFrame: params.frame === contents.mainFrame,
      replaceMisspelling: (word) => contents.replaceMisspelling(word),
      addWordToDictionary: (word) => contents.session.addWordToSpellCheckerDictionary(word),
      copyText: (text) => clipboard.writeText(toPublicUrl(text, appOrigin)),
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
  if (classifyLink(url, uiOrigin()) !== "app") return;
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
  win.show();
  // Mac keeps the page (reminders, notifications, the live session) running with the window hidden.
  win.on("close", (event) => {
    rememberPage();
    if (!isMac || quitting) return;
    event.preventDefault();
    win.hide();
  });
  win.on("closed", () => (mainWindow = null));
  mainWindow = win;
  if (url) void win.loadURL(url);
  else void win.loadFile(join(__dirname, CONNECT_PAGE));
}

/** Saves the site page open in the window, so that 返回 and the next start come back to it. */
function rememberPage() {
  const path = mainWindow ? sitePath(mainWindow.webContents.getURL(), uiOrigin()) : null;
  if (appOrigin && path) lastPageStore.save({ server: appOrigin, path });
}

/** One of the shell's local pages in the main window. */
function showLocalPage(page: string) {
  rememberPage();
  if (!mainWindow) createMainWindow(null);
  void mainWindow!.loadFile(join(__dirname, page));
  mainWindow!.show();
}

/** The server page: connect the first time, change the server after that. */
const showConnect = () => showLocalPage(CONNECT_PAGE);
/** Client settings (server, updates). */
const showSettings = () => showLocalPage(SETTINGS_PAGE);

/** Shows the window, opening `url` in it when given (deep links). */
function showApp(url?: string) {
  if (!app.isReady()) {
    pendingUrl = url ?? pendingUrl;
    return;
  }
  if (!mainWindow) return createMainWindow(url ?? resumeHere());
  if (url) void mainWindow.loadURL(url);
  if (mainWindow.isMinimized()) mainWindow.restore();
  mainWindow.show();
  mainWindow.focus();
}

/** Opens a site URL: in-app navigation (host:navigate) when the SPA is already loaded, else a page load. */
function openSiteUrl(url: string) {
  const action = openAction(url, mainWindow?.webContents.getURL(), uiOrigin());
  if (action.kind === "load" || !mainWindow) return showApp(url);
  mainWindow.webContents.send("host:navigate", action.path);
  showApp();
}

const openDeepLink = (link: string | undefined) => {
  if (!appOrigin) return showApp();
  const url = link ? deepLinkToUrl(link, uiOrigin()) : null;
  if (url) openSiteUrl(url);
};

const deviceStore = jsonStore("notification-device.json", normalizeDevice);
const notifications = createNotificationCenter(
  { isSupported: () => Notification.isSupported(), create: (options) => new Notification(options) },
  (path) => openSiteUrl(`${uiOrigin()}${path}`),
);

function setBadge(count: number) {
  try {
    app.setBadgeCount(count);
  } catch {
    // Not every platform has an app badge.
  }
}

/** Signing out or changing server: nothing from the old account stays on screen. */
function resetNotifications() {
  notifications.clearAll();
  setBadge(0);
}

function setupBundleProtocol() {
  protocol.handle(BUNDLE_SCHEME, (req) => {
    const file = resolveBundleFile(req.url, webDir);
    if (!file) return new Response("Not Found", { status: 404 });
    return net.fetch(pathToFileURL(file).href);
  });
}

function setupPermissions() {
  const ses = session.defaultSession;
  ses.setPermissionRequestHandler((_wc, permission, callback, details) => {
    const mediaTypes = "mediaTypes" in details ? details.mediaTypes : undefined;
    callback(allowPermission({ permission, origin: details.requestingUrl, mediaTypes }, uiOrigin()));
  });
  ses.setPermissionCheckHandler((_wc, permission, requestingOrigin, details) => {
    const mediaTypes = details.mediaType ? [details.mediaType] : undefined;
    return allowPermission({ permission, origin: requestingOrigin, mediaTypes }, uiOrigin());
  });
}

/** Public server URL corresponding to the page currently open in the window. */
function currentSiteUrl(): string | null {
  if (!appOrigin) return null;
  const url = mainWindow?.webContents.getURL() ?? "";
  return isSameOrigin(url, uiOrigin()) ? toPublicUrl(url, appOrigin) : `${appOrigin}/`;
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
 * Saves `target` as the one server and opens the bundled UI. Changing to another server signs out
 * of the old one: its stored Bearer token, IndexedDB cache and storage on this machine are cleared.
 */
async function openServer(target: unknown) {
  const next = serverStore.save({ server: target }).server;
  if (!next) return;
  const previous = appOrigin;
  appOrigin = next;
  if (previous !== next) {
    resetNotifications();
    authStore.save({ server: null, sealedToken: null, ticket: null });
    lastPageStore.save(null);
    await session.defaultSession.clearStorageData({ origin: BUNDLE_ORIGIN }).catch(() => undefined);
    if (previous) await session.defaultSession.clearStorageData({ origin: previous }).catch(() => undefined);
    await session.defaultSession.clearCache().catch(() => undefined);
  }
  showApp(resumeHere() ?? undefined);
}

/** IPC for agentTeamsHost (preload.ts), answered only for the shell's own local pages and `app://bundle`. */
function setupHost() {
  const allowedSender = (url: string | undefined) => isLocalPage(url, pagesDir) || isSameOrigin(url ?? "", uiOrigin());
  const handle = (channel: string, fn: (arg: unknown) => unknown) =>
    ipcMain.handle(channel, (event: IpcMainInvokeEvent, arg: unknown) => {
      if (!allowedSender(event.senderFrame?.url)) throw new Error("not allowed");
      return fn(arg);
    });
  handle("host:get-state", () => {
    const saved = authStore.load();
    const token = appOrigin && saved.server === appOrigin ? openToken(saved.sealedToken) : null;
    const ticket = token && saved.server === appOrigin ? saved.ticket : null;
    return { server: appOrigin, token, ticket };
  });
  handle("host:set-auth", (raw) => {
    const a = (raw as { token?: unknown; ticket?: unknown } | null) ?? {};
    const tok = typeof a.token === "string" && a.token ? a.token : null;
    const tkt = typeof a.ticket === "string" && a.ticket ? a.ticket : null;
    if (!tok) resetNotifications();
    if (!appOrigin || !tok) authStore.save({ server: null, sealedToken: null, ticket: null });
    else authStore.save({ server: appOrigin, sealedToken: sealToken(tok), ticket: tkt });
  });
  handle("host:probe", probe);
  handle("host:open", openServer);
  handle("host:show-connect", () => showConnect());
  handle("host:show-settings", () => showSettings());
  handle("host:get-info", () => ({ version: app.getVersion(), updates: updateMode(process.env), status: updateStatus() }));
  handle("host:get-settings", () => settingsStore.load());
  handle("host:set-settings", (s) => void settingsStore.save(s));
  handle("host:check-updates", () => checkForUpdatesNow());
  handle("host:install-update", () => installNow());
  handle("host:open-external", (url) => {
    if (typeof url === "string") openInBrowser(url);
  });
  // The site's 复制图片 (agentTeamsDesktop.copyImage): PNG bytes from the bundled UI.
  ipcMain.handle("host:copy-image", (event, raw: unknown) =>
    copyImageFromPage(raw, event.senderFrame?.url ?? "", uiOrigin(), {
      decode: (bytes) => nativeImage.createFromBuffer(Buffer.from(bytes.buffer, bytes.byteOffset, bytes.byteLength)),
      writePng: (png) => clipboard.write([new ClipboardItem({ "image/png": new Blob([new Uint8Array(png)], { type: "image/png" }) })]),
    }),
  );
  // Notifications and the badge (agentTeamsDesktop.showNotification …): only the bundled UI.
  const handleSite = (channel: string, fn: (arg: unknown) => unknown) =>
    ipcMain.handle(channel, (event: IpcMainInvokeEvent, arg: unknown) => {
      if (!isSameOrigin(event.senderFrame?.url ?? "", uiOrigin())) throw new Error("not allowed");
      return fn(arg);
    });
  handleSite("host:desktop-device-id", () => deviceId(deviceStore));
  handleSite("host:notify-show", (p) => validateNotificationPayload(p, uiOrigin()) && notifications.show(p));
  handleSite("host:notify-dismiss", (tag) => notifications.dismiss(tag));
  handleSite("host:notify-badge", (count) => setBadge(normalizeBadgeCount(count)));
  ipcMain.on("host:context-target", (event, raw: unknown) => {
    const target = validateContextTarget(raw, event.senderFrame?.url ?? "", uiOrigin());
    if (!target) {
      contextTargets.delete(event.sender);
      return;
    }
    contextTargets.set(event.sender, { target, frame: event.senderFrame, at: Date.now() });
  });
}

const UPDATE_ACTIONS: Record<UpdateAction, (url?: string) => void> = {
  install: installNow,
  openDownload: (url) => url && openInBrowser(url),
};

/** The menu's 检查更新…: checks right away and answers in a message box, leaving the page as it is. */
async function checkUpdatesFromMenu() {
  const r = await checkForUpdatesNow();
  const d = updateDialog(r, app.getVersion());
  const options = { type: d.type, message: d.message, detail: d.detail, buttons: d.buttons.map((b) => b.label), defaultId: 0, cancelId: d.buttons.length - 1 };
  const { response } = mainWindow ? await dialog.showMessageBox(mainWindow, options) : await dialog.showMessageBox(options);
  const action = d.buttons[response]?.action;
  if (action) UPDATE_ACTIONS[action](r.state === "available" ? r.url : undefined);
}

function setupMenu(ready?: string) {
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
    checkForUpdates: updatesEnabled(process.env) ? () => void checkUpdatesFromMenu() : undefined,
    updateReady: ready ? { version: ready, install: installNow } : undefined,
  });
  Menu.setApplicationMenu(Menu.buildFromTemplate(template));
}

/** Pushes the download status to the window's local pages (preload: agentTeamsHost.onUpdateStatus) and the menu. */
function onUpdateStatus(s: UpdateStatus) {
  mainWindow?.webContents.send("host:update-status", s);
  if (s.state === "downloaded") setupMenu(s.version);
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
    setupBundleProtocol();
    setupPermissions();
    setupHost();
    setupMenu();
    const link = findDeepLink(process.argv);
    const first = pendingUrl ?? (link && appOrigin ? deepLinkToUrl(link, uiOrigin()) : null);
    createMainWindow(first ?? resumeHere());
    if (updatesEnabled(process.env)) startAutoUpdate(onUpdateStatus);
  });
}

main();
