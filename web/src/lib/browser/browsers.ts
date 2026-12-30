// A conversation's browsers and tabs in words: whose a tab is, what state it is in, which one to show.
import type { BrowserTab, BrowserView, ConversationBrowsers } from "@/api/views";
import { $t } from "@/i18n";
import { isLeadHandle, personPrefix, speakerLabel } from "@/lib/people";
import type { HelpRequest } from "./requests";

export type BrowserKind = BrowserView["kind"];
/** reconnecting: this page lost the picture; the browser itself goes on. */
export type StagePhase = BrowserView["phase"] | "reconnecting";
export interface Located {
  browser: BrowserView;
  tab: BrowserTab;
}

export const browsersIn = (c: ConversationBrowsers | null | undefined): BrowserView[] => (Array.isArray(c?.browsers) ? c.browsers : []);
export const tabsIn = (b: BrowserView | undefined): BrowserTab[] => b?.tabs ?? [];
export const located = (c: ConversationBrowsers | null | undefined): Located[] => browsersIn(c).flatMap((browser) => tabsIn(browser).map((tab) => ({ browser, tab })));

/** The tab to show when none is named: one that waits for the user, else one something happens in. */
export const mainTab = (list: Located[]): Located | undefined => list.find((l) => l.tab.asking) ?? list.find((l) => l.tab.busy) ?? list[0];

/** What a key (a tab's or a browser's id) shows; anything unknown shows the main tab. */
export function resolve(c: ConversationBrowsers | null | undefined, key: string): { browser: BrowserView | undefined; tab: BrowserTab | undefined } {
  const all = located(c);
  const named = all.find((l) => l.tab.id === key);
  if (named) return named;
  const picked = browsersIn(c).find((b) => b.id === key);
  const main = mainTab(picked ? all.filter((l) => l.browser === picked) : all);
  return { browser: picked ?? main?.browser ?? browsersIn(c)[0], tab: main?.tab };
}

const sameEmployee = (a: string, b: string) => a === b || (isLeadHandle(a) && isLeadHandle(b));
const newestOf = (list: Located[], who: string) => list.filter((l) => l.tab.who !== "" && sameEmployee(l.tab.who, who)).at(-1);
/** The tab an employee is at: the one it is busy in, else its newest. */
export function tabOf(c: ConversationBrowsers | null | undefined, who: string): Located | undefined {
  const all = located(c);
  return newestOf(all.filter((l) => l.tab.busy), who) ?? newestOf(all, who);
}
/** What a card in the chat opens: its tab, or once that is closed the newest its employee has. */
export function cardTab(c: ConversationBrowsers | null | undefined, tab: string, author: string): Located | undefined {
  const all = located(c);
  return all.find((l) => l.tab.id === tab) ?? newestOf(all, author);
}

const KIND_NAMES: Record<BrowserKind, string> = { project: $t("项目浏览器"), task: $t("独立浏览器"), session: $t("会话浏览器"), incognito: $t("无痕浏览器") };
/** Of its own kind it is told apart by number when it has no name. */
export function browserName(b: BrowserView, all: readonly BrowserView[] = []): string {
  if (b.name) return b.name;
  const n = all.filter((x) => x.kind === b.kind && !x.name).findIndex((x) => x.id === b.id);
  return n > 0 ? `${KIND_NAMES[b.kind]} ${n + 1}` : KIND_NAMES[b.kind];
}
/** The task's own ones can be closed; the project's and a session's belong to it. */
export const removable = (b: BrowserView): boolean => b.kind === "task" || b.kind === "incognito";

export const isPhone = (b: BrowserView | undefined): boolean => b?.setup.device === "phone";
const DEFAULT_SIZE = { desktop: { w: 1280, h: 800 }, phone: { w: 390, h: 844 } };
export function sizeOf(b: BrowserView | undefined): { w: number; h: number } {
  const def = DEFAULT_SIZE[isPhone(b) ? "phone" : "desktop"];
  return { w: b?.setup.width || def.w, h: b?.setup.height || def.h };
}

/** A page of an employee's own machine comes as http://<node>.localhost: shown as the localhost it is there. */
const localName = (url: string): string => url.replace(/^(https?:\/\/)[\w-]+\.localhost(?=[:/]|$)/, "$1localhost");
/** An address as people read it: no scheme, no trailing slash. */
export const shortUrl = (url: string): string => (url === "about:blank" ? "" : localName(url).replace(/^https?:\/\//, "").replace(/\/$/, ""));
export const isBlank = (url: string): boolean => !url || url === "about:blank";
export const tabTitle = (t: BrowserTab): string => t.title || shortUrl(t.url) || $t("新标签页");

const LOCAL_HOST = /^(localhost|[\w-]+\.localhost|127\.0\.0\.1|\[::1\])(?=[:/]|$)/i;
/** What was typed into the address bar as an address: https unless it says so, http for this machine; "" when it is none. */
export function typedUrl(text: string): string {
  const t = text.trim();
  if (!t) return "";
  const url = /^https?:\/\//i.test(t) ? t : `${LOCAL_HOST.test(t) ? "http" : "https"}://${t}`;
  try {
    return new URL(url).href;
  } catch {
    return "";
  }
}

/** Who uses a tab, as the app names them: the role and the handle; the lead, and a session's one employee, by role alone. */
export function tabUser(b: BrowserView, t: BrowserTab): string {
  if (!t.who) return $t("你");
  if (isLeadHandle(t.who) || b.kind === "session") return t.role_title || speakerLabel(t.who);
  return [t.role_title, t.who].filter(Boolean).join(" ");
}
export const tabMark = (b: BrowserView, t: BrowserTab): string => (t.who && !isLeadHandle(t.who) && b.kind !== "session" ? t.who : tabUser(b, t));

interface HelpKind {
  /** What the user is waited for: 登录. */
  what: string;
  waiting: string;
  go: string;
}
const HELP: Record<string, HelpKind> = {
  login: { what: $t("登录"), waiting: $t("等你登录"), go: $t("去登录") },
  captcha: { what: $t("验证"), waiting: $t("等你验证"), go: $t("去验证") },
  confirm: { what: $t("确认"), waiting: $t("等你确认"), go: $t("去确认") },
};
const OTHER: HelpKind = { what: $t("协助"), waiting: $t("等你处理"), go: $t("去看看") };
export const helpKind = (what: string | undefined): HelpKind => (what && Object.hasOwn(HELP, what) ? HELP[what]! : OTHER);
/** Who asks and for what, in the employee's own words. */
export const helpLine = (r: Pick<HelpRequest, "asker" | "reason">, at?: Located): string => $t("{who}：{reason}", { who: at ? tabUser(at.browser, at.tab) : speakerLabel(r.asker), reason: r.reason });
/** How the user answers a request; the same words in every language of the interface. */
export const HELP_ANSWER = { done: "done", skipped: "skipped" } as const;
export const helpAnswer = (answer: string | null): string => (answer === HELP_ANSWER.skipped ? $t("跳过") : $t("完成了"));
export const goesOn = (who: string): string => $t("{who}继续", { who: personPrefix(who) });

export interface Look {
  label: string;
  tone: string;
  dot: string;
  spin?: boolean;
}
const QUIET = { tone: "text-muted-foreground", dot: "bg-muted-foreground" };
const WAITS = { tone: "text-warn", dot: "bg-warn" };
const BUSY: Look = { label: $t("操作中"), tone: "text-ok", dot: "bg-ok" };
const PHASES: Record<StagePhase, Look> = {
  live: { label: $t("空闲"), ...QUIET },
  starting: { label: $t("正在生成"), tone: "text-info", dot: "bg-info", spin: true },
  queued: { label: $t("排队中"), ...WAITS, spin: true },
  idle: { label: $t("闲置已关闭"), ...QUIET },
  reconnecting: { label: $t("重连中"), ...WAITS, spin: true },
  failed: { label: $t("打不开"), tone: "text-destructive", dot: "bg-destructive" },
};
export function lookOf(b: BrowserView, t?: BrowserTab): Look {
  if (b.phase !== "live") return PHASES[b.phase];
  if (t?.asking) return { label: helpKind(t.asking.what).waiting, ...WAITS };
  return t?.busy ? BUSY : PHASES.live;
}

const LANGUAGE_NAMES: Record<string, string> = { "zh-CN": "简体中文", "en-US": "English", "ja-JP": "日本語", "ko-KR": "한국어" };
export const LANGUAGES = Object.entries(LANGUAGE_NAMES).map(([value, label]) => ({ value, label }));
export const TIMEZONES = [
  { value: "Asia/Shanghai", label: $t("上海") },
  { value: "Asia/Tokyo", label: $t("东京") },
  { value: "Asia/Seoul", label: $t("首尔") },
  { value: "Europe/London", label: $t("伦敦") },
  { value: "America/New_York", label: $t("纽约") },
  { value: "America/Los_Angeles", label: $t("洛杉矶") },
];

/** The line under a browser's name. */
export function describe(b: BrowserView): string {
  if (b.phase !== "live") return PHASES[b.phase].label;
  if (b.external) return $t("外部浏览器");
  if (b.kind === "project") return $t("全项目共用，保留登录");
  if (b.kind === "incognito") return $t("关掉就清空");
  if (b.kind === "session") return $t("会话结束就清空");
  const { language = "", proxy } = b.setup;
  return [LANGUAGE_NAMES[language] ?? language, isPhone(b) ? $t("手机") : $t("电脑"), proxy && $t("代理")].filter(Boolean).join(" · ");
}
