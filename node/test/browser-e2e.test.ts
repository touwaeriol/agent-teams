// End to end with the real programs: agent-browser (installed on first use through the wrapper) → the
// daemon's local address → a fake console → a real Chrome whose localhost comes back through
// browser.dial. Skipped unless AT_E2E_CHROME names a Chrome / Chromium binary; downloads agent-browser
// (25 MB) unless AT_E2E_TOOLS names a directory that has it.
import { execFile, spawn } from "node:child_process";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { createServer, request, type Server } from "node:http";
import type { AddressInfo } from "node:net";
import { join } from "node:path";
import type { Duplex } from "node:stream";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { createWebSocketStream, WebSocket } from "ws";
import { claudeOpen, startHarness, type Harness } from "./helpers/daemon.js";

const CHROME = process.env.AT_E2E_CHROME ?? "";
const HOST = "n7f3a.localhost";
const ROOT = join(import.meta.dirname, "..");

describe.skipIf(!CHROME)("agent-browser through the daemon", () => {
  let h: Harness;
  let env: Record<string, string>;
  let cwd: string;
  let page: number;
  const cleanup: Array<() => unknown> = [];

  const listen = async (s: Server): Promise<number> => {
    await new Promise<void>((r) => s.listen(0, "127.0.0.1", () => r()));
    cleanup.push(() => (s.closeAllConnections(), s.close()));
    return (s.address() as AddressInfo).port;
  };

  /** What the console's proxy does: <host_label>.localhost:<port> is that port on the session's node. */
  async function localhostProxy(): Promise<number> {
    const waiting = new Map<string, (d: Duplex) => void>();
    let n = 0;
    h.console.browser.onStream = (ws, id) => waiting.get(id)!(createWebSocketStream(ws));
    return listen(createServer(async (req, res) => {
      const url = new URL(req.url!);
      const stream_id = `bst_${String(++n).padStart(16, "0")}`;
      const stream = await new Promise<Duplex>((resolve) => {
        waiting.set(stream_id, resolve);
        h.console.unreliable("browser.dial", { stream_id, session_id: "s_E1", port: Number(url.port) });
      });
      const up = request({ path: url.pathname, method: req.method, headers: { ...req.headers, host: `localhost:${url.port}`, connection: "close" }, createConnection: () => stream }, (r) => {
        res.writeHead(r.statusCode!, r.headers);
        r.pipe(res);
      });
      up.on("error", () => res.destroy());
      req.pipe(up);
    }));
  }

  /** Starts Chrome behind the proxy and puts its browser-level endpoint behind the fake console's /cdp. */
  async function startChrome(proxyPort: number): Promise<void> {
    const files = join(h.dir, "container");
    mkdirSync(files);
    const chrome = spawn(CHROME, ["--headless=new", "--no-sandbox", "--disable-dev-shm-usage", "--remote-debugging-port=0", `--user-data-dir=${join(h.dir, "chrome")}`, `--proxy-server=http://127.0.0.1:${proxyPort}`, "--proxy-bypass-list=<-loopback>", "about:blank"], { stdio: ["ignore", "ignore", "pipe"] });
    cleanup.push(() => new Promise((r) => (chrome.once("exit", r), chrome.kill("SIGKILL"))));
    const target = await new Promise<string>((resolve) => {
      let err = "";
      chrome.stderr.on("data", (d) => {
        const m = /DevTools listening on (ws:\S+)/.exec((err += d));
        if (m) resolve(m[1]!);
      });
    });
    const fake = h.console.browser;
    fake.storeUpload = (n) => {
      const path = join(files, `upload-${n}-${fake.uploads[n - 1]!.name}`);
      writeFileSync(path, fake.uploads[n - 1]!.body);
      return path;
    };
    fake.onCdp = () => undefined;
    fake.onCdpOpen = (ws) => {
      ws.pause();
      const up = new WebSocket(target, { maxPayload: 1 << 27 });
      up.on("open", () => {
        up.send(JSON.stringify({ id: 999_999_999, method: "Browser.setDownloadBehavior", params: { behavior: "allowAndName", downloadPath: files, eventsEnabled: true } }));
        ws.on("message", (d: Buffer) => up.send(d, { binary: false }));
        ws.resume();
      });
      up.on("message", (d: Buffer) => {
        const m = d.includes("downloadProgress") ? JSON.parse(d.toString()) : {};
        if (m.params?.state === "completed") fake.downloads.set(m.params.guid, readFileSync(join(files, m.params.guid)));
        if (!d.includes("999999999")) ws.send(d, { binary: false });
      });
      ws.on("close", () => up.terminate());
      up.on("close", () => ws.close());
    };
  }

  /** Runs `agent-browser …` as an employee's shell would. */
  const ab = (...args: string[]) => new Promise<string>((resolve, reject) => {
    execFile("agent-browser", args, { env, cwd, encoding: "utf8", timeout: 45_000 }, (err, out, stderr) => (err ? reject(new Error(`agent-browser ${args.join(" ")}: ${out}${stderr}`)) : resolve(out)));
  });

  beforeAll(async () => {
    h = await startHarness({
      nodeCmd: [process.execPath, join(ROOT, "node_modules", "tsx", "dist", "cli.mjs"), join(ROOT, "src", "cli.ts")],
      browserTmpDir: "/tmp", ...(process.env.AT_E2E_TOOLS ? { toolsDir: process.env.AT_E2E_TOOLS } : {}),
    });
    await startChrome(await localhostProxy());
    page = await listen(createServer((req, res) => {
      if (req.url === "/file") return void res.writeHead(200, { "content-disposition": 'attachment; filename="re port.txt"', "content-type": "application/octet-stream" }).end("DOWNLOADED");
      res.writeHead(200, { "content-type": "text/html" }).end(`<title>start</title><p>host ${req.headers.host}</p><input type=file id=f onchange="this.files[0].text().then(t=>document.title=this.files[0].name+':'+t)"><a id=d href=/file>get</a>`);
    }));
    h.console.command("session.open", { ...claudeOpen("s_E1"), browser: { enabled: true, host_label: "n7f3a" } });
    await h.console.waitType("session.opened");
    env = h.log.options[0]!.env as Record<string, string>;
    cwd = h.log.options[0]!.cwd!;
  }, 90_000);
  afterAll(async () => {
    await h?.close();
    for (const f of cleanup.reverse()) await f();
  });

  it("opens the node's localhost, uploads a file and downloads one", async () => {
    await ab("open", `http://${HOST}:${page}/`);
    expect(await ab("read")).toContain(`host localhost:${page}`);
    writeFileSync(join(cwd, "up.txt"), "hello");
    await ab("upload", "#f", "up.txt");
    await expect.poll(() => ab("get", "title"), { timeout: 5000 }).toMatch(/up\.txt:hello/);
    await ab("click", "#d");
    const done = await ab("wait", "--download");
    console.log(`wait --download prints: ${done.trim()}`);
    expect(readFileSync(join(cwd, ".browser-downloads", "re_port.txt"), "utf8")).toBe("DOWNLOADED");
  }, 90_000);

  it("shows in the page's console why a download was not saved", async () => {
    h.console.browser.refuse.files = { status: 404, body: JSON.stringify({ code: "not_found", detail: "no such file" }) };
    await ab("click", "#d");
    await expect(ab("wait", "--download")).rejects.toThrow(/canceled/);
    expect(await ab("console")).toMatch(/download of re port\.txt was not saved: .*no such file/);
    h.console.browser.refuse = {};
  }, 60_000);

  it("shows the employee why an upload or the browser was refused", async () => {
    writeFileSync(join(h.opts.configDir, "..", "state", "x"), "secret");
    await expect(ab("upload", "#f", join(h.opts.stateDir, "x"))).rejects.toThrow(/holds node secrets/);
    h.console.browser.refuse.cdp = { status: 409, body: JSON.stringify({ code: "browser_full" }) };
    for (const ws of h.console.browser.cdp) ws.terminate();
    await expect(ab("open", `http://${HOST}:${page}/`)).rejects.toThrow(/every browser is in use/);
    h.console.browser.refuse = {};
    await ab("open", `http://${HOST}:${page}/`);
    expect(await ab("get", "title")).toMatch(/start/);
  }, 60_000);

  it("leaves no agent-browser process behind", async () => {
    const home = env.AGENT_BROWSER_SOCKET_DIR!;
    const pid = Number(readFileSync(join(home, "s_E1.pid"), "utf8"));
    process.kill(pid, 0);
    h.console.command("session.close", { session_id: "s_E1", reason: "thread_done" });
    await expect.poll(() => {
      try {
        return process.kill(pid, 0);
      } catch {
        return false;
      }
    }, { timeout: 8000 }).toBe(false);
  }, 20_000);
});
