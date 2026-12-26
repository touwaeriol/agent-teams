// Delivery & acceptance rules: acceptance and state come exclusively from server `thread.phase` and
// `thread.delivery.value`; `ThreadView.merge_policy` is never used to decide whether acceptance is needed.
import { describe, expect, it } from "vitest";
import type { ThreadDelivery, ThreadView } from "@/api/views";
import { awaitsAcceptance, showReviewCard, threadKind, threadLine } from "@/lib/present";
import { listGroupOf } from "@/lib/threadList";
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
});
