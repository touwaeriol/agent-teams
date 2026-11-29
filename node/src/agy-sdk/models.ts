// agy's models: `agy models` prints "slug<TAB>name" lines (1.5.19 has no JSON output for it).
import { execFile } from "node:child_process";

export interface AgyModel {
  id: string;
  name: string;
}

export function listModels(command: string[], env: Record<string, string>, timeoutMs = 15_000): Promise<AgyModel[]> {
  const [cmd, ...pre] = command;
  return new Promise((resolve) => {
    const child = execFile(cmd!, [...pre, "models"], { env, timeout: timeoutMs, maxBuffer: 1024 * 1024 }, (_err, stdout) => resolve(parseModels(String(stdout))));
    child.stdin?.end();
  });
}

export function parseModels(text: string): AgyModel[] {
  const out: AgyModel[] = [];
  for (const line of text.split("\n")) {
    const m = /^([a-z0-9][a-z0-9.-]*)\t+(.+)$/.exec(line.trim());
    if (m && !out.some((o) => o.id === m[1])) out.push({ id: m[1]!.slice(0, 200), name: m[2]!.trim().slice(0, 200) });
  }
  return out.slice(0, 100);
}
