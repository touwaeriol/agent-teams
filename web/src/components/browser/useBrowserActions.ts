import { useQueryClient } from "@tanstack/vue-query";
import { browsers, conversations } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, threadKeys, waitingKeys } from "@/api/queries";
import { upsert } from "@/api/events";
import type { BrowserSetup, BrowserTab, BrowserView, ConversationBrowsers } from "@/api/views";
import { $t } from "@/i18n";
import { browserName, browsersIn, goesOn, HELP_ANSWER, tabsIn } from "@/lib/browser/browsers";
import { toast } from "@/lib/toast";
import { markAnswered } from "./viewer";

/** What the user does with a conversation's browsers. A change shows at once from the answer; the list is fetched again after it. */
export function useBrowserActions(cid: () => string) {
  const qc = useQueryClient();
  const invalidate = () => [keys.browsers(cid())];
  const change = (fn: (list: BrowserView[]) => BrowserView[]) =>
    qc.setQueryData<ConversationBrowsers | null>(keys.browsers(cid()), (c) => c && { ...c, browsers: fn(browsersIn(c)) });
  const changeTabs = (id: string, fn: (tabs: BrowserTab[]) => BrowserTab[]) => change((list) => list.map((b) => (b.id === id ? { ...b, tabs: fn(tabsIn(b)) } : b)));
  const put = (b: BrowserView) => change((list) => upsert(list, b));
  return {
    create: useAction((v: { kind: "task" | "incognito"; setup?: BrowserSetup }) => browsers.create(cid(), v), { invalidate, onSuccess: put }),
    open: useAction((id: string) => browsers.open(id), { invalidate, onSuccess: put }),
    close: useAction((b: BrowserView) => browsers.close(b.id).then(() => b), {
      invalidate,
      success: (b) => $t("{name}已关闭并清空", { name: browserName(b) }),
      onSuccess: (b) => change((list) => list.filter((x) => x.id !== b.id)),
    }),
    addTab: useAction((id: string) => browsers.addTab(id, cid()), { invalidate, onSuccess: (tab, id) => changeTabs(id, (tabs) => upsert(tabs, tab)) }),
    closeTab: useAction((v: { browser: string; tab: string }) => browsers.closeTab(v.browser, v.tab), { invalidate, onSuccess: (_r, v) => changeTabs(v.browser, (tabs) => tabs.filter((t) => t.id !== v.tab)) }),
  };
}

export interface HelpReply {
  id: string;
  skipped: boolean;
  /** Who goes on. */
  who: string;
}
/** Answers a request for help: 完成了, or 跳过. */
export function useAnswerHelp(at: () => { cid: string; pid: string }) {
  return useAction((v: HelpReply) => conversations.answer(at().cid, v.id, v.skipped ? HELP_ANSWER.skipped : HELP_ANSWER.done), {
    invalidate: () => [keys.questions(at().cid), keys.agents(at().cid), keys.browsers(at().cid), ...waitingKeys(at().pid), ...threadKeys(at().pid, at().cid)],
    onSuccess: (_q, v) => {
      markAnswered(v.id);
      toast.success(goesOn(v.who));
    },
  });
}
