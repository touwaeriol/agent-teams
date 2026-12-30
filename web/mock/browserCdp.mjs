// The mock's live view over a real Chrome (MOCK_CDP): each tab a page of it, shown by screencast. Not the server's relay, just
// enough of docs/v2/browser.md §7 to try the page's side with real input.
const targets = new Map(); // mock tab id → { sessionId, targetId }
let link;

async function connect(cdp) {
  const { webSocketDebuggerUrl } = await (await fetch(`${cdp}/json/version`)).json();
  const ws = new WebSocket(webSocketDebuggerUrl);
  await new Promise((resolve, reject) => ((ws.onopen = resolve), (ws.onerror = reject)));
  const calls = new Map();
  const listeners = new Set();
  let id = 0;
  ws.onmessage = ({ data }) => {
    const m = JSON.parse(data);
    if (m.id) return calls.get(m.id)?.(m.result ?? {}), calls.delete(m.id);
    listeners.forEach((fn) => fn(m));
  };
  return {
    send: (method, params = {}, sessionId) => new Promise((resolve) => (calls.set(++id, resolve), ws.send(JSON.stringify({ id, method, params, sessionId })))),
    on: (fn) => (listeners.add(fn), () => listeners.delete(fn)),
  };
}

async function target(cdp, tab, setup, site) {
  if (targets.has(tab.id)) return targets.get(tab.id);
  const { targetId } = await cdp.send("Target.createTarget", { url: tab.page ? site + tab.page : "about:blank" });
  const { sessionId } = await cdp.send("Target.attachToTarget", { targetId, flatten: true });
  const own = { targetId, sessionId };
  targets.set(tab.id, own);
  await cdp.send("Page.enable", {}, sessionId);
  await cdp.send("Runtime.enable", {}, sessionId);
  await cdp.send("Emulation.setDeviceMetricsOverride", { width: setup.width, height: setup.height, deviceScaleFactor: 1, mobile: setup.device === "phone" }, sessionId);
  await cdp.send("Emulation.setFocusEmulationEnabled", { enabled: true }, sessionId);
  return own;
}

const KEYS = { down: "keyDown", up: "keyUp" };
const MOUSE = { move: "mouseMoved", down: "mousePressed", up: "mouseReleased" };
const TEXT = { Enter: "\r", Tab: "\t" };

export async function openTarget({ cdp: address, tab, setup, site, say, picture }) {
  const cdp = await (link ??= connect(address));
  const { sessionId } = await target(cdp, tab, setup, site);
  const send = (method, params) => cdp.send(method, params, sessionId);
  const outside = (url) => (url.startsWith(site) ? `https://${url.slice(site.length)}` : url);
  async function state(loading = false) {
    const [{ result }, h] = await Promise.all([send("Runtime.evaluate", { expression: "document.title" }), send("Page.getNavigationHistory")]);
    const url = h.entries?.[h.currentIndex]?.url ?? "about:blank";
    say({ url: outside(url), title: result?.value ?? "", loading, can_back: h.currentIndex > 0, can_forward: h.currentIndex < (h.entries?.length ?? 0) - 1 });
  }
  const on = {
    "Page.screencastFrame": (p) => {
      const m = p.metadata;
      const jpeg = Buffer.from(p.data, "base64");
      picture(jpeg, { ...sizeOf(jpeg), deviceWidth: m.deviceWidth, deviceHeight: m.deviceHeight, offsetTop: m.offsetTop });
      void send("Page.screencastFrameAck", { sessionId: p.sessionId });
    },
    "Page.frameStartedLoading": () => state(true),
    "Page.loadEventFired": () => state(),
    "Page.navigatedWithinDocument": () => state(),
  };
  const stop = cdp.on((m) => m.sessionId === sessionId && on[m.method]?.(m.params));
  const cast = (maxWidth, maxHeight) => send("Page.startScreencast", { format: "jpeg", quality: 70, maxWidth, maxHeight });
  await cast(setup.width, setup.height);
  await state();
  const move = async (by) => {
    const h = await send("Page.getNavigationHistory");
    const entry = h.entries[h.currentIndex + by];
    if (entry) await send("Page.navigateToHistoryEntry", { entryId: entry.id });
  };
  const INPUT = {
    mouse: (m) => send("Input.dispatchMouseEvent", { type: MOUSE[m.action], x: m.x, y: m.y, button: m.button ?? "none", clickCount: m.clicks ?? 0, modifiers: m.modifiers }),
    wheel: (m) => send("Input.dispatchMouseEvent", { type: "mouseWheel", x: m.x, y: m.y, deltaX: m.dx, deltaY: m.dy, modifiers: m.modifiers }),
    key: (m) => {
      const text = m.action === "down" && !(m.modifiers & 7) ? (TEXT[m.key] ?? ([...m.key].length === 1 ? m.key : undefined)) : undefined;
      return send("Input.dispatchKeyEvent", { type: KEYS[m.action], key: m.key, code: m.code, windowsVirtualKeyCode: m.key_code, modifiers: m.modifiers, text });
    },
    text: (m) => send("Input.insertText", { text: m.text }),
    navigate: (m) => send("Page.navigate", { url: m.url.includes(".example") ? site + m.url.replace(/^https?:\/\//, "") : m.url }),
    back: () => move(-1),
    forward: () => move(1),
    reload: () => send("Page.reload"),
    size: async (m) => (await send("Page.stopScreencast"), cast(Math.min(m.width, setup.width * 2), Math.min(m.height, setup.height * 2))),
  };
  return { input: (m) => void INPUT[m.type]?.(m), leave: () => (stop(), void send("Page.stopScreencast")) };
}

/** A JPEG's size, from its start-of-frame segment. */
function sizeOf(b) {
  for (let i = 2; i < b.length; ) {
    const marker = b[i + 1];
    if (marker >= 0xc0 && marker <= 0xc3) return { height: b.readUInt16BE(i + 5), width: b.readUInt16BE(i + 7) };
    i += 2 + b.readUInt16BE(i + 2);
  }
  return { width: 1, height: 1 };
}
