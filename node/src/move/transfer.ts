// Session-move archives (PUT / GET /nodes/moves/{id}), session transcripts (PUT /nodes/transcripts/{id})
// and run archives (PUT /nodes/runs/{run_id}/transcript) travel over HTTP with the node token, through
// the same proxy as the console link: they are too large for the WebSocket's 4 MiB frames.
import { request as httpRequest, type IncomingMessage } from "node:http";
import { request as httpsRequest } from "node:https";
import { proxyAgentFor } from "../link/proxy.js";
import { consoleBase } from "../sessions/images.js";
import { sleep } from "../util/async.js";
import { MAX_ARCHIVE_BYTES } from "./archive.js";

/** PUT <console>/nodes/<kind>/{id} with the content's sha256 (moves, transcripts, runs). */
export interface BlobUpload {
  upload(id: string, data: Buffer, sha256: string): Promise<void>;
}

export interface MoveTransfer extends BlobUpload {
  download(exportId: string): Promise<Buffer>;
}

const TIMEOUT_MS = 10 * 60_000;
const RETRY_MS = [2_000, 10_000];

type BlobKind = "moves" | "transcripts" | "runs";

/** The blob's path under /nodes/<kind>/{id}: a run has one transcript. */
const BLOB_SUFFIX: Record<BlobKind, string> = { moves: "", transcripts: "", runs: "/transcript" };

const blobUrl = (wsUrl: string, kind: BlobKind, id: string) => `${consoleBase(wsUrl)}/nodes/${kind}/${encodeURIComponent(id)}${BLOB_SUFFIX[kind]}`;

export function consoleUpload(wsUrl: string, token: string, kind: BlobKind): BlobUpload {
  return {
    upload: (id, data, sha256) => retry(async () => {
      const res = await send("PUT", blobUrl(wsUrl, kind, id), token, data, { "Content-Type": "application/octet-stream", "X-Content-SHA256": sha256 });
      if (res.status !== 204 && res.status !== 200) throw new Error(`upload: HTTP ${res.status} ${res.body.toString("utf8").slice(0, 200)}`);
    }),
  };
}

export function consoleTransfer(wsUrl: string, token: string): MoveTransfer {
  return {
    ...consoleUpload(wsUrl, token, "moves"),
    download: (id) => retry(async () => {
      const res = await send("GET", blobUrl(wsUrl, "moves", id), token);
      if (res.status !== 200) throw new Error(`download: HTTP ${res.status} ${res.body.toString("utf8").slice(0, 200)}`);
      return res.body;
    }),
  };
}

async function retry<T>(fn: () => Promise<T>): Promise<T> {
  for (let i = 0; ; i++) {
    try {
      return await fn();
    } catch (err) {
      if (i >= RETRY_MS.length || /HTTP 4\d\d/.test((err as Error).message)) throw err;
      await sleep(RETRY_MS[i]!);
    }
  }
}

function send(method: string, target: string, token: string, body?: Buffer, headers: Record<string, string> = {}): Promise<{ status: number; body: Buffer }> {
  const u = new URL(target);
  const req = (u.protocol === "https:" ? httpsRequest : httpRequest)(u, {
    method, agent: proxyAgentFor(target), timeout: TIMEOUT_MS,
    headers: { Authorization: `Bearer ${token}`, ...headers, ...(body ? { "Content-Length": String(body.length) } : {}) },
  });
  return new Promise((resolve, reject) => {
    req.on("timeout", () => req.destroy(new Error(`${method} ${u.pathname} timed out`)));
    req.on("error", reject);
    req.on("response", (res: IncomingMessage) => {
      const chunks: Buffer[] = [];
      let size = 0;
      res.on("data", (c: Buffer) => {
        size += c.length;
        if (size > MAX_ARCHIVE_BYTES + 1024) res.destroy(new Error("response too large"));
        else chunks.push(c);
      });
      res.on("error", reject);
      res.on("end", () => resolve({ status: res.statusCode ?? 0, body: Buffer.concat(chunks) }));
    });
    req.end(body);
  });
}
