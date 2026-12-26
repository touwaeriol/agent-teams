import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { vi } from "vitest";
import { defineComponent, h, type Component } from "vue";
import { createMemoryHistory, createRouter, RouterView, type RouterScrollBehavior } from "vue-router";
import { keys } from "@/api/queries";
import type { ProjectHome } from "@/api/views";

export interface Call {
  method: string;
  path: string;
  body: unknown;
}

/** Answers every request from `routes` ("PUT /api/…"; an Error: refused with its message, a function: called per request, may take its time) and records them; anything else never answers. */
export function serve(routes: Record<string, unknown>): Call[] {
  const calls: Call[] = [];
  document.cookie = "agent_teams_csrf=tok";
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const req = input instanceof Request ? input : new Request(new URL(String(input), "http://x.test"), init);
    const path = new URL(req.url).pathname;
    const text = await req.clone().text();
    calls.push({ method: req.method, path, body: text ? JSON.parse(text) : undefined });
    const found = routes[`${req.method} ${path}`];
    const answer = typeof found === "function" ? await found() : found;
    if (answer === undefined) return new Promise<Response>(() => {});
    const refused = answer instanceof Error;
    const body = refused ? { code: answer.name, message: answer.message, detail: answer.message } : answer;
    return new Response(JSON.stringify(body), { status: refused ? 409 : 200, headers: { "Content-Type": "application/json" } });
  });
  return calls;
}

export const writes = (calls: Call[]) => calls.filter((c) => c.method !== "GET");

/** Mounts `page` at `path`; every other address is an empty page. */
export async function mountPage(page: Component, path: string, route: string, seed: (qc: QueryClient) => void = () => {}, scrollBehavior?: RouterScrollBehavior) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity } } });
  seed(qc);
  const router = createRouter({ history: createMemoryHistory(), scrollBehavior, routes: [{ path: route, component: page }, { path: "/:p(.*)*", component: { render: () => null } }] });
  await router.push(path);
  const w = mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
  await flushPromises();
  return { w, router, qc };
}

/** The home in the cache, as useHome leaves it. */
export function seedHome(qc: QueryClient, home: ProjectHome) {
  qc.setQueryData(keys.home("p1"), home);
  qc.setQueryData(keys.milestones("p1"), home.milestones);
  qc.setQueryData(keys.project("p1"), home.project);
}
