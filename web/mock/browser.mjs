// The employees' browsers (docs/v2/browser.md §6, §7): #14 with the project's browser, an incognito one and a phone-like one
// of its own, the session s1 with its own. MOCK_BROWSER=off: a console without a browser service.
// The pictures are a real Chrome's when MOCK_CDP names one (http://127.0.0.1:9222), which then also takes the clicks and keys;
// else one still picture. POST /api/mock/browser-help {tab, what} makes an employee ask for help; POST /api/mock/browser
// {id, phase?, closed?} changes a browser's phase or drops its open views.
import { WebSocketServer } from "ws"; // comes with jsdom
import { openTarget } from "./browserCdp.mjs";

const PROTOCOL = "agent-teams-browser";
const ASKS = {
  login: "请登录访问统计：登录过期了，登录后我接着导出近 30 天的来源。",
  captcha: "网站弹出了验证码，我过不去，请你点一下。",
  confirm: "要删掉 2 条指向旧服务器的解析，删了不能恢复，请你确认。",
  other: "页面要选一个团队，我不确定选哪个，请你选一下。",
};
const setup = { language: "", timezone: "", device: "desktop", width: 1280, height: 800, proxy: "" };
const STILL = Buffer.from("/9j/4AAQSkZJRgABAQEASABIAAD/2wBDAP//////////////////////////////////////////////////////////////////////////////////////wAALCAABAAEBAREA/8QAFAABAAAAAAAAAAAAAAAAAAAAA//EABQQAQAAAAAAAAAAAAAAAAAAAAD/2gAIAQEAAD8AN//Z", "base64");

/** width, height: the picture's pixels; the page is as large unless said. */
function frame(jpeg, { width, height, deviceWidth = width, deviceHeight = height, offsetTop = 0 }) {
  const head = Buffer.alloc(24);
  head.writeUInt8(1, 0);
  head.writeUInt8(1, 1);
  head.writeUInt16BE(width, 4);
  head.writeUInt16BE(height, 6);
  [deviceWidth, deviceHeight, offsetTop, 1].forEach((v, i) => head.writeFloatBE(v, 8 + 4 * i));
  return Buffer.concat([head, jpeg]);
}

export function browserMock({ state, json, fail, body, emit, now, ago, threadById, pidOf, port }) {
  const off = process.env.MOCK_BROWSER === "off";
  const cdp = process.env.MOCK_CDP;
  let made = 0;
  const tab = (id, cid, who, role_title, page, title, doing, busy = false) => ({ id, cid, who, role_title, page, title, url: `https://${page}`, doing, busy, asking: null });
  const browser = (id, kind, conversation_id, tabs, own = {}) => ({ id, kind, conversation_id, name: "", phase: "live", error: "", setup: { ...setup, ...own }, external: false, last_used_at: ago(1), created_at: ago(30), tabs });
  let browsers = [
    browser("br_p", "project", null, [
      tab("T1", "t14", "lead-14", "组长", "preview.console.example.com/", "小队指挥台", "停在落地页预览"),
      tab("T2", "t14", "a1", "开发", "pilot.example/zh/plans", "Pilot 团队版", "正在对比第二家的套餐和限制", true),
      tab("T3", "t14", "a3", "测试", "stats.example.com/login", "登录 · 数览统计", "正在核对近 30 天的访问来源", true),
      tab("T9", "t15", "a1", "开发", "dns.example.net/zones", "域名解析", "正在核对域名解析", true),
    ]),
    browser("br_i", "incognito", "t14", [tab("T4", "t14", "a4", "测试", "preview.console.example.com/", "小队指挥台", "正在检查首屏按钮和分享图", true)]),
    browser("br_t", "task", "t14", [tab("T5", "t14", "a4", "测试", "preview.console.example.com/", "指揮センター", "已经看完日语手机版")], { language: "ja-JP", timezone: "Asia/Tokyo", device: "phone", width: 390, height: 844 }),
    browser("br_s", "session", "ts1", [tab("T6", "ts1", "dev-1", "开发", "stats.example.com/login", "登录", "正在走一遍登录", true)]),
  ];
  const settings = { default: "project", external_saved: false, external_saved_at: null, sites: [{ site: "stats.example.com", signed_in_at: ago(60 * 24 * 12) }, { site: "ads.example.net", signed_in_at: ago(60 * 5) }] };
  const views = new Map(); // tab id → open sockets
  const byId = (id) => browsers.find((b) => b.id === id);
  const tabById = (id) => browsers.flatMap((b) => b.tabs).find((t) => t.id === id);
  const visible = (b, cid) => ({ ...b, tabs: b.tabs.filter((t) => t.cid === cid).map(({ cid: _cid, page: _page, ...t }) => t) });
  const listOf = (cid) => (threadById(cid)?.project_id === "s1" || cid === "ts1" ? browsers.filter((b) => b.conversation_id === cid) : browsers.filter((b) => b.kind === "project" || b.conversation_id === cid)).map((b) => visible(b, cid));
  const changed = (cid) => emit("browser", cid ? { conversation_id: cid } : {}, cid ? pidOf(cid) : "p1");
  const closeViews = (tabs, code) => tabs.flatMap((t) => [...(views.get(t.id) ?? [])]).forEach((ws) => (ws.send(JSON.stringify({ type: "closed", code })), ws.close()));
  const phase = (b, p, ms) => setTimeout(() => ((b.phase = p), changed()), ms);

  function help({ tab: id, what = "login" }) {
    const t = tabById(id);
    const b = browsers.find((x) => x.tabs.includes(t));
    const thread = threadById(t.cid);
    const q = { id: `qb${++made}_${Date.now()}`, conversation_id: t.cid, thread_no: thread.no, asker: t.who, task_id: null, audience: "user", kind: "question", text: ASKS[what], options: [], blocking: true, answer: null, status: "open",
      detail: { browser: { browser_id: b.id, target_id: t.id, what } }, decided_by: null, created_at: now(), answered_at: null };
    (state.questions[t.cid] ??= []).push(q);
    thread.counts.waiting += 1;
    Object.assign(t, { busy: false, asking: { question_id: q.id, what, reason: q.text } });
    const pid = pidOf(t.cid);
    emit("question", { thread_no: q.thread_no, question: q }, pid);
    changed(t.cid);
    emit("project", { project_id: pid, op: "waiting" }, "user");
    return q;
  }

  const needs = (fn) => (req, res, m, url) => (off ? fail(res, 503, "浏览器服务没有启用，或暂时连不上", "browser_unavailable") : fn(req, res, m, url));
  const routes = [
    ["GET", /^\/api\/conversations\/([^/]+)\/browsers$/, (req, res, [cid]) => json(res, 200, { default: cid === "ts1" ? "session" : settings.default, browsers: listOf(cid) })],
    ["POST", /^\/api\/conversations\/([^/]+)\/browsers$/, async (req, res, [cid]) => {
      const b = await body(req);
      const made1 = { ...browser(`br_${++made}`, b.kind, cid, [], b.setup), phase: "starting" };
      browsers.push(made1);
      phase(made1, "live", 1200);
      json(res, 201, visible(made1, cid));
    }],
    ["POST", /^\/api\/browsers\/([^/]+)\/open$/, (req, res, [id]) => {
      const b = byId(id);
      Object.assign(b, { phase: "starting", error: "" });
      phase(b, "live", 1200);
      json(res, 200, visible(b, b.conversation_id ?? "t14"));
    }],
    ["DELETE", /^\/api\/browsers\/([^/]+)$/, (req, res, [id]) => {
      closeViews(byId(id).tabs, "browser_closed");
      browsers = browsers.filter((b) => b.id !== id);
      json(res, 204);
    }],
    ["POST", /^\/api\/browsers\/([^/]+)\/tabs$/, async (req, res, [id]) => {
      const { conversation_id } = await body(req);
      const t = { ...tab(`U${++made}`, conversation_id, "", "", "", "", ""), url: "about:blank" };
      byId(id).tabs.push(t);
      json(res, 201, visible(byId(id), conversation_id).tabs.at(-1));
    }],
    ["DELETE", /^\/api\/browsers\/([^/]+)\/tabs\/([^/]+)$/, (req, res, [id, tid]) => {
      const b = byId(id);
      closeViews(b.tabs.filter((t) => t.id === tid), "tab_closed");
      b.tabs = b.tabs.filter((t) => t.id !== tid);
      json(res, 204);
    }],
    ["GET", /^\/api\/projects\/([^/]+)\/browser$/, (req, res) => json(res, 200, settings)],
    ["PUT", /^\/api\/projects\/([^/]+)\/browser$/, async (req, res) => {
      const b = await body(req);
      if (b.default) settings.default = b.default;
      if (b.external_url !== undefined) Object.assign(settings, { external_saved: Boolean(b.external_url), external_saved_at: b.external_url ? now() : null });
      json(res, 200, settings);
    }],
    ["POST", /^\/api\/projects\/([^/]+)\/browser\/test$/, async (req, res) => {
      const ok = !(await body(req)).external_url.includes("bad");
      setTimeout(() => json(res, 200, ok ? { ok, browser: "Chrome 143", error: "" } : { ok, browser: "", error: "连不上：地址没有响应" }), 400);
    }],
    ["DELETE", /^\/api\/projects\/([^/]+)\/browser\/sites(?:\/([^/]+))?$/, (req, res, [, site]) => {
      settings.sites = site ? settings.sites.filter((s) => s.site !== decodeURIComponent(site)) : [];
      json(res, 204);
    }],
    ["POST", /^\/api\/mock\/browser-help$/, async (req, res) => json(res, 200, help(await body(req)))],
    ["POST", /^\/api\/mock\/browser$/, async (req, res) => {
      const { id, closed, drop, ...change } = await body(req);
      const b = byId(id);
      Object.assign(b, change);
      if (closed) closeViews(b.tabs, "browser_closed");
      if (drop) b.tabs.flatMap((t) => [...(views.get(t.id) ?? [])]).forEach((ws) => ws.terminate());
      changed();
      json(res, 200, b);
    }],
  ].map(([m, re, fn]) => [m, re, needs(fn)]);

  /** The employee goes on once its question is answered. */
  function answered(q) {
    const t = q.detail?.browser && tabById(q.detail.browser.target_id);
    if (!t) return;
    Object.assign(t, { asking: null, busy: true });
    changed(t.cid);
  }

  const wss = new WebSocketServer({ noServer: true, handleProtocols: () => PROTOCOL });
  async function view(ws, t, b) {
    views.set(t.id, (views.get(t.id) ?? new Set()).add(ws));
    ws.on("close", () => views.get(t.id)?.delete(ws));
    const say = (s) => {
      Object.assign(t, { title: s.title, url: s.url });
      if (ws.readyState === 1) ws.send(JSON.stringify({ type: "state", ...s }));
    };
    const picture = (jpeg, size) => ws.readyState === 1 && ws.send(frame(jpeg, size));
    if (!cdp) {
      say({ url: t.url, title: t.title });
      return picture(STILL, { width: b.setup.width, height: b.setup.height });
    }
    const early = [];
    ws.on("message", (m) => early.push(m));
    const target = await openTarget({ cdp, tab: t, setup: b.setup, site: `http://127.0.0.1:${port}/mock-site/`, say, picture });
    const take = (m) => target.input(JSON.parse(String(m)));
    ws.removeAllListeners("message");
    early.forEach(take);
    ws.on("message", take);
    ws.on("close", target.leave);
  }
  /** The live view's WebSocket (server "upgrade"); false for any other address. */
  function upgrade(req, socket, head) {
    const [, id, tid] = /^\/api\/browsers\/([^/]+)\/tabs\/([^/]+)\/view$/.exec(req.url) ?? [];
    if (!id) return false;
    const b = byId(id);
    const t = b?.tabs.find((x) => x.id === tid);
    if (off || !t || b.phase !== "live" || !/csrf\.csrf-mock/.test(req.headers["sec-websocket-protocol"] ?? "")) return socket.end("HTTP/1.1 409 Conflict\r\n\r\n"), true;
    wss.handleUpgrade(req, socket, head, (ws) => void view(ws, t, b));
    return true;
  }
  return { routes, answered, upgrade };
}
