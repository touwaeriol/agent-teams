// host.js is a classic script: run the real file in a VM with fake Capacitor plugins.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import vm from "node:vm";

const source = readFileSync(new URL("../host.js", import.meta.url), "utf8");

/** Objects made inside the VM have its own prototypes; compare their JSON. */
const plain = (v) => JSON.parse(JSON.stringify(v));

/** A fake native plugin: records calls and lets the test fire its events. */
function plugin(methods = {}) {
  const calls = [];
  const listeners = {};
  const p = {
    calls,
    addListener: (event, fn) => (listeners[event] ??= []).push(fn),
    emit: (event, data) => (listeners[event] ?? []).forEach((fn) => fn(data)),
  };
  for (const [name, result] of Object.entries(methods)) {
    p[name] = (arg) => {
      calls.push(arg === undefined ? [name] : [name, plain(arg)]);
      return Promise.resolve(result);
    };
  }
  return p;
}

function load(plugins, store = {}, { platform = "android", pathname = "/index.html", search = "", hash = "", session = {}, dark, intervals = [], build = { version: "1.2.3" } } = {}) {
  const win = new EventTarget();
  const style = new Map();
  Object.assign(win, {
    innerWidth: 840,
    innerHeight: 900,
    Capacitor: { Plugins: plugins, getPlatform: () => platform },
    AgentTeamsServers: { normalizeState: (s) => ({ server: (s && s.server) || null }) },
    AgentTeamsBuild: build,
  });
  const replaced = [];
  const pushed = [];
  const docListeners = {};
  const events = [];
  win.addEventListener("agentteams:display", () => events.push(plain(win.agentTeamsHost.display())));
  const context = {
    window: win,
    document: {
      documentElement: { style: { setProperty: (k, v) => style.set(k, v) } },
      visibilityState: "visible",
      addEventListener: (event, fn) => (docListeners[event] ??= []).push(fn),
    },
    localStorage: { getItem: (k) => store[k] ?? null, setItem: (k, v) => (store[k] = v), removeItem: (k) => delete store[k] },
    sessionStorage: { getItem: (k) => session[k] ?? null, setItem: (k, v) => (session[k] = v) },
    history: { replaceState: (_s, _t, url) => pushed.push(url) },
    location: { pathname, search, hash, replace: (url) => replaced.push(url) },
    URLSearchParams,
    Event,
    setTimeout,
    clearTimeout,
    setInterval: (fn, ms) => intervals.push([fn, ms]),
  };
  if (dark) win.matchMedia = () => dark;
  vm.runInNewContext(source, context);
  const host = win.agentTeamsHost;
  /** The app goes to the background. */
  const hide = () => {
    context.document.visibilityState = "hidden";
    (docListeners.visibilitychange ?? []).forEach((fn) => fn());
  };
  return { host, win, display: () => plain(host.display()), events, style, store, session, replaced, pushed, hide };
}

const tick = () => new Promise((r) => setTimeout(r));

test("setTheme sets the status bar text: light on the dark theme", () => {
  const SystemBars = plugin({ setStyle: undefined });
  const { host } = load({ SystemBars });
  host.setTheme("dark");
  host.setTheme("light");
  assert.deepEqual(SystemBars.calls, [["setStyle", { style: "DARK" }], ["setStyle", { style: "LIGHT" }]]);
  assert.doesNotThrow(() => load({}).host.setTheme("dark"));
});

test("haptic maps the design's kinds onto Capacitor Haptics", async () => {
  const Haptics = plugin({ impact: undefined, notification: undefined, selectionStart: undefined, selectionChanged: undefined, selectionEnd: undefined });
  const { host } = load({ Haptics });
  for (const kind of ["light", "medium", "heavy", "success", "warning", "error", "unknown"]) host.haptic(kind);
  host.haptic("selection");
  await tick();
  assert.deepEqual(Haptics.calls, [
    ["impact", { style: "LIGHT" }],
    ["impact", { style: "MEDIUM" }],
    ["impact", { style: "HEAVY" }],
    ["notification", { type: "SUCCESS" }],
    ["notification", { type: "WARNING" }],
    ["notification", { type: "ERROR" }],
    ["selectionStart"],
    ["selectionChanged"],
    ["selectionEnd"],
  ]);
  assert.doesNotThrow(() => load({}).host.haptic("light"));
});

test("display reports the keyboard from the Keyboard plugin and fires on every change", () => {
  const Keyboard = plugin();
  const { display, events } = load({ Keyboard });
  assert.deepEqual(display(), { keyboard: { height: 0, overlays: false } });
  Keyboard.emit("keyboardWillShow", { keyboardHeight: 336.4 });
  Keyboard.emit("keyboardWillHide");
  assert.deepEqual(events, [{ keyboard: { height: 336, overlays: false } }, { keyboard: { height: 0, overlays: false } }]);
  assert.deepEqual(load({}).display(), {}, "no plugin: the page asks the browser");
});

test("on iOS (resize none) the keyboard covers the WebView instead of shrinking it", () => {
  const Keyboard = plugin();
  const { display, style } = load({ Keyboard }, {}, { platform: "ios" });
  Keyboard.emit("keyboardDidShow", { keyboardHeight: 291 });
  assert.deepEqual(display(), { keyboard: { height: 291, overlays: true } });
  assert.equal(style.get("--keyboard-inset"), "291px", "the connect page pads its content above the keyboard");
  Keyboard.emit("keyboardWillHide");
  assert.equal(style.get("--keyboard-inset"), "0px");
});

test("hiding the keyboard resets any stray window scroll offset to (0, 0)", () => {
  const Keyboard = plugin();
  const scrolls = [];
  const { win } = load({ Keyboard }, {}, { platform: "ios" });
  win.scrollX = 0;
  win.scrollY = 48;
  win.scrollTo = (x, y) => {
    scrolls.push([x, y]);
    win.scrollX = x;
    win.scrollY = y;
  };
  Keyboard.emit("keyboardDidShow", { keyboardHeight: 291 });
  assert.deepEqual(scrolls, [], "while the keyboard is up, scroll position is left alone");
  Keyboard.emit("keyboardDidHide", { keyboardHeight: 0 });
  assert.deepEqual(scrolls, [[0, 0]]);
  Keyboard.emit("keyboardDidHide", { keyboardHeight: 0 });
  assert.deepEqual(scrolls, [[0, 0]], "already at (0, 0): no redundant scrollTo");
});

test("on Android the WebView shrinks above the keyboard: no extra inset", () => {
  const Keyboard = plugin();
  const { style } = load({ Keyboard });
  Keyboard.emit("keyboardDidShow", { keyboardHeight: 300 });
  assert.equal(style.get("--keyboard-inset"), "0px");
});

test("the connect / settings / offline pages set the status bar from the system appearance", () => {
  const dark = Object.assign(new EventTarget(), { matches: true });
  const SystemBars = plugin({ setStyle: undefined });
  load({ SystemBars }, {}, { pathname: "/connect.html", dark });
  dark.matches = false;
  dark.dispatchEvent(new Event("change"));
  assert.deepEqual(SystemBars.calls, [["setStyle", { style: "DARK" }], ["setStyle", { style: "LIGHT" }]]);

  const spa = plugin({ setStyle: undefined });
  load({ SystemBars: spa }, {}, { pathname: "/index.html", dark });
  assert.deepEqual(spa.calls, [], "the SPA sets its own theme");
});

test("Android: font scale goes to --fs (and is remembered), the fold becomes two viewport segments", async () => {
  const fold = { left: 410, top: 0, right: 430, bottom: 900, vertical: true, separating: true, halfOpened: false };
  const AgentTeamsDisplay = plugin({ get: { fontScale: 1.3, fold: null } });
  const { display, events, style, store } = load({ AgentTeamsDisplay }, { "agentTeams.fs": "1.15" });
  assert.equal(style.get("--fs"), "1.15", "the last scale paints before the plugin answers");
  await tick();
  assert.equal(style.get("--fs"), "1.3");
  assert.equal(store["agentTeams.fs"], "1.3");
  assert.deepEqual(events.at(-1), { segments: [], posture: "continuous" });

  AgentTeamsDisplay.emit("change", { fontScale: 1.3, fold });
  assert.deepEqual(display().segments, [
    { x: 0, y: 0, width: 410, height: 900 },
    { x: 430, y: 0, width: 410, height: 900 },
  ]);
  AgentTeamsDisplay.emit("change", { fontScale: 1.3, fold: { left: 0, top: 440, right: 840, bottom: 460, vertical: false, separating: true, halfOpened: true } });
  assert.deepEqual(display(), {
    segments: [
      { x: 0, y: 0, width: 840, height: 440 },
      { x: 0, y: 460, width: 840, height: 440 },
    ],
    posture: "folded",
  });
  AgentTeamsDisplay.emit("change", { fontScale: 1, fold: { ...fold, separating: false } });
  assert.deepEqual(display().segments, [], "a flat fold without a hinge does not split the window");
  assert.equal(style.get("--fs"), "1");
});

test("onBackButton subscribes to @capacitor/app's backButton until removed; exitApp quits", async () => {
  const App = plugin({ exitApp: undefined });
  let removed = 0;
  App.addListener = (event, fn) => {
    App.calls.push(["addListener", event]);
    App.fn = fn;
    return Promise.resolve({ remove: () => (removed++, Promise.resolve()) });
  };
  const { host } = load({ App });
  let presses = 0;
  const stop = host.onBackButton(() => presses++);
  App.fn();
  assert.equal(presses, 1);
  stop();
  await tick();
  assert.equal(removed, 1);
  host.exitApp();
  assert.deepEqual(App.calls, [["addListener", "backButton"], ["exitApp"]]);
  // Without the plugin (a browser, an old shell) both do nothing.
  const bare = load({}).host;
  assert.doesNotThrow(() => bare.onBackButton(() => {})());
  assert.doesNotThrow(() => bare.exitApp());
});

test("pushStatus reports support, normalized permission, and apnsEnv", async () => {
  assert.deepEqual(plain(await load({}).host.pushStatus()), { supported: false, permission: "denied" });

  const PushNotifications = plugin({ checkPermissions: { receive: "prompt-with-rationale" } });
  const AgentTeamsPush = plugin({ getEnvironment: { apnsEnv: "sandbox" } });
  const { host } = load({ PushNotifications, AgentTeamsPush }, {}, { platform: "ios" });
  assert.deepEqual(plain(await host.pushStatus()), {
    supported: true,
    permission: "prompt",
    apnsEnv: "sandbox",
  });

  const granted = plugin({ checkPermissions: { receive: "granted" }, register: undefined });
  assert.deepEqual(plain(await load({ PushNotifications: granted }).host.pushStatus()), {
    supported: true,
    permission: "granted",
    apnsEnv: "production",
  });

  const denied = plugin({ checkPermissions: { receive: "denied" } });
  assert.deepEqual(plain(await load({ PushNotifications: denied }).host.pushStatus()), {
    supported: true,
    permission: "denied",
    apnsEnv: "production",
  });
});

test("requestPushPermission prompts when needed, registers APNs, and handles denial or error", async () => {
  const PushNotifications = plugin({
    checkPermissions: { receive: "prompt" },
    requestPermissions: { receive: "granted" },
  });
  PushNotifications.register = () => {
    PushNotifications.calls.push(["register"]);
    setTimeout(() => PushNotifications.emit("registration", { value: "APNS_HEX_TOKEN" }), 5);
    return Promise.resolve();
  };
  const AgentTeamsPush = plugin({ getEnvironment: { apnsEnv: "sandbox" } });
  const { host } = load({ PushNotifications, AgentTeamsPush }, {}, { platform: "ios" });
  await tick();
  PushNotifications.calls.length = 0;

  assert.deepEqual(plain(await host.requestPushPermission()), {
    permission: "granted",
    token: "APNS_HEX_TOKEN",
    apnsEnv: "sandbox",
  });
  assert.deepEqual(PushNotifications.calls, [["checkPermissions"], ["requestPermissions"], ["register"]]);

  // Denied permission does not register.
  const denied = plugin({
    checkPermissions: { receive: "prompt-with-rationale" },
    requestPermissions: { receive: "denied" },
    register: undefined,
  });
  const deniedHost = load({ PushNotifications: denied }).host;
  await tick();
  denied.calls.length = 0;
  assert.deepEqual(plain(await deniedHost.requestPushPermission()), {
    permission: "denied",
  });
  assert.deepEqual(denied.calls, [["checkPermissions"], ["requestPermissions"]]);

  // Registration failure resolves with permission granted and error string.
  const failing = plugin({ checkPermissions: { receive: "granted" } });
  failing.register = () => {
    failing.calls.push(["register"]);
    failing.emit("registrationError", { error: "aps-environment missing" });
    return Promise.resolve();
  };
  const failHost = load({ PushNotifications: failing }).host;
  await tick();
  assert.deepEqual(plain(await failHost.requestPushPermission()), {
    permission: "granted",
    error: "aps-environment missing",
  });
});

test("onPushToken refreshes quietly on startup when granted and replays cached token asynchronously", async () => {
  const PushNotifications = plugin({ checkPermissions: { receive: "granted" } });
  PushNotifications.register = () => {
    PushNotifications.calls.push(["register"]);
    PushNotifications.emit("registration", { value: "TOKEN_INITIAL" });
    return Promise.resolve();
  };
  const AgentTeamsPush = plugin({ getEnvironment: { apnsEnv: "production" } });
  const { host } = load({ PushNotifications, AgentTeamsPush }, {}, { platform: "ios" });

  await tick();
  assert.deepEqual(PushNotifications.calls, [["checkPermissions"], ["register"]], "auto-registers on startup without prompting");

  const received = [];
  const stop = host.onPushToken((info) => received.push(plain(info)));
  assert.deepEqual(received, [], "cached token delivery is asynchronous");
  await tick();
  assert.deepEqual(received, [{ token: "TOKEN_INITIAL", apnsEnv: "production" }]);

  PushNotifications.emit("registration", { value: "TOKEN_REFRESHED" });
  await tick();
  assert.deepEqual(received, [
    { token: "TOKEN_INITIAL", apnsEnv: "production" },
    { token: "TOKEN_REFRESHED", apnsEnv: "production" },
  ]);

  stop();
  PushNotifications.emit("registration", { value: "TOKEN_AFTER_STOP" });
  await tick();
  assert.equal(received.length, 2);
});

test("iOS push registration carries bundleId from native AgentTeamsPush or AgentTeamsBuild.appId (Global and CN editions)", async () => {
  const makePn = (tok) => {
    const pn = plugin({ checkPermissions: { receive: "granted" } });
    pn.register = () => {
      pn.calls.push(["register"]);
      pn.emit("registration", { value: tok });
      return Promise.resolve();
    };
    return pn;
  };

  // Native plugin bundleId takes precedence over build-info.
  const cnPn = makePn("CN_TOKEN");
  const cnPush = plugin({ getEnvironment: { apnsEnv: "production", bundleId: "ai.prophey.agentteams.cn" } });
  const cn = load({ PushNotifications: cnPn, AgentTeamsPush: cnPush }, {}, {
    platform: "ios",
    build: { version: "2.2.0", edition: "global", appId: "ai.prophey.agentteams" },
  });
  await tick();
  assert.deepEqual(plain(await cn.host.pushStatus()), {
    supported: true,
    permission: "granted",
    apnsEnv: "production",
    bundleId: "ai.prophey.agentteams.cn",
  });
  const cnTokens = [];
  cn.host.onPushToken((info) => cnTokens.push(plain(info)));
  await tick();
  assert.deepEqual(cnTokens, [{ token: "CN_TOKEN", apnsEnv: "production", bundleId: "ai.prophey.agentteams.cn" }]);
  assert.deepEqual(plain(await cn.host.requestPushPermission()), {
    permission: "granted",
    token: "CN_TOKEN",
    apnsEnv: "production",
    bundleId: "ai.prophey.agentteams.cn",
  });

  // Fallback to AgentTeamsBuild.appId when the native plugin reports only apnsEnv.
  const globalPn = makePn("GLOBAL_TOKEN");
  const globalPush = plugin({ getEnvironment: { apnsEnv: "sandbox" } });
  const global = load({ PushNotifications: globalPn, AgentTeamsPush: globalPush }, {}, {
    platform: "ios",
    build: { version: "2.2.0", edition: "global", appId: "ai.prophey.agentteams" },
  });
  await tick();
  assert.deepEqual(plain(await global.host.requestPushPermission()), {
    permission: "granted",
    token: "GLOBAL_TOKEN",
    apnsEnv: "sandbox",
    bundleId: "ai.prophey.agentteams",
  });
});

test("onNotificationOpen buffers cold-start taps, routes live taps, and rejects unsafe external URLs", () => {
  const PushNotifications = plugin({ checkPermissions: { receive: "prompt" } });
  const { host } = load({ PushNotifications }, {}, { platform: "ios" });

  // Unsafe URLs before subscribe must be ignored.
  for (const bad of ["//evil.com/pwn", "/\\evil.com", "https://evil.com/pwn", "javascript:alert(1)", "", null]) {
    PushNotifications.emit("pushNotificationActionPerformed", { actionId: "tap", notification: { data: { url: bad } } });
  }
  // Cold-start tap before the Vue SPA mounts.
  PushNotifications.emit("pushNotificationActionPerformed", {
    actionId: "tap",
    notification: { data: { url: "/projects/7/threads/135" } },
  });

  const opened = [];
  const stop = host.onNotificationOpen((url) => opened.push(url));
  assert.deepEqual(opened, ["/projects/7/threads/135"], "flushes buffered cold-start URL immediately");

  // Second subscriber does not replay the consumed cold-start URL.
  const second = [];
  const stopSecond = host.onNotificationOpen((url) => second.push(url));
  assert.deepEqual(second, []);

  // Live taps route to active subscribers; unsafe URLs and dismiss actions are ignored.
  PushNotifications.emit("pushNotificationActionPerformed", { actionId: "dismiss", notification: { data: { url: "/ignored" } } });
  PushNotifications.emit("pushNotificationActionPerformed", { actionId: "tap", notification: { data: { url: "//evil.com" } } });
  PushNotifications.emit("pushNotificationActionPerformed", { actionId: "tap", notification: { data: { url: "/inbox" } } });
  assert.deepEqual(opened, ["/projects/7/threads/135", "/inbox"]);
  assert.deepEqual(second, ["/inbox"]);

  stop();
  stopSecond();
  PushNotifications.emit("pushNotificationActionPerformed", { actionId: "tap", notification: { data: { url: "/after-stop" } } });
  assert.deepEqual(opened, ["/projects/7/threads/135", "/inbox"]);
});

test("syncNotifications filters by data.tag, clears all on badge 0, and resets on sign-out or server switch", async () => {
  const delivered = [
    { id: "n1", data: { tag: "card:42", url: "/threads/1" } },
    { id: "n2", data: { tag: "card:99", url: "/threads/2" } },
  ];
  const PushNotifications = plugin({
    checkPermissions: { receive: "prompt" },
    getDeliveredNotifications: { notifications: delivered },
    removeDeliveredNotifications: undefined,
    removeAllDeliveredNotifications: undefined,
  });
  const AgentTeamsPush = plugin({ setBadge: undefined });
  const store = {
    "agentTeams.server": JSON.stringify({ server: "https://a.example" }),
    "agentTeams.auth": JSON.stringify({ server: "https://a.example", token: "tok-1", ticket: "" }),
  };
  const { host } = load({ PushNotifications, AgentTeamsPush }, store, { platform: "ios" });
  await tick();
  PushNotifications.calls.length = 0;

  // Dismiss a specific card tag and update badge count.
  await host.syncNotifications({ dismissTag: "card:42", badge: 3.8 });
  assert.deepEqual(PushNotifications.calls, [
    ["getDeliveredNotifications"],
    ["removeDeliveredNotifications", { notifications: [{ id: "n1", data: { tag: "card:42", url: "/threads/1" } }] }],
  ]);
  assert.deepEqual(AgentTeamsPush.calls, [["setBadge", { count: 3 }]]);

  // badge === 0 clears all delivered notifications and sets badge to 0.
  PushNotifications.calls.length = 0;
  AgentTeamsPush.calls.length = 0;
  await host.syncNotifications({ badge: 0 });
  assert.deepEqual(PushNotifications.calls, [["removeAllDeliveredNotifications"]]);
  assert.deepEqual(AgentTeamsPush.calls, [["setBadge", { count: 0 }]]);

  // Sign-out via setAuth(null) clears badge and delivered notifications; setting a valid token does not.
  PushNotifications.calls.length = 0;
  AgentTeamsPush.calls.length = 0;
  await host.setAuth({ token: "tok-2" });
  assert.deepEqual(PushNotifications.calls, []);
  assert.deepEqual(AgentTeamsPush.calls, []);
  await host.setAuth(null);
  assert.deepEqual(PushNotifications.calls, [["removeAllDeliveredNotifications"]]);
  assert.deepEqual(AgentTeamsPush.calls, [["setBadge", { count: 0 }]]);

  // Re-opening the same server keeps notifications; switching to a new server clears them.
  PushNotifications.calls.length = 0;
  AgentTeamsPush.calls.length = 0;
  await host.open("https://a.example");
  assert.deepEqual(PushNotifications.calls, []);
  assert.deepEqual(AgentTeamsPush.calls, []);
  await host.open("https://b.example");
  assert.deepEqual(PushNotifications.calls, [["removeAllDeliveredNotifications"]]);
  assert.deepEqual(AgentTeamsPush.calls, [["setBadge", { count: 0 }]]);
});

/** The Android update plugin: check() answers `release`, download/install record their calls. */
function updater(release, { install = { installing: true } } = {}) {
  const p = plugin({ download: undefined, status: { state: "idle" } });
  p.check = () => {
    p.calls.push(["check"]);
    return release instanceof Error ? Promise.reject(release) : Promise.resolve(release);
  };
  p.install = () => {
    p.calls.push(["install"]);
    return install instanceof Error ? Promise.reject(install) : Promise.resolve(install);
  };
  return p;
}

const NEWER = { version: "2.1.0", versionCode: 2001000, current: { version: "2.0.0", versionCode: 2000000 }, available: true };
const SAME = { version: "2.0.0", versionCode: 2000000, current: { version: "2.0.0", versionCode: 2000000 }, available: false };

test("iOS (no update plugin): updates come from the store and the update methods are absent", async () => {
  const store = {};
  assert.deepEqual(plain(await load({}, store, { platform: "ios" }).host.getInfo()), { version: "1.2.3", updates: "store" }, "the SPA has not reported its version yet");
  load({}, store, { platform: "ios" }).host.setWebVersion("2.1.0");
  const { host } = load({}, store, { platform: "ios", pathname: "/settings.html" });
  assert.deepEqual(plain(await host.getInfo()), { version: "1.2.3", webVersion: "2.1.0", updates: "store" }, "the settings page shows the SPA's version");
  assert.equal(host.checkForUpdates, undefined);
  assert.equal(host.onUpdateAvailable, undefined);
});

test("Android: getInfo says android with the download status; 检查更新 reports latest or starts the download", async () => {
  const AgentTeamsUpdate = updater(SAME);
  const { host } = load({ AgentTeamsUpdate }, { "agentTeams.webVersion": "2.1.0" }, { pathname: "/settings.html" });
  assert.deepEqual(plain(await host.getInfo()), { version: "1.2.3", webVersion: "2.1.0", updates: "android", status: { state: "idle" } });
  assert.deepEqual(plain(await host.checkForUpdates()), { state: "latest", version: "2.0.0" });
  assert.deepEqual(AgentTeamsUpdate.calls, [["status"], ["check"]], "the settings page does not check in the background");

  const newer = updater(NEWER);
  assert.deepEqual(plain(await load({ AgentTeamsUpdate: newer }, {}, { pathname: "/settings.html" }).host.checkForUpdates()), { state: "available", version: "2.1.0", downloading: true });
  assert.deepEqual(newer.calls, [["check"], ["download"]]);

  const offline = updater(new Error("HTTP 404"));
  assert.deepEqual(plain(await load({ AgentTeamsUpdate: offline }, {}, { pathname: "/settings.html" }).host.checkForUpdates()), { state: "error", message: "HTTP 404" });
});

test("Android: download status events reach onUpdateStatus with readable progress; a failed install becomes failed", async () => {
  const AgentTeamsUpdate = updater(NEWER, { install: new Error("no installer") });
  const { host } = load({ AgentTeamsUpdate }, {}, { pathname: "/settings.html" });
  const seen = [];
  host.onUpdateStatus((s) => seen.push(plain(s)));
  AgentTeamsUpdate.emit("status", { state: "downloading", version: "2.1.0", done: 5 * 1024 * 1024, total: 20 * 1024 * 1024 });
  AgentTeamsUpdate.emit("status", { state: "downloaded", version: "2.1.0" });
  await host.installUpdate();
  assert.deepEqual(seen, [
    { state: "downloading", version: "2.1.0", progress: { percent: 25, done: "5.0 MB", total: "20.0 MB" } },
    { state: "downloaded", version: "2.1.0" },
    { state: "failed", version: "2.1.0", message: "no installer" },
  ]);
});

test("Android: the SPA checks at start and every 6 hours, announces each new version once, and honours 自动更新", async () => {
  const intervals = [];
  const AgentTeamsUpdate = updater(NEWER);
  const { host } = load({ AgentTeamsUpdate }, {}, { intervals });
  await tick();
  assert.deepEqual(intervals.map(([, ms]) => ms), [6 * 60 * 60 * 1000]);
  const heard = [];
  const stop = host.onUpdateAvailable((u) => heard.push(plain(u)));
  assert.deepEqual(heard, [{ version: "2.1.0" }], "found before the SPA subscribed: replayed");
  await intervals[0][0]();
  assert.deepEqual(heard, [{ version: "2.1.0" }], "the same version is not announced again");
  stop();

  const store = {};
  const off = updater(NEWER);
  const quiet = load({ AgentTeamsUpdate: off }, store);
  await quiet.host.setSettings({ autoUpdate: false });
  assert.deepEqual(plain(await quiet.host.getSettings()), { autoUpdate: false });
  const later = updater(NEWER);
  load({ AgentTeamsUpdate: later }, store);
  await tick();
  assert.deepEqual(later.calls, [], "自动更新 off: no background check");
});

test("Android: refusing 安装未知应用 keeps the download and asks for the permission", async () => {
  const AgentTeamsUpdate = updater(NEWER, { install: { installing: false, reason: "permission" } });
  const { host } = load({ AgentTeamsUpdate }, {}, { pathname: "/settings.html" });
  const seen = [];
  host.onUpdateStatus((s) => seen.push(plain(s)));
  AgentTeamsUpdate.emit("status", { state: "downloaded", version: "2.1.0" });
  await host.installUpdate();
  assert.deepEqual(seen, [{ state: "downloaded", version: "2.1.0" }, { state: "downloaded", version: "2.1.0", needsPermission: true }]);
  const installing = updater(NEWER);
  const ok = load({ AgentTeamsUpdate: installing }, {}, { pathname: "/settings.html" });
  const quietSeen = [];
  ok.host.onUpdateStatus((s) => quietSeen.push(s));
  await ok.host.installUpdate();
  assert.deepEqual(quietSeen, [], "the installer opened: nothing to say");
});

test("showSettings opens 更新与版本, checking right away when asked", () => {
  const { host, replaced } = load({});
  host.showSettings();
  host.showSettings({ check: true });
  assert.deepEqual(replaced, ["/settings.html", "/settings.html?check=1"]);
});

const A = "https://a.example";
const onServer = (origin) => ({ "agentTeams.server": JSON.stringify({ server: origin }) });

test("返回 from 设置 or 更换服务器 goes back to the SPA page it left on the same server", async () => {
  const store = onServer(A);
  const thread = { pathname: "/projects/p1/threads/3", search: "?tab=files", hash: "#m42" };
  load({}, store, thread).host.showSettings({ check: true });
  const settings = load({}, store, { pathname: "/settings.html" });
  await settings.host.open(A);
  assert.deepEqual(settings.replaced, ["/projects/p1/threads/3?tab=files#m42"]);

  load({}, store, { pathname: "/projects/p2" }).host.showConnect();
  const connect = load({}, store, { pathname: "/connect.html", search: "?switch=1" });
  await connect.host.open(A);
  assert.deepEqual(connect.replaced, ["/projects/p2"]);
});

test("changing the server starts at its home and forgets the old page", async () => {
  const store = onServer(A);
  load({}, store, { pathname: "/projects/p1" }).host.showConnect();
  const connect = load({}, store, { pathname: "/connect.html", search: "?switch=1" });
  await connect.host.open("https://b.example");
  assert.deepEqual(connect.replaced, ["/"]);
  assert.equal(store["agentTeams.lastPage"], undefined);
});

test("a cold start at home opens the page left in the background; reloads and local pages do not", () => {
  const store = onServer(A);
  load({}, store, { pathname: "/projects/p1/threads/3" }).hide();
  const cold = load({}, store, { pathname: "/" });
  assert.deepEqual(cold.pushed, ["/projects/p1/threads/3"]);
  // A reload in the same WebView session (language switch, stale chunk) stays where it is.
  assert.deepEqual(load({}, store, { pathname: "/", session: cold.session }).pushed, []);
  // Another server's saved page is not used.
  assert.deepEqual(load({}, onServer("https://b.example"), { pathname: "/" }).pushed, []);
  // Hiding a local page saves nothing.
  const empty = onServer(A);
  load({}, empty, { pathname: "/settings.html" }).hide();
  assert.equal(empty["agentTeams.lastPage"], undefined);
});
