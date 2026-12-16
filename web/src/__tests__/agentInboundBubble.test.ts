// @vitest-environment jsdom
// Who a message to a run is shown from: entries as the node records them (protocol.md §4.13) —
// the lead's brief and messages under 组长, the user's own under 你, platform notes as system lines.
import { mount } from "@vue/test-utils";
import { describe, expect, it } from "vitest";
import type { AgentRunEntry } from "@/components/app/agents/agents";
import AgentInboundBubble from "@/components/app/agents/AgentInboundBubble.vue";
import { chatItems } from "@/components/app/agents/chatStream";

const entry = (e: Partial<AgentRunEntry>): AgentRunEntry => ({ id: 1, kind: "message", role: "lead", author: "lead", content: "调研", created_at: "2026-12-16T10:00:00Z", ...e });
const sender = (e: AgentRunEntry, threadNo: number | null = 165) =>
  mount(AgentInboundBubble, { props: { entry: e, long: false, threadNo } }).find("span").text().split(" · ")[0];

describe("AgentInboundBubble sender", () => {
  it("shows the lead's brief and messages as the lead's, the user's own as 你", () => {
    expect(sender(entry({}))).toBe("组长 #165");
    expect(sender(entry({}), null)).toBe("组长");
    expect(sender(entry({ role: "user", author: undefined }))).toBe("你");
  });

  it("turns a platform note into a system line, not a bubble", () => {
    const items = chatItems([entry({ id: 1 }), entry({ id: 2, kind: "system", role: "system", author: "platform", content: "请提交结果" }), entry({ id: 3, role: "user" })]);
    expect(items.map((i) => i.type)).toEqual(["bubble", "system", "bubble"]);
  });
});
