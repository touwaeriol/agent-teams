import { describe, expect, it } from "vitest";
import type { MailView, MeetingView } from "@/api/views";
import { countdown, droppedLine, landingLine, meetingLook, meetingRecord, roleName, specLabel, waitLine } from "@/lib/meetings";

describe("meeting card texts (#93 §6.2)", () => {
  it("names attendees given as tasks and the lead", () => {
    expect(specLabel("t8")).toBe("t8 的执行人");
    expect(specLabel("dev-2")).toBe("dev-2");
    expect(roleName("lead")).toBe("组长");
  });

  it("says what it waits for and what it dropped", () => {
    expect(waitLine({ wait_for: ["t8", "t9"] })).toBe("等 t8、t9 交付");
    expect(droppedLine({ dropped: [{ task: "t6", reason: "已取消" }, { task: "t8", reason: "已取消" }] })).toBe("已剔除 t6、t8（已取消）");
    expect(droppedLine({ dropped: [] })).toBe("");
  });

  it("counts down to the deadline", () => {
    const now = Date.parse("2026-12-02T10:00:00Z");
    expect(countdown("2026-12-02T10:12:30Z", now)).toBe("12:30");
    expect(countdown("2026-12-02T11:00:05Z", now)).toBe("1:00:05");
    expect(countdown("2026-12-02T09:00:00Z", now)).toBe("00:00");
    expect(countdown(null, now)).toBe("");
  });

  it("keeps the record of this meeting only, oldest first", () => {
    const mail = [
      { id: "9", sender: "dev-2", recipient: "meeting:m3", body: "b", created_at: "" },
      { id: "8", sender: "dev-1", recipient: "meeting:m3", body: "a", created_at: "" },
      { id: "7", sender: "dev-1", recipient: "lead", body: "x", created_at: "" },
      { id: "6", sender: "dev-1", recipient: "meeting:m4", body: "y", created_at: "" },
    ] as MailView[];
    expect(meetingRecord(mail, "m3").map((x) => x.body)).toEqual(["a", "b"]);
  });

  it("says what is left after the meeting", () => {
    const r = (state: MeetingView["state"], result: MeetingView["result"]) => landingLine({ state, result });
    expect(r("done", { landing_task: "t10", panel_branch: "panel/93/m3" })).toBe("落地任务 t10 · 汇总分支 panel/93/m3");
    expect(r("done", {})).toBe("待组长派落地任务");
    expect(r("done", { synth: "none" })).toBe("不需要落地");
    expect(r("timeout", {})).toBe("候选未吸收：等组长派落地任务或放弃这组");
    expect(r("cancelled", { landing_task: "t12", panel_branch: "panel/93/g1" })).toContain("panel/93/g1");
    expect(meetingLook("closing").label).toBe("待主持人确认");
  });
});
