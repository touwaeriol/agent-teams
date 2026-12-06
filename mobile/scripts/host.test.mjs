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

function load(plugins, store = {}, { platform = "android", pathname = "/index.html", dark } = {}) {
  const win = new EventTarget();
  const style = new Map();
  Object.assign(win, {
    innerWidth: 840,
    innerHeight: 900,
    Capacitor: { Plugins: plugins, getPlatform: () => platform },
    AgentTeamsServers: { normalizeState: () => ({ server: null }) },
    AgentTeamsBuild: { version: "1.2.3" },
  });
  const events = [];
  win.addEventListener("agentteams:display", () => events.push(plain(win.agentTeamsHost.display())));
  const context = {
    window: win,
    document: { documentElement: { style: { setProperty: (k, v) => style.set(k, v) } } },
    localStorage: { getItem: (k) => store[k] ?? null, setItem: (k, v) => (store[k] = v), removeItem: (k) => delete store[k] },
    location: { pathname, search: "", replace() {} },
    URLSearchParams,
    Event,
  };
  if (dark) win.matchMedia = () => dark;
  vm.runInNewContext(source, context);
  const host = win.agentTeamsHost;
  return { host, win, display: () => plain(host.display()), events, style, store };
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
