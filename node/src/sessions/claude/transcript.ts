import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";

/** Path of an SDK session transcript under <config>/projects/<encoded cwd>/<id>.jsonl, if any. */
export function findTranscript(configDir: string, sdkSessionId: string): string | null {
  const projects = join(configDir, "projects");
  if (!existsSync(projects)) return null;
  for (const dir of readdirSync(projects)) {
    const p = join(projects, dir, `${sdkSessionId}.jsonl`);
    if (existsSync(p)) return p;
  }
  return null;
}

/**
 * uuids of the user messages a transcript recorded: a message pushed between turns is a "user" line
 * with that uuid; one absorbed mid-turn only shows up as a queued_command attachment (source_uuid)
 * and a queue-operation remove (commandUuid).
 */
export function transcriptUserUuids(path: string): Set<string> {
  const out = new Set<string>();
  for (const line of readFileSync(path, "utf8").split("\n")) {
    const uuid = userUuid(line);
    if (uuid) out.add(uuid);
  }
  return out;
}

interface TranscriptLine {
  type?: string;
  uuid?: string;
  commandUuid?: string;
  attachment?: { type?: string; source_uuid?: string };
}

const MARKERS = ['"user"', '"commandUuid"', '"queued_command"'];

function userUuid(line: string): string | null {
  if (!MARKERS.some((m) => line.includes(m))) return null;
  try {
    const uuid = uuidOf(JSON.parse(line) as TranscriptLine);
    return typeof uuid === "string" ? uuid : null;
  } catch {
    return null;
  }
}

function uuidOf(rec: TranscriptLine): unknown {
  if (rec.type === "user") return rec.uuid;
  if (rec.type === "queue-operation") return rec.commandUuid;
  return rec.attachment?.type === "queued_command" ? rec.attachment.source_uuid : undefined;
}
