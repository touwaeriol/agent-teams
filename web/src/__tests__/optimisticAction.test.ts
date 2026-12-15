// optimisticOptions (api/mutations.ts): the change shows at once, a burst to one key is sent in order
// and only the last settle touches the cache; a failure rolls back.
import { MutationObserver, QueryClient } from "@tanstack/vue-query";
import { describe, expect, it, vi } from "vitest";
import { optimisticOptions } from "@/api/mutations";

vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const key = ["things"];
function setup(fn: (v: string[]) => Promise<string[]>, answer = true) {
  const client = new QueryClient();
  client.setQueryData(key, ["a"]);
  const opts = optimisticOptions<string[], string[], string[]>(client, fn, { key: () => key, apply: (_d, v) => v, answer: answer ? (d) => d : undefined });
  const run = (v: string[]) => new MutationObserver(client, opts).mutate(v).catch(() => undefined);
  return { client, run, data: () => client.getQueryData<string[]>(key) };
}
const deferred = () => {
  const list: { resolve: (v: string[]) => void; reject: (e: Error) => void }[] = [];
  const fn = vi.fn((_v: string[]) => new Promise<string[]>((resolve, reject) => list.push({ resolve, reject })));
  return { fn, list };
};
const tick = () => new Promise((r) => setTimeout(r));

describe("optimisticOptions", () => {
  it("applies at once, sends in order and lets only the last answer settle", async () => {
    const { fn, list } = deferred();
    const { run, data } = setup(fn);
    const one = run(["a", "b"]);
    await tick();
    expect(data()).toEqual(["a", "b"]);
    const two = run(["a", "b", "c"]);
    await tick();
    expect(data()).toEqual(["a", "b", "c"]);
    expect(fn).toHaveBeenCalledTimes(1);
    list[0].resolve(["a", "b"]);
    await one;
    expect(data()).toEqual(["a", "b", "c"]);
    await tick();
    list[1].resolve(["a", "b", "c", "server"]);
    await two;
    expect(fn.mock.calls.map((c) => c[0])).toEqual([["a", "b"], ["a", "b", "c"]]);
    expect(data()).toEqual(["a", "b", "c", "server"]);
  });

  it("rolls back a failure, unless a later change is still queued", async () => {
    const { fn, list } = deferred();
    const { run, data } = setup(fn);
    const one = run(["a", "b"]);
    await tick();
    const two = run(["a", "c"]);
    await tick();
    list[0].reject(new Error("no"));
    await one;
    expect(data()).toEqual(["a", "c"]);
    await tick();
    list[1].reject(new Error("no"));
    await two;
    expect(data()).toEqual(["a", "b"]); // the state before the last change; a refetch follows
  });
});
