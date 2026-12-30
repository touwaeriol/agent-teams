import { connect, type Socket } from "node:net";
import type { BrowserDialResult } from "../protocol.js";

const DIAL_TIMEOUT_MS = 3_000;
/** Dev servers may listen on one of them only (vite: ::1). */
const LOOPBACK = ["127.0.0.1", "::1"];

export class DialError extends Error {
  constructor(readonly code: BrowserDialResult["error"], message: string) {
    super(message);
  }
}

/** Connects to a port of this node's loopback, IPv4 first; the first address's failure is the one reported. */
export async function dialLoopback(port: number): Promise<Socket> {
  let first: DialError | null = null;
  for (const host of LOOPBACK) {
    try {
      return await dialHost(host, port);
    } catch (err) {
      first ??= err as DialError;
    }
  }
  throw first!;
}

function dialHost(host: string, port: number): Promise<Socket> {
  return new Promise((resolve, reject) => {
    const socket = connect({ host, port });
    const fail = (err: DialError) => {
      socket.destroy();
      reject(err);
    };
    const timer = setTimeout(() => fail(new DialError("timeout", `connect ${host}:${port} timed out`)), DIAL_TIMEOUT_MS);
    socket.once("error", (err: NodeJS.ErrnoException) => {
      clearTimeout(timer);
      fail(new DialError(err.code === "ECONNREFUSED" ? "refused" : "failed", err.message));
    });
    socket.once("connect", () => {
      clearTimeout(timer);
      socket.removeAllListeners("error");
      socket.on("error", () => undefined); // until the stream is joined; the close is what counts
      resolve(socket);
    });
  });
}
