// Delivery & acceptance rules: acceptance and state come exclusively from server `thread.phase` and
// `thread.delivery.value`; `ThreadView.merge_policy` counts only for a server from before both.
import { describe, expect, it } from "vitest";
import type { ThreadDelivery, ThreadView } from "@/api/views";
import { awaitsAcceptance, showReviewCard, threadKind, threadLine } from "@/lib/present";
import { deliveryOf } from "@/components/app/thread/task";
import { listGroupOf } from "@/lib/threadList";
import { waitingItemsOf } from "@/lib/inbox";
import { threadPhase } from "@/lib/phase";
import { thread } from "./fixtures";

const review = (mode: ThreadDelivery["value"], patch: Partial<ThreadView> = {}) =>
  thread(1, {
    status: "review",
    // Set conflicting merge_policy deliberately to prove it is never read for acceptance or state.
    merge_policy: mode === "manual" ? "pr" : "manual",
    delivery: { value: mode, source: "flow" },
    pr_number: 7,
    pr_state: "open",
    ...patch,
  });

describe("thread.delivery.value & thread.phase", () => {
  it("reads thread.phase and thread.delivery.value for acceptance, ignoring ThreadView.merge_policy", () => {
    expect(awaitsAcceptance(review("manual"))).toBe(true);
    expect(awaitsAcceptance(review("pr"))).toBe(false);
    expect(awaitsAcceptance(review("auto"))).toBe(false);
    expect(awaitsAcceptance(review("report"))).toBe(false);
    expect(awaitsAcceptance(review("auto", { merge_error: "合并失败：冲突" }))).toBe(true);
    expect(awaitsAcceptance(thread(1, { status: "running", delivery: { value: "manual", source: "thread" } }))).toBe(false);
  });

  it("places pr and auto review threads in active (进行中), and manual or failed-merge threads in waiting (待验收)", () => {
    expect(listGroupOf(review("pr"))).toBe("active");
    expect(listGroupOf(review("auto"))).toBe("active");
    expect(listGroupOf(review("manual"))).toBe("waiting");
    expect(threadKind(review("pr"))).toBe("doing");
    expect(threadKind(review("manual"))).toBe("review");
  });

  it("shows the acceptance card for manual delivery, a failed merge, and a merge currently in progress", () => {
    expect(showReviewCard(review("manual"))).toBe(true);
    expect(showReviewCard(review("pr"))).toBe(false);
    expect(showReviewCard(review("pr", { pr_state: "accepting" }))).toBe(true);
  });

  it("formats review and finished PR lines from thread.delivery.value", () => {
    expect(threadLine(review("pr"))).toBe("PR #7 等检查通过");
    expect(threadLine(review("auto"))).toBe("PR #7 检查通过后自动合并");
    expect(threadLine(review("pr", { pr_state: "merged" }))).toBe("PR #7 已合并，等组长收尾");
    expect(threadLine(review("manual"))).toBe("PR #7 等你验收");
    expect(threadLine(thread(1, { status: "done", delivery: { value: "pr", source: "project" }, pr_number: 7, pr_state: "open" }))).toBe("PR #7 已提交，等合并");
  });

  it("an older server (no phase, no delivery): merge_policy says whether it waits on acceptance, and no delivery row is made up", () => {
    const older = (merge_policy: ThreadView["merge_policy"], patch: Partial<ThreadView> = {}) => ({ ...review("pr"), phase: undefined, delivery: undefined, merge_policy, ...patch }) as unknown as ThreadView;
    expect(threadPhase(older("manual"))).toMatchObject({ id: "acceptance", group: "waiting", label: "等你验收" });
    expect(showReviewCard(older("manual"))).toBe(true);
    expect(waitingItemsOf({ questions: [], reviews: [older("manual")] }).map((i) => [i.kind, i.url])).toEqual([["acceptance", "/projects/p1/threads/1?card=review"]]);
    expect(threadPhase(older("pr"))).toMatchObject({ id: "checks", group: "active" });
    expect(showReviewCard(older("pr"))).toBe(false);
    expect(showReviewCard(older("auto", { merge_error: "冲突" }))).toBe(true);
    expect(threadLine(older("auto"))).toBe("PR #7 检查通过后自动合并");
    expect(showReviewCard(older("manual", { status: "running" }))).toBe(false);
    expect(deliveryOf(older("manual"))).toBeNull();
    expect(threadPhase({ ...older("manual"), phase: { ...review("pr").phase! } }).id).toBe("checks"); // the server's word wins
  });
});
