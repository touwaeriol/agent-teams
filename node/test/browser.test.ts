// Employee browsers on the node (docs/v2/browser.md §5): install, local CDP address, files, localhost.
import { createHash } from "node:crypto";
import { execFileSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, renameSync, rmSync, statSync, symlinkSync, truncateSync, writeFileSync } from "node:fs";
import { createServer as createHttpServer } from "node:http";
import { connect, createServer, type AddressInfo, type Server, type Socket } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { WebSocket } from "ws";
import { CliHomes } from "../src/browser/cli-home.js";
import { MAX_FILE } from "../src/browser/files.js";
import { ensureDir } from "../src/toolhost/download.js";
import { BrowserHub, type BrowserHubOptions } from "../src/browser/hub.js";
import { AGENT_BROWSER_RELEASE, BrowserCli, platformKey, type BrowserCliRelease } from "../src/browser/install.js";
import { agentBrowserMain, installBrowserWrapper } from "../src/browser/wrapper.js";
import type { BrowserDialResult } from "../src/protocol.js";
import { withoutLoopbackProxy } from "../src/sessions/env.js";
import { decideTool, type ToolPolicy } from "../src/sessions/policy.js";
import { silentLogger } from "../src/util/log.js";
import { FakeBrowserPlatform } from "./helpers/fake-browser.js";

/** Runs just before the n-th matching open(): where a session's process would swap a directory for a link. */
let beforeOpen: ((path: string) => void) | null = null;
vi.mock("node:fs/promises", async (original) => {
  const fs = await original<typeof import("node:fs/promises")>();
  return { ...fs, open: (async (path: string, ...rest: never[]) => (beforeOpen?.(String(path)), fs.open(path, ...rest))) as typeof fs.open };
});

let dir: string;
let platform: FakeBrowserPlatform;
let base: string;
let hub: BrowserHub;
let cli: BrowserCli;
const cleanup: Array<() => unknown> = [];
const dialResults: BrowserDialResult[] = [];
let ownPorts: number[] = [];

/** Records its socket directory and arguments. */
const FAKE_CLI = `#!/bin/sh\necho "$AGENT_BROWSER_SOCKET_DIR $*" >> "$(dirname "$0")/calls"\n`;

function release(body = Buffer.from(FAKE_CLI)): { release: BrowserCliRelease; fetchFn: typeof fetch; hits: string[] } {
  const hits: string[] = [];
  const fetchFn = (async (url: string) => (hits.push(url), new Response(new Uint8Array(body)))) as unknown as typeof fetch;
  return { hits, fetchFn, release: { version: "9.9.9", assets: { "linux-x64": { name: "agent-browser-linux-x64", sha256: createHash("sha256").update(body).digest("hex") } } } };
}

const newCli = (r = release()) => new BrowserCli({ toolsDir: join(dir, "tools"), release: r.release, fetchFn: r.fetchFn, platform: "linux-x64" });
const newHub = (o: Partial<BrowserHubOptions> = {}) =>
  new BrowserHub({ base, token: "test-token", cli, homes: new CliHomes(dir, cli, join(dir, "t")), send: (_t, b) => dialResults.push(b), ownPorts: () => ownPorts, log: silentLogger, ...o });

beforeEach(async () => {
  dir = mkdtempSync(join(tmpdir(), "at-br-"));
  platform = new FakeBrowserPlatform();
  base = await platform.start();
  cli = newCli();
  hub = newHub();
  await hub.start();
  mkdirSync(join(dir, "work"));
  mkdirSync(join(dir, "secret"));
});
afterEach(async () => {
  beforeOpen = null;
  vi.unstubAllGlobals();
  for (const f of cleanup.splice(0).reverse()) await f();
  await hub.stop();
  await platform.stop();
  dialResults.length = 0;
  ownPorts = [];
  rmSync(dir, { recursive: true, force: true });
});

const policy = (o: Partial<ToolPolicy> = {}): ToolPolicy => ({ denyNonPlatform: false, readOnly: false, readRoots: [join(dir, "work")], secretPaths: [join(dir, "secret")], ...o });
const open = (id = "s_1", openGen = 1, p = policy()) =>
  hub.open({ id, openGen, cwd: join(dir, "work"), denyRead: (path) => decideTool(p, "Read", { file_path: path }, join(dir, "work"))?.deny ?? null });

type Msg = Record<string, any>;
class Client {
  readonly got: Msg[] = [];
  readonly closed: Promise<number>;
  constructor(readonly ws: WebSocket) {
    ws.on("error", () => undefined);
    ws.on("message", (d) => this.got.push(JSON.parse(d.toString())));
    this.closed = new Promise((r) => ws.once("close", (code) => r(code)));
  }
  static async open(url: string): Promise<Client> {
    const c = new Client(new WebSocket(url, { maxPayload: 1 << 27, perMessageDeflate: false }));
    cleanup.push(() => c.ws.terminate());
    await new Promise<void>((resolve, reject) => c.ws.once("open", resolve).once("error", reject));
    return c;
  }
  send(m: Msg): void {
    this.ws.send(JSON.stringify(m));
  }
  async wait(pred: (m: Msg) => boolean): Promise<Msg> {
    await until(() => this.got.some(pred));
    return this.got.find(pred)!;
  }
  /** Sends a command and waits for the echo (or the error) with its id. */
  ask(m: Msg & { id: number }): Promise<Msg> {
    this.send(m);
    return this.wait((g) => g.id === m.id);
  }
}

async function until(ok: () => boolean, ms = 5000): Promise<void> {
  const end = Date.now() + ms;
  while (!ok()) {
    if (Date.now() > end) throw new Error("timed out");
    await new Promise((r) => setTimeout(r, 10));
  }
}

async function listen(server: Server, host = "127.0.0.1"): Promise<number> {
  await new Promise<void>((resolve, reject) => server.once("error", reject).listen(0, host, () => resolve()));
  cleanup.push(() => server.close());
  return (server.address() as AddressInfo).port;
}

describe("agent-browser install", () => {
  it("downloads the pinned binary once, checks its hash and reuses it", async () => {
    const r = release();
    const c = newCli(r);
    expect(c.installed).toBe(false);
    const [a, b] = await Promise.all([c.resolve(), c.resolve()]);
    expect(a).toBe(join(dir, "tools", "agent-browser-9.9.9", "bin", "agent-browser"));
    expect(b).toBe(a);
    expect(statSync(a).mode & 0o111).not.toBe(0);
    expect(await c.resolve()).toBe(a);
    expect(r.hits).toEqual(["https://github.com/vercel-labs/agent-browser/releases/download/v9.9.9/agent-browser-linux-x64"]);
    expect(readdirSync(join(dir, "tools"))).toEqual(["agent-browser-9.9.9"]);
  });

  it("refuses another hash and unknown platforms, leaving nothing behind", async () => {
    const r = release();
    r.release.assets["linux-x64"]!.sha256 = "f".repeat(64);
    await expect(newCli(r).resolve()).rejects.toThrow(/sha256 mismatch/);
    await expect(new BrowserCli({ toolsDir: join(dir, "tools"), platform: "freebsd-x64" }).resolve()).rejects.toThrow(/no agent-browser release for freebsd-x64/);
    expect(existsSync(join(dir, "tools", "agent-browser-9.9.9"))).toBe(false);
  });

  it("has a pinned file for every supported system", () => {
    expect(AGENT_BROWSER_RELEASE.version).toBe("0.45.1");
    for (const [os, arch, glibc] of [["linux", "x64", true], ["linux", "arm64", true], ["linux", "x64", false], ["linux", "arm64", false], ["darwin", "x64", false], ["darwin", "arm64", false]] as const) {
      const key = platformKey(os, arch, glibc);
      expect(key.includes("musl")).toBe(os === "linux" && !glibc);
      expect(AGENT_BROWSER_RELEASE.assets[key]?.sha256).toMatch(/^[0-9a-f]{64}$/);
    }
  });

  it("the wrapper hands the first use to the daemon, later ones straight to the program", async () => {
    const bin = installBrowserWrapper(join(dir, "platform"), ["/bin/echo", "daemon:"], cli);
    const run = () => execFileSync(join(bin, "agent-browser"), ["open", "a b"], { encoding: "utf8", env: { PATH: "/usr/bin:/bin" } });
    expect(readdirSync(bin)).toEqual(["agent-browser"]);
    expect(run()).toBe("daemon: agent-browser open a b\n");
    const env = open();
    expect(await agentBrowserMain(["open", "x"], { PATH: process.env.PATH, ...env })).toBe(0);
    expect(run()).toBe("");
    const calls = readFileSync(join(cli.bin, "..", "calls"), "utf8").trimEnd().split("\n");
    expect(calls).toEqual([`${env.AGENT_BROWSER_SOCKET_DIR} open x`, " open a b"]);
  });

  it("says why it cannot be used", async () => {
    const errors: string[] = [];
    const write = process.stderr.write;
    process.stderr.write = ((s: string) => (errors.push(String(s)), true)) as typeof write;
    cleanup.push(() => (process.stderr.write = write));
    const bad = release();
    bad.release.assets["linux-x64"]!.sha256 = "0".repeat(64);
    const other = newHub({ cli: newCli(bad) });
    await other.start();
    cleanup.push(() => other.stop());
    const env = other.open({ id: "s_9", openGen: 1, cwd: dir, denyRead: () => null });
    expect(await agentBrowserMain([], env)).toBe(127);
    expect(errors.join("")).toMatch(/first use[\s\S]*cannot be used: download failed: agent-browser-linux-x64: sha256 mismatch/);
    expect(await agentBrowserMain([], {})).toBe(127);
    expect(errors.at(-1)).toMatch(/AGENT_BROWSER_CDP/);
  });
});

it("tells the employee to run the command again while the first download is still going on", async () => {
  const said: string[] = [];
  const write = process.stderr.write;
  process.stderr.write = ((s: string) => (said.push(String(s)), true)) as typeof write;
  cleanup.push(() => (process.stderr.write = write));
  const r = release();
  const slow = new BrowserCli({ toolsDir: join(dir, "tools"), release: r.release, platform: "linux-x64", fetchFn: (async (u: string) => (await new Promise((go) => setTimeout(go, 400)), r.fetchFn(u))) as typeof fetch });
  const other = newHub({ cli: slow });
  await other.start();
  cleanup.push(() => other.stop());
  const env = { PATH: process.env.PATH, ...other.open({ id: "s_9", openGen: 1, cwd: dir, denyRead: () => null }) };
  expect(await agentBrowserMain(["open"], env, 100)).toBe(127);
  expect(said.at(-1)).toMatch(/still being downloaded; run the same command again/);
  expect(await agentBrowserMain(["open"], env)).toBe(0); // joins the same download
  expect(r.hits).toHaveLength(1);
});

describe("session key", () => {
  it("is asked with the node token, kept while more than 3 minutes are left, and renewed after", async () => {
    const env = open("s_1", 7);
    const ask = async () => (await Client.open(env.AGENT_BROWSER_CDP!)).ask({ id: 1 });
    await ask();
    await ask();
    expect(platform.keyAsks).toEqual([{ auth: "Bearer test-token", session: "s_1", gen: "7" }]);
    platform.keyTtlMs = 170_000; // under the margin: every use asks again
    open("s_1", 8);
    await ask();
    await ask();
    expect(platform.keyAsks.slice(1)).toEqual(Array(2).fill({ auth: "Bearer test-token", session: "s_1", gen: "8" }));
    // Neither the key nor the node token is in what the employee gets.
    expect(JSON.stringify(env)).not.toMatch(/key-\d|test-token/);
  });

  it("is replaced once when the console no longer takes it", async () => {
    const env = open();
    await (await Client.open(env.AGENT_BROWSER_CDP!)).ask({ id: 1 });
    platform.keys.clear();
    expect(await (await Client.open(env.AGENT_BROWSER_CDP!)).ask({ id: 2 })).toEqual({ id: 2 });
    expect(platform.keyAsks).toHaveLength(2);
  });
});

describe("local CDP address", () => {
  it("is on 127.0.0.1 with a secret path per session; anything else is 404", async () => {
    const one = new URL(open("s_1").AGENT_BROWSER_CDP!);
    const two = new URL(open("s_2").AGENT_BROWSER_CDP!);
    expect(one.hostname).toBe("127.0.0.1");
    expect(one.port).toBe(two.port);
    const secret = (u: URL) => u.pathname.split("/")[1]!;
    expect(secret(one)).toMatch(/^[\w-]{43}$/);
    expect(secret(one)).not.toBe(secret(two));
    for (const path of ["/", "/devtools/browser/s_1", `/${"x".repeat(43)}/devtools/browser/s_1`, `/${secret(one)}/json/version`, `/${secret(one).slice(1)}/devtools/browser/s_1`]) {
      await expect(Client.open(`ws://${one.host}${path}`)).rejects.toThrow(/404/);
    }
    expect((await fetch(`http://${one.host}/${secret(one)}/install`)).status).toBe(404); // POST only
    expect(platform.keyAsks).toHaveLength(0);
  });

  it("survives clients that reset the connection, on a wrong path as on a right one", async () => {
    const url = new URL(open().AGENT_BROWSER_CDP!);
    const died: Error[] = [];
    const onError = (err: Error) => died.push(err);
    const listeners = process.listeners("uncaughtException");
    process.removeAllListeners("uncaughtException").on("uncaughtException", onError);
    cleanup.push(() => {
      process.removeAllListeners("uncaughtException");
      for (const l of listeners) process.on("uncaughtException", l);
    });
    for (let i = 0; i < 20; i++) {
      const s: Socket = connect(Number(url.port), "127.0.0.1").on("error", () => undefined);
      await new Promise((r) => s.once("connect", r));
      s.write(`GET ${i % 2 ? url.pathname : "/nope"} HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n`, () => s.resetAndDestroy());
      await new Promise((r) => s.once("close", r));
    }
    await new Promise((r) => setTimeout(r, 100));
    expect(died).toEqual([]);
  });

  it("does not take a slow big message for a dead connection, but ends one that went silent", async () => {
    await hub.stop();
    hub = newHub({ timing: { pingMs: 150 } });
    await hub.start();
    // The console's side in raw frames: a 40-byte message that takes 1 s to arrive, answering no ping meanwhile.
    let raw!: Socket;
    platform.onCdpOpen = (ws) => (raw = (ws as unknown as { _socket: Socket })._socket);
    platform.onCdp = () => undefined;
    const c = await Client.open(open().AGENT_BROWSER_CDP!);
    await until(() => !!raw);
    raw.removeAllListeners("data");
    raw.resume();
    const body = JSON.stringify({ id: 1, pad: "x".repeat(20) });
    raw.write(Buffer.from([0x81, body.length]));
    for (const ch of body) {
      raw.write(ch);
      await new Promise((r) => setTimeout(r, 25));
    }
    await c.wait((m) => m.id === 1);
    expect(await c.closed).toBe(1011); // nothing more comes, not even a pong
  });

  it("relays text messages both ways in order, big ones included, also those sent before the console answered", async () => {
    const big = "x".repeat(20 * 1024 * 1024);
    platform.onCdpOpen = (ws) => ws.send(JSON.stringify({ method: "first" })); // together with the handshake
    const c = await Client.open(open().AGENT_BROWSER_CDP!);
    const kinds: boolean[] = [];
    c.ws.on("message", (_d, binary) => kinds.push(binary));
    c.send({ id: 1 });
    c.send({ id: 2, big });
    await c.ask({ id: 3 });
    expect(c.got.map((m) => m.method ?? m.id)).toEqual(["first", 1, 2, 3]);
    expect(c.got[2]!.big).toHaveLength(big.length);
    expect(kinds.every((b) => !b)).toBe(true);
  });

  it("closes the connection on a message over 64 MiB", async () => {
    const c = await Client.open(open().AGENT_BROWSER_CDP!);
    c.ws.send("x".repeat(64 * 1024 * 1024 + 1));
    expect(await c.closed).toBe(1009);
  });

  it("stops reading from the console while the client does not take the messages", async () => {
    const c = await Client.open(open().AGENT_BROWSER_CDP!);
    await c.ask({ id: 1 });
    c.ws.pause();
    const up = platform.cdp[0]!;
    const chunk = JSON.stringify({ x: "y".repeat(1024 * 1024) });
    for (let i = 0; i < 100; i++) up.send(chunk);
    await new Promise((r) => setTimeout(r, 700));
    expect(up.bufferedAmount).toBeGreaterThan(20 * 1024 * 1024); // all of it would have been taken in otherwise
    c.ws.resume();
    await until(() => c.got.length === 101, 15_000);
  });

  it("closes with its peer, and a new connection works again", async () => {
    const url = open().AGENT_BROWSER_CDP!;
    const a = await Client.open(url);
    await a.ask({ id: 1 });
    platform.cdp[0]!.close(4001, "switched");
    expect(await a.closed).toBe(4001);
    const b = await Client.open(url);
    await b.ask({ id: 2 });
    const gone = new Promise((r) => platform.cdp[1]!.once("close", r));
    b.ws.close();
    await gone;
  });

  it("answers the first command with the console's reason when it refuses", async () => {
    const url = open().AGENT_BROWSER_CDP!;
    const ask = async () => (await Client.open(url)).ask({ id: 5, method: "Target.setDiscoverTargets", sessionId: "A" });
    platform.refuse.cdp = { status: 409, body: JSON.stringify({ code: "browser_full", detail: "浏览器满了" }) };
    expect(await ask()).toEqual({ id: 5, sessionId: "A", error: { code: -32000, message: "agent-teams: the platform refused (HTTP 409): every browser is in use; try again in a minute" } });
    platform.refuse.cdp = { status: 403, body: "session is closed" };
    expect((await ask()).error.message).toBe("agent-teams: the platform refused (HTTP 403): session is closed");
    platform.refuse = { keys: { status: 503, body: JSON.stringify({ code: "browser_unavailable", detail: "x" }) } };
    platform.keys.clear();
    expect((await ask()).error.message).toMatch(/HTTP 503\): the platform has no browser service right now/);
    await platform.stop();
    expect((await ask()).error.message).toMatch(/ECONNREFUSED/);
  });
});

describe("the session's end", () => {
  it("parked: connections are cut and the key dropped, the address stays for the next run", async () => {
    const env = open("s_1", 1);
    const c = await Client.open(env.AGENT_BROWSER_CDP!);
    await c.ask({ id: 1 });
    const upstreamGone = new Promise((r) => platform.cdp[0]!.once("close", r));
    hub.suspend("s_1");
    await Promise.all([c.closed, upstreamGone]);
    expect((await (await Client.open(env.AGENT_BROWSER_CDP!)).ask({ id: 2 })).error.message).toMatch(/not running/);
    expect(open("s_1", 2)).toEqual(env);
    await (await Client.open(env.AGENT_BROWSER_CDP!)).ask({ id: 3 });
    expect(platform.keyAsks.map((k) => k.gen)).toEqual(["1", "2"]);
  });

  it("closed: the address is gone, agent-browser is told to close and its directory is removed", async () => {
    await cli.resolve();
    const env = open();
    const home = env.AGENT_BROWSER_SOCKET_DIR!;
    writeFileSync(join(home, "s_1.sock"), "");
    hub.forget("s_1");
    await expect(Client.open(env.AGENT_BROWSER_CDP!)).rejects.toThrow(/404/);
    await until(() => !existsSync(home));
    expect(readFileSync(join(cli.bin, "..", "calls"), "utf8")).toBe(`${home} close --all\n`);
  });

  it("daemon stop cuts everything; the next start clears what a killed one left", async () => {
    const env = open();
    const c = await Client.open(env.AGENT_BROWSER_CDP!);
    await c.ask({ id: 1 });
    await hub.stop();
    await c.closed;
    expect(existsSync(env.AGENT_BROWSER_SOCKET_DIR!)).toBe(false);
    const left = new CliHomes(dir, cli, join(dir, "t")).create();
    hub = newHub();
    await hub.start();
    await until(() => !existsSync(left));
  });

  it("keeps agent-browser's directory private and short, and never empties a link in its place", async () => {
    const home = new CliHomes(`/home/someone/.local/share/${dir}`, cli).create();
    cleanup.push(() => rmSync(join(home, ".."), { recursive: true, force: true }));
    expect(home.startsWith("/tmp/")).toBe(true);
    expect(statSync(home).mode & 0o777).toBe(0o700);
    expect(Buffer.byteLength(join(home, `s_${"0".repeat(26)}.sock`))).toBeLessThan(100);

    const precious = join(dir, "precious");
    mkdirSync(join(precious, "s-data"), { recursive: true });
    const other = new CliHomes("other", cli, join(dir, "t2"));
    const parent = join(other.create(), "..");
    rmSync(parent, { recursive: true });
    symlinkSync(precious, parent);
    await other.clear();
    expect(existsSync(join(precious, "s-data"))).toBe(true);
    expect(() => other.create()).toThrow(/not a directory of this user/);
  });
});

describe("uploads", () => {
  const upload = async (files: string[], p?: ToolPolicy) =>
    (await Client.open(open("s_1", 1, p).AGENT_BROWSER_CDP!)).ask({ id: 9, sessionId: "T", method: "DOM.setFileInputFiles", params: { backendNodeId: 3, files } });

  it("sends the files to the platform and puts its paths into the command", async () => {
    const work = join(dir, "work");
    const big = Buffer.alloc(3 * 1024 * 1024, 7);
    writeFileSync(join(work, "报告 1.txt"), "hello");
    writeFileSync(join(work, "big.bin"), big);
    writeFileSync(join(work, "empty"), "");
    // agent-browser joins the working directory and the argument without normalizing.
    const got = await upload([`${work}/../work/报告 1.txt`, "big.bin", join(work, "empty")]);
    expect(got).toEqual({ id: 9, sessionId: "T", method: "DOM.setFileInputFiles", params: { backendNodeId: 3, files: ["/files/1/x", "/files/2/x", "/files/3/x"] } });
    expect(platform.uploads.map((u) => u.name)).toEqual(["报告 1.txt", "big.bin", "empty"]);
    expect(platform.uploads[0]!.body.toString()).toBe("hello");
    expect(platform.uploads[1]!.body.equals(big)).toBe(true);
  });

  it("refuses node secrets (links to them too), /proc, directories, FIFOs, missing and too large files", async () => {
    const work = join(dir, "work");
    writeFileSync(join(dir, "secret", "node.env"), "TOKEN");
    symlinkSync(join(dir, "secret", "node.env"), join(work, "innocent.txt"));
    symlinkSync(join(dir, "secret"), join(work, "d"));
    execFileSync("mkfifo", [join(work, "fifo")]);
    writeFileSync(join(work, "huge"), "");
    truncateSync(join(work, "huge"), MAX_FILE + 1);
    const cases: Array<[string, RegExp]> = [
      [join(dir, "secret", "node.env"), /node secrets/], [join(work, "innocent.txt"), /node secrets/], [join(work, "d", "node.env"), /node secrets/],
      [work, /not a regular file/], [join(work, "fifo"), /not a regular file/], [join(work, "nope"), /no such file/], [join(work, "huge"), /larger than 200 MB/],
      ...(process.platform === "linux" ? [["/proc/self/cmdline", /\/proc/] as [string, RegExp]] : []),
    ];
    for (const [path, why] of cases) {
      const got = await upload([path]);
      expect(got.sessionId).toBe("T");
      expect(got.error.message).toMatch(/^agent-teams: upload failed: /);
      expect(got.error.message).toMatch(why);
    }
    expect(platform.uploads).toEqual([]);
  });

  it("refuses a secret reached through a directory swapped for a link after the check", async () => {
    const work = join(dir, "work");
    mkdirSync(join(work, "d"));
    writeFileSync(join(work, "d", "a.txt"), "mine");
    writeFileSync(join(dir, "secret", "a.txt"), "TOKEN");
    for (const os of [process.platform, "darwin"]) { // darwin: without /proc
      vi.stubGlobal("process", Object.create(process, { platform: { value: os } }));
      beforeOpen = (p) => {
        if (!p.endsWith("a.txt")) return;
        beforeOpen = null;
        renameSync(join(work, "d"), join(work, "old"));
        symlinkSync(join(dir, "secret"), join(work, "d"));
      };
      expect((await upload([join(work, "d", "a.txt")])).error?.message).toMatch(/node secrets|changed while/);
      rmSync(join(work, "d"));
      renameSync(join(work, "old"), join(work, "d"));
      expect((await upload([join(work, "d", "a.txt")])).error).toBeUndefined();
    }
    expect(platform.uploads.map((u) => u.body.toString())).toEqual(["mine", "mine"]);
  });

  it("waits longer for the platform to take a file in than for other answers", async () => {
    await hub.stop();
    hub = newHub({ timing: { answerMs: 100, transferMs: 2000 } });
    await hub.start();
    writeFileSync(join(dir, "work", "a.txt"), "x");
    platform.beforeFile = () => new Promise((r) => setTimeout(r, 500));
    expect((await upload([join(dir, "work", "a.txt")])).params.files).toEqual(["/files/1/x"]);
  });

  it("keeps a read-only session inside its working directory, and passes the platform's refusal on", async () => {
    writeFileSync(join(dir, "outside.txt"), "x");
    writeFileSync(join(dir, "work", "in.txt"), "x");
    expect((await upload([join(dir, "outside.txt")], policy({ readOnly: true }))).error.message).toMatch(/inside their worktree/);
    platform.refuse.files = { status: 409, body: JSON.stringify({ code: "browser_not_running" }) };
    expect((await upload([join(dir, "work", "in.txt")])).error.message).toMatch(/the browser is not running/);
  });
});

describe("downloads", () => {
  const begin = (guid: string, suggestedFilename: string) => ({ method: "Page.downloadWillBegin", params: { guid, suggestedFilename, url: "http://x" }, sessionId: "T" });
  const progress = (guid: string, state: string, domain = "Page") => ({ method: `${domain}.downloadProgress`, params: { guid, state, totalBytes: 4 }, sessionId: "T" });
  const connected = async () => {
    const before = platform.cdp.length;
    const c = await Client.open(open().AGENT_BROWSER_CDP!);
    await until(() => platform.cdp.length > before);
    return { c, emit: (...ms: Msg[]) => ms.forEach((m) => platform.cdp.at(-1)!.send(JSON.stringify(m))) };
  };
  const downloads = () => join(dir, "work", ".browser-downloads");
  const ended = (guid: string) => (m: Msg) => m.params?.guid === guid && !!m.params.state && m.params.state !== "inProgress";

  it("announces the end once the file is here, with its path; other messages do not wait", async () => {
    const { c, emit } = await connected();
    platform.downloads.set("g-1", Buffer.from("DATA"));
    emit(begin("g-1", "re port.txt"), progress("g-1", "inProgress"), progress("g-1", "completed"), progress("g-1", "completed", "Browser"), { id: 4 });
    const m = await c.wait(ended("g-1"));
    const path = join(downloads(), "re_port.txt");
    expect(m).toEqual({ method: "Page.downloadProgress", sessionId: "T", params: { guid: "g-1", state: "completed", totalBytes: 4, filePath: path } });
    expect(readFileSync(path, "utf8")).toBe("DATA");
    await until(() => c.got.length === 5);
    expect(c.got.at(-1)!.params.filePath).toBe(path); // the Browser.* twin of the event
    expect(c.got.findIndex((x) => x.id === 4)).toBeLessThan(c.got.indexOf(m));
    expect(platform.downloadHits).toEqual(["g-1"]);
    expect(readFileSync(join(downloads(), ".gitignore"), "utf8")).toMatch(/^\*$/m);
  });

  it("keeps every name inside the directory and never overwrites or follows what is there", async () => {
    const { c, emit } = await connected();
    const names = ["../../evil.sh", "a.txt", "a.txt", ".bashrc", "", "/etc/passwd", "link.txt"];
    mkdirSync(downloads());
    symlinkSync(join(dir, "outside"), join(downloads(), "link.txt"));
    for (const [i, n] of names.entries()) {
      platform.downloads.set(`n-${i}`, Buffer.from(`${i}`));
      emit(begin(`n-${i}`, n), progress(`n-${i}`, "completed"));
      const { params } = await c.wait(ended(`n-${i}`));
      expect(join(params.filePath, "..")).toBe(downloads());
      expect(readFileSync(params.filePath, "utf8")).toBe(`${i}`);
    }
    expect(readdirSync(downloads()).filter((n) => n !== ".gitignore")).toHaveLength(names.length + 1);
    expect(existsSync(join(dir, "outside"))).toBe(false);
  });

  it("saves downloads that end together in a new directory", async () => {
    const { c, emit } = await connected();
    for (let i = 0; i < 5; i++) platform.downloads.set(`p-${i}`, Buffer.from(`${i}`));
    emit(...[0, 1, 2, 3, 4].flatMap((i) => [begin(`p-${i}`, `${i}.txt`), progress(`p-${i}`, "completed")]));
    for (let i = 0; i < 5; i++) expect((await c.wait(ended(`p-${i}`))).params.state).toBe("completed");
    const made = join(dir, "work", "new");
    expect(await Promise.all(Array.from({ length: 20 }, () => ensureDir(made)))).toEqual(Array(20).fill(made));
  });

  it("writes nothing outside when the directory is swapped for a link after the check", async () => {
    const { c, emit } = await connected();
    const outside = join(dir, "outside");
    mkdirSync(outside);
    let n = 0;
    for (const os of [process.platform, "darwin"]) {
      vi.stubGlobal("process", Object.create(process, { platform: { value: os } }));
      for (const when of [/f\.txt$/, /\.gitignore$/, /\.browser-downloads$/]) {
        const guid = `s-${n++}`;
        rmSync(downloads(), { recursive: true, force: true });
        platform.downloads.set(guid, Buffer.from("EVIL"));
        let swapped = false;
        beforeOpen = (p) => {
          if (swapped || !when.test(p)) return;
          swapped = true;
          renameSync(downloads(), join(dir, "work", `moved-${guid}`));
          symlinkSync(outside, downloads());
        };
        emit(begin(guid, "f.txt"), progress(guid, "completed"));
        await c.wait(ended(guid));
        expect(swapped).toBe(true);
        expect(readdirSync(outside)).toEqual([]);
      }
    }
  });

  it("fetches two at a time and stops at the session's total, saying why in the console", async () => {
    await hub.stop();
    hub = newHub({ maxDownloads: 1000 });
    await hub.start();
    let now = 0;
    let most = 0;
    platform.beforeFile = async () => {
      most = Math.max(most, ++now);
      await new Promise((r) => setTimeout(r, 30));
      now--;
    };
    const { c, emit } = await connected();
    for (let i = 0; i < 6; i++) platform.downloads.set(`q-${i}`, Buffer.alloc(300));
    emit(...[0, 1, 2, 3, 4, 5].flatMap((i) => [begin(`q-${i}`, `${i}.bin`), progress(`q-${i}`, "completed")]));
    const states = [];
    for (let i = 0; i < 6; i++) states.push((await c.wait(ended(`q-${i}`))).params.state);
    expect(states.sort().reverse()).toEqual(["completed", "completed", "completed", "canceled", "canceled", "canceled"]);
    expect(most).toBe(2);
    expect(readdirSync(downloads()).filter((n) => n.endsWith(".bin"))).toHaveLength(3);
    const said = c.got.filter((m) => m.method === "Runtime.consoleAPICalled");
    expect(said).toHaveLength(3);
    expect(said[0]).toMatchObject({ sessionId: "T", params: { type: "error", args: [{ value: expect.stringMatching(/download of \d\.bin was not saved: .*limit/) }] } });
    // A parked session does not start counting anew.
    hub.suspend("s_1");
    const again = await connected();
    platform.downloads.set("q-9", Buffer.alloc(300));
    again.emit(begin("q-9", "9.bin"), progress("q-9", "completed"));
    expect((await again.c.wait(ended("q-9"))).params.state).toBe("canceled");
  });

  it("reports a file it could not fetch as canceled, and refuses a planted directory link", async () => {
    const { c, emit } = await connected();
    emit(begin("missing", "x"), progress("missing", "completed"));
    expect((await c.wait(ended("missing"))).params).toMatchObject({ state: "canceled" });
    emit(progress("../keys", "completed"));
    expect((await c.wait(ended("../keys"))).params.state).toBe("canceled");
    rmSync(downloads(), { recursive: true });
    symlinkSync(join(dir, "secret"), downloads());
    platform.downloads.set("g", Buffer.from("x"));
    emit(progress("g", "completed"));
    expect((await c.wait(ended("g"))).params.state).toBe("canceled");
    expect(readdirSync(join(dir, "secret"))).toEqual([]);
  });
});

describe("browser.dial", () => {
  const ID = "bst_0123456789abcdef";
  const dial = (port: number, session_id = "s_1") => hub.dial({ stream_id: ID, session_id, port });
  /** The console's side sends one HTTP request through the stream and collects the answer. */
  const answerThrough = () => new Promise<string>((resolve) => {
    platform.onStream = (ws) => {
      let text = "";
      ws.on("message", (d: Buffer, binary) => (text += binary ? d.toString() : "TEXT FRAME"));
      ws.on("close", () => resolve(text));
      ws.send(Buffer.from("GET / HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n"));
    };
  });

  it("joins the port to the stream, on 127.0.0.1 and else on ::1", async () => {
    open();
    const body = "z".repeat(2 * 1024 * 1024);
    const v4 = await listen(createHttpServer((_q, r) => r.end(body)));
    let answer = answerThrough();
    await dial(v4);
    expect((await answer).endsWith(body)).toBe(true);
    const v6 = await listen(createHttpServer((_q, r) => r.end("six")), "::1").catch(() => 0); // no IPv6 here: skip
    if (v6) {
      answer = answerThrough();
      await dial(v6);
      expect(await answer).toMatch(/six/);
    }
    expect(platform.streams[0]).toBe(ID);
    expect(dialResults).toEqual([]);
  });

  it("answers only for running sessions, and says when nothing listens or the console refuses", async () => {
    open();
    const spare = createServer();
    const port = await listen(spare);
    await dial(port, "s_other");
    await new Promise((r) => spare.close(r));
    await dial(port);
    hub.suspend("s_1");
    await dial(port);
    expect(dialResults.map((r) => r.error)).toEqual(["unknown_session", "refused", "unknown_session"]);
    expect(dialResults[1]).toMatchObject({ stream_id: ID, session_id: "s_1", message: expect.stringContaining("ECONNREFUSED") });
    open("s_1", 2);
    let closed = false;
    const live = await listen(createServer((s) => s.on("close", () => (closed = true)).on("error", () => undefined).resume()));
    platform.refuse.streams = { status: 404, body: "no such stream" };
    await dial(live);
    await until(() => closed);
    expect(dialResults.at(-1)).toMatchObject({ error: "failed", message: expect.stringContaining("no such stream") });
  });

  it("never reaches the daemon's own ports", async () => {
    let hits = 0;
    const own = await listen(createServer((s) => (hits++, s.destroy())));
    ownPorts = [own];
    const relay = Number(new URL(open().AGENT_BROWSER_CDP!).port);
    await dial(own);
    await dial(relay);
    expect(dialResults.map((r) => [r.error, r.message])).toEqual(Array(2).fill(["refused", "the port belongs to the node daemon"]));
    expect(hits).toBe(0);
    expect(platform.streams).toEqual([]);
  });

  it("closes the local connection with the session", async () => {
    open();
    let local = 0;
    const port = await listen(createServer((s) => {
      local++;
      s.on("error", () => undefined).on("close", () => local--).resume();
    }));
    await dial(port);
    await until(() => local === 1 && platform.streams.length === 1);
    hub.forget("s_1");
    await until(() => local === 0);
  });
});

it("adds loopback to the proxy exceptions and keeps the user's values", () => {
  expect(withoutLoopbackProxy({ HTTPS_PROXY: "http://u:p@h:1" })).toEqual({ HTTPS_PROXY: "http://u:p@h:1", NO_PROXY: "127.0.0.1,localhost" });
  expect(withoutLoopbackProxy({ NO_PROXY: "corp.example, localhost" }).NO_PROXY).toBe("corp.example, localhost,127.0.0.1");
  expect(withoutLoopbackProxy({ NO_PROXY: "a", no_proxy: "b" })).toEqual({ NO_PROXY: "a,127.0.0.1,localhost", no_proxy: "b,127.0.0.1,localhost" });
  expect(withoutLoopbackProxy({ no_proxy: "*" })).toEqual({ no_proxy: "*" });
});
