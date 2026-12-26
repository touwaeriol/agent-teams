// Interface language: every locale file matches zh-CN (the generated source), every message
// compiles, and the account choice / browser language pick the right language.
import { execFileSync } from "node:child_process";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createI18n } from "vue-i18n";
import zh from "@/i18n/locales/zh-CN.json";
import en from "@/i18n/locales/en.json";
import ko from "@/i18n/locales/ko.json";
import ja from "@/i18n/locales/ja.json";
import { applyChoice, currentLocale, detectLocale, resolveLocale, serverText, setLocale, syncAccountLocale } from "@/i18n";
import { toApiError } from "@/api/client";
import { statusBubble } from "@/lib/bubble";
import { messageText } from "@/lib/chat";
import { modeRows } from "@/lib/sessionControls";
import { sessionText } from "@/components/app/session/session";

const LOCALES: Record<string, Record<string, string>> = { en, ko, ja };
const params = (s: string) => [...s.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort();

describe("locale files", () => {
  it("zh-CN.json is in sync with the $t calls and no locale misses a key", () => {
    const script = path.resolve(__dirname, "../../scripts/i18n-extract.mjs");
    expect(() => execFileSync(process.execPath, [script, "--check"], { stdio: "pipe" })).not.toThrow();
  });

  it.each(Object.keys(LOCALES))("%s has every key with the same placeholders", (lang) => {
    const msgs = LOCALES[lang];
    for (const [key] of Object.entries(zh)) {
      expect(msgs[key], `${lang}: ${key}`).toBeTypeOf("string");
      expect(params(msgs[key]), `${lang}: ${key}`).toEqual(params(key));
    }
  });

  it("every message compiles and renders without warnings", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    const i18n = createI18n({
      legacy: false,
      locale: "zh-CN",
      // By name only: a locale that still misses keys is for the test above to report, not a type error.
      messages: { "zh-CN": zh, ...(LOCALES as unknown as Record<"en" | "ko" | "ja", typeof zh>) },
      warnHtmlMessage: false,
      messageResolver: (obj, p) => ((obj as Record<string, unknown>)[p] as string | undefined) ?? null,
    });
    for (const lang of ["zh-CN", "en", "ko", "ja"]) {
      i18n.global.locale.value = lang as "zh-CN";
      for (const key of Object.keys(zh)) {
        const values = Object.fromEntries(params(key).map((p) => [p, `<${p}>`]));
        const out = i18n.global.t(key, values);
        for (const p of params(key)) expect(out, `${lang}: ${key}`).toContain(`<${p}>`);
      }
    }
    expect(warn).not.toHaveBeenCalled();
    expect(error).not.toHaveBeenCalled();
    warn.mockRestore();
    error.mockRestore();
  });
});

describe("choosing the language", () => {
  afterEach(() => setLocale("zh-CN"));

  it("detects the browser language", () => {
    expect(detectLocale(["zh-TW", "en"])).toBe("zh-CN");
    expect(detectLocale(["ko-KR"])).toBe("ko");
    expect(detectLocale(["ja"])).toBe("ja");
    expect(detectLocale(["fr-FR", "en-US"])).toBe("en");
    expect(detectLocale(["de"])).toBe("en");
    expect(detectLocale([])).toBe("zh-CN");
  });

  it("an explicit choice wins over the browser", () => {
    expect(resolveLocale("ja")).toBe("ja");
    expect(resolveLocale("xx")).toBe(detectLocale());
  });

  it("reloads only when the account language differs from the page's", async () => {
    await setLocale("en");
    const reload = vi.fn();
    expect(syncAccountLocale("en", reload)).toBe(false);
    expect(reload).not.toHaveBeenCalled();
    expect(syncAccountLocale("ko", reload)).toBe(true);
    expect(reload).toHaveBeenCalledOnce();
    applyChoice("en", reload);
    expect(reload).toHaveBeenCalledOnce();
    applyChoice("ja", reload);
    expect(reload).toHaveBeenCalledTimes(2);
  });

  it("speaks of sessions in each language", async () => {
    await setLocale("zh-CN");
    expect(sessionText("组长正在阅读任务…")).toBe("员工正在阅读任务…");
    await setLocale("en");
    expect(currentLocale()).toBe("en");
    expect(sessionText("The lead is reading the task…")).toBe("The employee is reading the task…");
    await setLocale("ja");
    expect(sessionText("リーダーがタスクを読んでいます…")).toBe("スタッフがタスクを読んでいます…");
  });
});

describe("server messages", () => {
  afterEach(() => setLocale("zh-CN"));

  it("shows platform lines from meta.text, and old lines as stored", async () => {
    await setLocale("en");
    const text = { key: "{who}取消了定时任务「{name}」。", params: { who: "组长", name: "daily" }, nested: { who: { key: "组长" } } };
    expect(messageText({ content: "组长取消了定时任务「daily」。", meta: { text } })).toBe('Lead cancelled the schedule "daily".'.replace("Lead", en["组长"]));
    expect(messageText({ content: "旧的提示", meta: {} })).toBe("旧的提示");
    const renamed = { key: "已转发 {n} 条消息，新开讨论串 #{no} · {title}", params: { n: "2", no: "7", title: "Login" } };
    expect(messageText({ content: "", meta: { text: renamed } })).toBe("Forwarded 2 messages to a new task #7 · Login");
  });

  it("translates platform bubbles and mode labels, leaving employee text alone", async () => {
    await setLocale("en");
    expect(statusBubble("排队等工位")).toBe("Waiting for a desk");
    expect(statusBubble("领取 T-12")).toBe("Claiming T-12");
    expect(statusBubble("正在改登录页")).toBe("正在改登录页");
    const [row] = modeRows([{ id: "plan", label: "计划", hint: "只读代码、给出计划，不改文件", applies: "now" }]);
    expect(row.label).toBe(en["计划"]);
    expect(row.hint).toBe("Only reads code and gives a plan; doesn't change files");
  });

  it("shows the server's key + params in the interface language", async () => {
    await setLocale("en");
    const e = toApiError(409, { detail: "已经有叫 alpha 的项目了", code: "project_exists", message: { key: "已经有叫 {name} 的项目了", params: { name: "alpha" } } });
    expect(e.message).toBe("A project named alpha already exists");
    expect(e.code).toBe("project_exists");
  });

  it("a one-field error is said once; other field problems follow the summary", async () => {
    await setLocale("en");
    const one = { key: "没有这个岗位：{role}", params: { role: "dev" } };
    expect(toApiError(422, { detail: "没有这个岗位：dev", message: one, fields: [{ path: "role", message: "没有这个岗位：dev", text: one }] }).message).toBe("No such role: dev");
    const two = toApiError(422, { detail: "参数不正确", message: { key: "参数不正确" }, fields: [{ path: "name", message: "名称不能为空" }] });
    expect(two.message).toBe("Invalid parameters: Name can't be empty");
    expect(two.fields[0].message).toBe("Name can't be empty");
  });

  it("an unknown key (newer server, upstream text) shows as rendered text, never compiled", async () => {
    await setLocale("en");
    expect(serverText({ key: "上游说 {why} @x | y", params: { why: "boom" } })).toBe("上游说 boom @x | y");
    expect(serverText(null, "原文")).toBe("原文");
    expect(toApiError(502, { detail: "git: exit 128" }).message).toBe("git: exit 128");
  });
});
