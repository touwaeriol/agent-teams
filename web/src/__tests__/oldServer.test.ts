// @vitest-environment jsdom
// This web build on a server from before #175 (an app updates before a self-hosted server does): what it can do still
// works, what it cannot is refused in words the user understands. The bodies it takes are develop's openapi.json.
import { flushPromises } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { projects, workflows } from "@/api/actions";
import { keys } from "@/api/queries";
import { ciLabel, deliveryLabel, endLabel } from "@/lib/delivery";
import { resetDraftMemory } from "@/lib/persist";
import { toast } from "@/lib/toast";
import NewProject from "@/pages/NewProject.vue";
import Overview from "@/pages/Overview.vue";
import { blankDraft } from "@/pages/settings/workflows/flow";
import { project } from "./fixtures";
import { mountPage } from "./mountPage";

const FLOW = ["description", "edges", "enabled_by_default", "name", "steps"];
const BODIES: [route: RegExp, properties: string[]][] = [
  [/^POST \/api\/projects$/, ["auto_approve", "context", "coordinator_agent", "coordinator_model", "coordinator_pick", "delivery", "description", "first_message", "lead_pick", "merge_policy", "name", "repos", "thread_codex_model", "thread_model", "work_mode"]],
  [/^PATCH \/api\/projects\/[^/]+$/, ["agent_runs_per_thread", "archived", "auto_approve", "auto_resume", "context", "coordinator_model", "coordinator_pick", "delivery", "description", "icon", "lead_pick", "merge_policy", "name", "office_layout", "pinned", "repos", "thread_codex_model", "thread_effort", "thread_model", "work_mode", "workflows_disabled", "workflows_enabled"]],
  [/^POST \/api\/workflows$/, FLOW],
  [/^POST \/api\/workflows\/batch$/, FLOW],
  [/^PUT \/api\/workflows\/[^/]+$/, FLOW],
];
const GETS: Record<string, unknown> = { "/api/me": { id: "u1" }, "/api/projects": [], "/api/nodes": [], "/api/roles": { roles: [] } };

const answer = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
/** As its errors.go puts huma's "unexpected property". */
function unknownField(path: string) {
  const message = "unexpected property";
  return answer(422, { status: 422, code: "validation", detail: `参数不正确：${path} ${message}`, message: { key: "参数不正确：{path} {problem}", params: { path, problem: message } }, fields: [{ path, message }] });
}

let taken: Record<string, unknown>[];
/** Answers as the old server: a body with a field it does not know is refused, an address it does not know is a 404. */
function oldServer(gets: Record<string, unknown> = {}) {
  taken = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input as Request;
    const path = new URL(req.url).pathname;
    const known = { ...GETS, ...gets };
    if (req.method === "GET") return path in known ? answer(200, known[path]) : answer(404, { status: 404, code: "not_found", detail: "Not Found" });
    const body = (await req.clone().json()) as Record<string, unknown>;
    const one = BODIES.find(([route]) => route.test(`${req.method} ${path}`));
    if (!one) return answer(404, { status: 404, code: "not_found", detail: "Not Found" });
    const batch = body.workflows as object[] | undefined;
    const extra = batch ? batch.flatMap((f, i) => Object.keys(f).filter((k) => !one[1].includes(k)).map((k) => `workflows[${i}].${k}`))[0] : Object.keys(body).find((k) => !one[1].includes(k));
    if (extra) return unknownField(extra);
    taken.push(body);
    return answer(200, { id: "x9", ...body });
  });
}

beforeEach(() => {
  localStorage.clear();
  resetDraftMemory();
});
afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("新建项目 on an old server", () => {
  const submit = async (goal: string) => {
    const page = await mountPage(NewProject, "/projects/new", "/projects/new");
    await page.w.get("[data-new-name]").setValue("计费");
    await page.w.get("[data-new-goal]").setValue(goal);
    await page.w.get("form").trigger("submit");
    await flushPromises();
    return page;
  };

  it("creates a project without a goal", async () => {
    oldServer();
    const { router } = await submit("  ");
    expect(taken).toHaveLength(1);
    expect(taken[0]).not.toHaveProperty("goal");
    expect(router.currentRoute.value.path).toBe("/projects/x9/overview");
  });

  it("says the server is too old for a goal, names it, and keeps what was typed", async () => {
    oldServer();
    const error = vi.spyOn(toast, "error").mockImplementation(() => undefined as never);
    const { w, router } = await submit("上线计费");
    expect(taken).toEqual([]);
    expect(error).toHaveBeenCalledWith("服务端版本过旧，还不支持“项目目标”。请先更新服务端，再试一次。");
    expect(router.currentRoute.value.path).toBe("/projects/new");
    expect((w.get("[data-new-goal]").element as HTMLTextAreaElement).value).toBe("上线计费");
    expect((w.get("[data-new-name]").element as HTMLInputElement).value).toBe("计费");
  });
});

describe("writes on an old server", () => {
  it("creates a flow with the default delivery, and refuses another delivery in words", async () => {
    oldServer();
    await workflows.create(blankDraft());
    await workflows.createAll([blankDraft(), blankDraft()]);
    expect(taken).toHaveLength(2);
    expect(taken[0]).not.toHaveProperty("delivery");
    expect((taken[1]!.workflows as object[]).every((f) => !("delivery" in f))).toBe(true);
    await expect(workflows.createAll([blankDraft(), { ...blankDraft(), delivery: "auto" }])).rejects.toThrow("还不支持“交付方式”");
    await expect(workflows.create({ ...blankDraft(), delivery: "report" })).rejects.toThrow("服务端版本过旧，还不支持“交付方式”");
  });

  it("names the project settings it does not have", async () => {
    oldServer();
    await expect(projects.update("p1", { observer: true })).rejects.toThrow("还不支持“项目观察员”");
    await expect(projects.update("p1", { name: "新名字" })).resolves.toMatchObject({ name: "新名字" });
  });
});

describe("flows on a 2.2 server, which takes a missing delivery for the project's default", () => {
  it("says pr when creating them", async () => {
    const sent: Record<string, unknown>[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      sent.push((await (input as Request).clone().json()) as Record<string, unknown>);
      return answer(201, { id: "x9" });
    });
    await workflows.create(blankDraft());
    await workflows.createAll([blankDraft()]);
    expect(sent).toMatchObject([{ delivery: "pr" }, { workflows: [{ delivery: "pr" }] }]);
  });

  it("names what follow means there, also for a server that sends none", () => {
    expect(deliveryLabel("follow")).toBe("跟随项目默认");
    expect(deliveryLabel(undefined)).toBe("跟随项目默认");
    expect(deliveryLabel("pr")).toBe("开出 PR 就算完成");
    expect(ciLabel(undefined)).toBe("");
    expect(endLabel({ delivery: "pr" })).toBe("开出 PR 就算完成");
    expect(endLabel({ delivery: "pr", ci: "checks" })).toBe("开出 PR 就算完成 · 等 CI 通过");
  });
});

describe("opening a project on an old server", () => {
  const open = () => mountPage(Overview, "/projects/p1/overview", "/projects/:pid/overview", (qc) => qc.setQueryData(keys.project("p1"), project("p1")));

  it("goes to the coordinator's page instead of an error, and says why", async () => {
    oldServer();
    const info = vi.spyOn(toast, "info").mockImplementation(() => undefined as never);
    const { w, router } = await open();
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe("/projects/p1"));
    expect(w.text()).not.toContain("打不开项目首页");
    expect(info).toHaveBeenCalledWith("服务端版本过旧，还没有项目首页，已打开统筹页。");
  });

  it("still says so when the project itself is gone", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async () => answer(404, { status: 404, code: "not_found", detail: "没有这个项目" }));
    const { w, router } = await open();
    await vi.waitFor(() => expect(w.text()).toContain("打不开项目首页"));
    expect(router.currentRoute.value.path).toBe("/projects/p1/overview");
  });
});
