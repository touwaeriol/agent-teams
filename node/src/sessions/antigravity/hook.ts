// `agent-teams-node agy-hook <url>`: the command agy runs as the session's PreToolUse hook
// (sessions/antigravity/sidecar.ts writes it into hooks.json). It passes agy's JSON on stdin to the
// daemon's loopback hook URL and prints the daemon's answer; the daemon may hold the request while
// an approval card is open. Any failure exits non-zero, which agy treats as a refusal (fail-closed).
import { request } from "node:http";

export async function agyHookMain(argv: string[], stdin: string): Promise<{ code: number; out: string }> {
  const url = argv[0];
  if (!url || !/^http:\/\/127\.0\.0\.1:\d+\/hook\//.test(url)) return { code: 2, out: "" };
  try {
    return { code: 0, out: await post(url, stdin) };
  } catch {
    return { code: 1, out: "" };
  }
}

function post(url: string, body: string): Promise<string> {
  return new Promise((resolve, reject) => {
    const req = request(url, { method: "POST", headers: { "content-type": "application/json" } }, (res) => {
      const chunks: Buffer[] = [];
      res.on("data", (c: Buffer) => chunks.push(c));
      res.on("end", () => (res.statusCode === 200 ? resolve(Buffer.concat(chunks).toString("utf8")) : reject(new Error(`HTTP ${res.statusCode}`))));
      res.on("error", reject);
    });
    req.on("error", reject);
    req.end(body);
  });
}
