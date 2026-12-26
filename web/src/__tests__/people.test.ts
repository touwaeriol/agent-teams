// @vitest-environment jsdom
import { VueQueryPlugin } from "@tanstack/vue-query";
import { mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, describe, expect, it } from "vitest";
import type { WaitingItem } from "@/api/views";
import ApprovalCard from "@/components/app/cards/ApprovalCard.vue";
import { waitingWhatOf } from "@/components/app/cards/waiting";
import { setLocale, type Locale } from "@/i18n";

import { personLine, coordinatorTitle, isLeadHandle, ownName, personName, speakerLabel } from "@/lib/people";
import { cardLabel } from "@/lib/pending";
import { coordinatorState } from "@/pages/main/logic";
import { question, waitingItem } from "./fixtures";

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
    expect(personLine(speakerLabel("coordinator"), "question")).toBe("统筹提问");
    expect(personLine(speakerLabel("lead-13"), "question")).toBe("组长提问");
    expect(personLine(speakerLabel("a2"), "approval")).toBe("a2 请求权限");
  });
});

describe("the coordinator's state and a card's title, in each language", () => {
  afterEach(() => setLocale("zh-CN"));
  it.each<[Locale, string[]]>([
    ["zh-CN", ["统筹在线", "小统离线", "lead 离线", "统筹待命", "a2 请求权限", "a2 的计划"]],
    ["en", ["Coordinator online", "小统 offline", "lead offline", "Coordinator on standby", "a2 asks permission", "a2's plan"]],
    ["ja", ["コーディネーターはオンライン", "小统はオフライン", "leadはオフライン", "コーディネーターは待機中", "a2の権限申請", "a2の計画"]],
    ["ko", ["코디네이터 온라인", "小统 오프라인", "lead 오프라인", "코디네이터 대기 중", "a2의 권한 요청", "a2의 계획"]],
  ])("%s", async (locale, want) => {
    await setLocale(locale);
    const state = (name: string, online: boolean) => coordinatorState({ employee: { name, node: { online } } } as never).text;
    const card = question("q1", { kind: "approval", asker: "a2" });
    expect([state("coordinator", true), state("小统", false), state("lead", false), coordinatorState(undefined).text]).toEqual(want.slice(0, 4));
    expect(cardLabel({ ...card, detail: { ...card.detail, tool_name: "ExitPlanMode" } })).toBe(want[5]);
    const w = mount(ApprovalCard, { props: { cid: "c1", pid: "p1", question: card }, global: { plugins: [ElementPlus, VueQueryPlugin] } });
    expect(w.get("section").attributes("aria-label")).toBe(want[4]);
    expect(w.get("section > div > span").text()).toMatch(new RegExp(`^${want[4]}( · .*)?$`));
  });
});

describe("who asks, in each language", () => {
  afterEach(() => setLocale("zh-CN"));
  it.each<[Locale, string[]]>([
    ["zh-CN", ["统筹提问", "统筹请你回复", "组长请求权限", "a2 请求权限", "小统提问"]],
    ["en", ["Coordinator asks", "Coordinator awaits your reply", "Lead asks permission", "a2 asks permission", "小统 asks"]],
    ["ja", ["コーディネーターの質問", "コーディネーターの返信依頼", "リーダーの権限申請", "a2の権限申請", "小统の質問"]],
    ["ko", ["코디네이터의 질문", "코디네이터의 답변 요청", "리더의 권한 요청", "a2의 권한 요청", "小统의 질문"]],
  ])("%s", async (locale, want) => {
    await setLocale(locale);
    const item = (kind: WaitingItem["kind"], asker: string, thread_no: number | null) => waitingWhatOf(waitingItem("x", { kind, asker, thread_no }));
    for (const name of ["统筹", "coordinator", "leader"]) expect(item("question", name, null)).toBe(want[0]); // its default names, stored or not
    expect([item("ai_request", "统筹", null), item("approval", "lead-13", 13), item("approval", "a2", 12), item("question", "小统", null)]).toEqual(want.slice(1));
  });
});
