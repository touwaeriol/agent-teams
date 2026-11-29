// @vitest-environment jsdom
// A lazy page that cannot load (a deploy since the page opened): the router reloads the target once, then tells the user to refresh.
import { QueryClient } from "@tanstack/vue-query";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory } from "vue-router";
import { keys } from "@/api/queries";
import { toast } from "@/lib/toast";
import { makeRouter } from "@/router";

describe("stale chunk on navigation", () => {
  afterEach(() => vi.restoreAllMocks());
  it("asks the user to refresh when the reload for that target already happened", async () => {
    const warn = vi.spyOn(toast, "warning").mockImplementation(() => undefined);
    const qc = new QueryClient();
    qc.setQueryData(keys.me, { id: "u", email: "ann@b.c", role: "member" });
    const router = makeRouter(qc, createMemoryHistory());
    router.addRoute({ path: "/stale", component: () => Promise.reject(new TypeError("Failed to fetch dynamically imported module: http://x/assets/Stale-old.js")) });
    sessionStorage.setItem("at:chunk-reload", JSON.stringify({ path: "/stale", at: Date.now() }));
    await router.push("/stale").catch(() => undefined);
    expect(warn).toHaveBeenCalledWith("页面版本已更新，请刷新");
  });
});
