import { afterEach, describe, expect, it } from "vitest";
import type { WaitingItem } from "@/api/views";
import { waitingWhatOf } from "@/components/app/cards/waiting";
import { setLocale, type Locale } from "@/i18n";

import { askLine, coordinatorTitle, isLeadHandle, ownName, personName, speakerLabel } from "@/lib/people";
import { waitingItem } from "./fixtures";

describe("personName", () => {
  it("calls a coordinator without a name of its own 统筹", () => {
    for (const name of ["leader", "coordinator", "统筹", "", undefined, null]) {
      expect(personName(name)).toBe("统筹");
      expect(ownName(name)).toBe("");
    }
  });
  it("keeps the user's name for it and the other people's names", () => {
    for (const name of ["小统", "lead-1", "dev-2", "a7"]) expect(personName(name)).toBe(name);
  });
  it("puts the title before the name, once", () => {
    expect(coordinatorTitle("leader")).toBe("项目统筹");
    expect(coordinatorTitle("小统")).toBe("项目统筹 · 小统");
  });
  it("formats card speaker labels and Chinese action spacing consistently", () => {
    expect(isLeadHandle("lead")).toBe(true);
    expect(isLeadHandle("lead-13")).toBe(true);
    expect(isLeadHandle("leader")).toBe(false);
    expect(speakerLabel("coordinator")).toBe("统筹");
    expect(speakerLabel("lead-13")).toBe("组长");
    expect(speakerLabel("a2")).toBe("a2");
    expect(askLine(speakerLabel("coordinator"), "question")).toBe("统筹提问");
    expect(askLine(speakerLabel("lead-13"), "question")).toBe("组长提问");
    expect(askLine(speakerLabel("a2"), "approval")).toBe("a2 请求权限");
  });
});

describe("who asks, in each language", () => {
  afterEach(() => setLocale("zh-CN"));
  it.each<[Locale, string[]]>([
    ["zh-CN", ["统筹提问", "统筹请你回复", "组长请求权限", "a2 请求权限", "小统提问"]],
    ["en", ["Question from Coordinator", "Coordinator asks for your reply", "Permission request from Lead", "Permission request from a2", "Question from 小统"]],
    ["ja", ["コーディネーターからの質問", "コーディネーターから返信の依頼", "リーダーからの権限リクエスト", "a2からの権限リクエスト", "小统からの質問"]],
    ["ko", ["코디네이터의 질문", "코디네이터의 답변 요청", "리더의 권한 요청", "a2의 권한 요청", "小统의 질문"]],
  ])("%s", async (locale, want) => {
    await setLocale(locale);
    const item = (kind: WaitingItem["kind"], asker: string, thread_no: number | null) => waitingWhatOf(waitingItem("x", { kind, asker, thread_no }));
    for (const name of ["统筹", "coordinator", "leader"]) expect(item("question", name, null)).toBe(want[0]); // its default names, stored or not
    expect([item("ai_request", "统筹", null), item("approval", "lead-13", 13), item("approval", "a2", 12), item("question", "小统", null)]).toEqual(want.slice(1));
  });
});
