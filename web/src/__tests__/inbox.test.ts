import { describe, expect, it } from "vitest";
import type { ProjectView, QuestionView, ThreadView } from "@/api/views";
import { inboxBadge, inboxCount, inboxItems, projectsWaiting } from "@/lib/inbox";

const project = (id: string, waiting: number, archived = false) => ({ id, name: id, waiting, archived }) as ProjectView;
const question = (id: string, at: string, extra: Partial<QuestionView> = {}) => ({ id, created_at: at, audience: "user", status: "open", ...extra }) as QuestionView;
const thread = (id: string, at: string) => ({ id, last_activity_at: at }) as ThreadView;

describe("inbox", () => {
  it("counts only live projects with something waiting", () => {
    const list = [project("a", 2), project("b", 0), project("c", 3, true)];
    expect(projectsWaiting(list).map((p) => p.id)).toEqual(["a"]);
    expect(inboxCount(list)).toBe(2);
  });
  it("merges questions and reviews of every project, newest first", () => {
    const a = project("a", 2);
    const b = project("b", 1);
    const items = inboxItems([
      { project: a, waiting: { questions: [question("q1", "2026-11-29T07:00:00Z"), question("q2", "2026-11-29T07:05:00Z", { audience: "lead" })], reviews: [thread("t1", "2026-11-29T06:00:00Z")] } },
      { project: b, waiting: { questions: [question("q3", "2026-11-29T07:10:00Z")], reviews: null } },
      { project: project("c", 1), waiting: undefined },
    ]);
    expect(items.map((i) => i.key)).toEqual(["q:q3", "q:q1", "r:t1"]);
    expect(items[0]!.project).toBe(b);
  });
  it("badges what the inbox lists: a project's own count only until its details arrive", () => {
    const a = project("a", 3); // its count includes a question to the lead the inbox does not list
    const waiting = { questions: [question("q1", "2026-11-29T07:00:00Z"), question("q2", "2026-11-29T07:05:00Z", { audience: "lead" })], reviews: [thread("t1", "2026-11-29T06:00:00Z")] };
    const entries = [{ project: a, waiting }, { project: project("b", 2), waiting: undefined }];
    expect(inboxBadge(entries)).toBe(2 + 2);
    expect(inboxBadge(entries.slice(0, 1))).toBe(inboxItems(entries.slice(0, 1)).length);
  });
});
