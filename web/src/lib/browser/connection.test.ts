import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { configureRuntimeForTests, socketAuth, socketUrl } from "@/lib/runtimeOrigin";
import { coalesce } from "./coalesce";
import { openLink, retryDelay, type LinkState } from "./connection";
import { painter } from "./painter";
import type { Frame, FrameSize } from "./wire";

class FakeSocket {
  readyState = 1;
  binaryType = "";
  sent: string[] = [];
  closed = false;
  onmessage: ((e: { data: unknown }) => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: (() => void) | null = null;
  send(m: string) {
    this.sent.push(m);
  }
  close() {
    this.closed = true;
  }
  say = (m: object) => this.onmessage?.({ data: JSON.stringify(m) });
  drop() {
    this.readyState = 3;
    this.onclose?.();
  }
}

function open() {
  const sockets: FakeSocket[] = [];
  const states: LinkState[] = [];
  const page = { hidden: false, wake: () => {}, stopped: false };
  const link = openLink(
    {
      open: () => (sockets.push(new FakeSocket()), sockets.at(-1) as unknown as WebSocket),
      hidden: () => page.hidden,
      onWake: (fn) => ((page.wake = fn), () => (page.stopped = true)),
    },
    { onFrame: () => {}, onMessage: () => {}, onState: (s) => states.push(s) },
  );
  return { link, sockets, states, page, last: () => sockets.at(-1)! };
}

beforeEach(() => void vi.useFakeTimers());
afterEach(() => {
  vi.useRealTimers();
  configureRuntimeForTests();
});

describe("the live view's connection", () => {
  it("is live with the first message, not with the handshake", () => {
    const { states, last } = open();
    expect(states).toEqual(["connecting"]);
    last().say({ type: "state" });
    expect(states).toEqual(["connecting", "live"]);
  });

  it("opens again when it drops, more slowly each time, and at the first pace once it was live", () => {
    const { sockets, states, last } = open();
    last().say({ type: "state" });
    last().drop();
    expect(states.at(-1)).toBe("lost");
    vi.advanceTimersByTime(retryDelay(0) - 1);
    expect(sockets.length).toBe(1);
    vi.advanceTimersByTime(1);
    expect(sockets.length).toBe(2);
    last().drop();
    vi.advanceTimersByTime(retryDelay(0));
    expect(sockets.length).toBe(2);
    vi.advanceTimersByTime(retryDelay(1) - retryDelay(0));
    expect(sockets.length).toBe(3);
    last().say({ type: "state" });
    last().drop();
    vi.advanceTimersByTime(retryDelay(0));
    expect(sockets.length).toBe(4);
    expect(retryDelay(20)).toBe(15_000);
  });

  it("is let go while the page is hidden and comes back with it", () => {
    const { sockets, page, last } = open();
    last().say({ type: "state" });
    page.hidden = true;
    page.wake();
    expect(last().closed).toBe(true);
    vi.advanceTimersByTime(60_000);
    expect(sockets.length).toBe(1);
    page.hidden = false;
    page.wake();
    expect(sockets.length).toBe(2);
  });

  it("does not wait for its turn when the network is back", () => {
    const { sockets, page, last } = open();
    last().drop();
    page.wake();
    expect(sockets.length).toBe(2);
    vi.advanceTimersByTime(60_000);
    expect(sockets.length).toBe(2);
  });

  it("ends when the server closed the tab or its browser", () => {
    const { sockets, states, page, last } = open();
    last().say({ type: "closed", code: "tab_closed" });
    expect(states.at(-1)).toBe("ended");
    expect(page.stopped).toBe(true);
    vi.advanceTimersByTime(60_000);
    expect(sockets.length).toBe(1);
  });

  it("is released for good by close, and sends only while it is open", () => {
    const { link, sockets, last } = open();
    link.send({ type: "reload" });
    expect(last().sent).toEqual(['{"type":"reload"}']);
    last().readyState = 0;
    link.send({ type: "reload" });
    expect(last().sent.length).toBe(1);
    link.close();
    expect(last().closed).toBe(true);
    vi.advanceTimersByTime(60_000);
    expect(sockets.length).toBe(1);
  });

  it("goes to the client's server with its session, or to this site with its CSRF token", () => {
    expect(socketUrl("/api/x", { protocol: "https:", host: "a.example" })).toBe("wss://a.example/api/x");
    expect(socketAuth("tok")).toBe("csrf.tok");
    configureRuntimeForTests({ native: true, origin: "https://agent.example", token: "ses" });
    expect(socketUrl("/api/x")).toBe("wss://agent.example/api/x");
    expect(socketAuth("tok")).toBe("bearer.ses");
  });
});

describe("coalesce", () => {
  it("sends the first at once and the last of a burst after it", () => {
    const sent: number[] = [];
    const c = coalesce<number>(30, (v) => sent.push(v));
    [1, 2, 3].forEach(c.push);
    expect(sent).toEqual([1]);
    vi.advanceTimersByTime(30);
    expect(sent).toEqual([1, 3]);
    c.push(4);
    c.flush();
    expect(sent).toEqual([1, 3, 4]);
    vi.advanceTimersByTime(100);
    c.push(5);
    expect(sent).toEqual([1, 3, 4, 5]);
  });

  it("adds up what must not be lost and forgets all when stopped", () => {
    const sent: number[] = [];
    const c = coalesce<number>(30, (v) => sent.push(v), (a, b) => a + b);
    [1, 2, 3].forEach(c.push);
    vi.advanceTimersByTime(30);
    expect(sent).toEqual([1, 5]);
    c.push(7);
    c.stop();
    vi.advanceTimersByTime(100);
    expect(sent).toEqual([1, 5]);
  });
});

it("draws the newest picture and skips the ones that came while another was decoded", async () => {
  vi.useRealTimers();
  const canvas = { width: 0, height: 0, getContext: () => ({ drawImage: () => {} }) } as unknown as HTMLCanvasElement;
  const painted: FrameSize[] = [];
  const waits: (() => void)[] = [];
  const p = painter(() => canvas, (f) => painted.push(f), () => new Promise((r) => waits.push(() => r({ close: () => {} } as ImageBitmap))));
  const frame = (width: number): Frame => ({ width, height: 10, deviceWidth: width, deviceHeight: 10, offsetTop: 0, jpeg: new Uint8Array([1]) });
  const step = async () => {
    waits.shift()?.();
    await new Promise((r) => setTimeout(r));
  };
  [1, 2, 3].forEach((n) => p.show(frame(n)));
  await step();
  await step();
  expect(painted.map((f) => f.width)).toEqual([1, 3]);
  expect(canvas.width).toBe(3);
  p.show(frame(4));
  p.stop();
  await step();
  expect(painted.length).toBe(2);
});
