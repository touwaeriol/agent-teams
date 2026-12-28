import { describe, expect, it } from "vitest";
import { draftText, emptyForm, formOf, projectInput } from "@/lib/newProject";

const repo = { repo: "o/web", git_connection_id: "g1", base_branch: "develop" };

describe("new project form", () => {
  it("keeps a draft only once something was written, and reads it back whole", () => {
    expect(draftText(emptyForm())).toBe("");
    expect(draftText({ ...emptyForm(), goal: "  ", coordinator_pick: { agent: "c1", model: "", effort: "" } })).toBe("");
    const f = { ...emptyForm(), goal: "上线计费", repos: [repo] };
    expect(formOf(draftText(f))).toEqual(f);
    expect(formOf("")).toBeNull();
    expect(formOf("{broken")).toBeNull();
    expect(formOf('{"name":"旧草稿"}')).toEqual({ ...emptyForm(), name: "旧草稿" });
  });

  it("reads an older draft that chose a delivery, and does not send that", () => {
    const f = formOf('{"name":"旧草稿","merge_policy":"auto"}')!;
    expect(f.name).toBe("旧草稿");
    expect(projectInput(f)).not.toHaveProperty("merge_policy");
  });

  it("sends the goal and makes it the coordinator's first message, asking for milestones", () => {
    const body = projectInput({ ...emptyForm(), name: " 计费 ", goal: " 上线计费 ", repos: [repo] });
    expect(body).toMatchObject({ name: "计费", goal: "上线计费", work_mode: "worktree" });
    expect(body).not.toHaveProperty("merge_policy");
    expect(body.first_message).toMatch(/^上线计费\n/);
    expect(body.first_message).toContain("拆里程碑");
    expect(body.repos).toHaveLength(1);
    expect(projectInput({ ...emptyForm(), name: "x" }).first_message).toBeUndefined();
  });
});
