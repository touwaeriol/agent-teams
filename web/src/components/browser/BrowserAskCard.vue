<script setup lang="ts">
// An employee asks the user for help in its tab (sign in, pass a check, confirm). 去登录 opens the picture; from then on the
// button here says 完成了, like the one in the picture. Answered, it keeps what was asked and how it went. Without a browser
// service, or once the tab is closed, it can still be answered.
import { Check } from "lucide-vue-next";
import { computed } from "vue";
import { useBrowsers } from "@/api/queries";
import type { BrowserHelp, QuestionView } from "@/api/views";
import CardButton from "@/components/app/cards/CardButton.vue";
import type { CardVariant } from "@/components/app/cards/variant";
import { CARD } from "@/components/app/chatcards/style";
import { $t } from "@/i18n";
import { helpAnswer, helpKind, located, shortUrl, tabTitle, tabUser } from "@/lib/browser/browsers";
import { speakerLabel } from "@/lib/people";
import { cn } from "@/lib/utils";
import BrowserIcon from "./BrowserIcon.vue";
import { useAnswerHelp } from "./useBrowserActions";
import { looked, useOpenBrowser } from "./viewer";

const props = defineProps<{ question: QuestionView; help: BrowserHelp; variant: CardVariant; cid: string; pid: string }>();
const open = computed(() => props.question.status === "open");
const { data } = useBrowsers(() => (open.value ? props.cid : undefined));
const at = computed(() => located(data.value).find((l) => l.tab.id === props.help.target_id));
const kind = computed(() => helpKind(props.help.what));
const who = computed(() => (at.value ? tabUser(at.value.browser, at.value.tab) : speakerLabel(props.question.asker)));
const { help: goHelp } = useOpenBrowser();
const go = () => goHelp({ id: props.question.id, cid: props.cid, pid: props.pid, tab: props.help.target_id });
const answer = useAnswerHelp(() => ({ cid: props.cid, pid: props.pid }));
const busy = computed(() => answer.isPending.value);
const reply = (skipped: boolean) => answer.mutate({ id: props.question.id, skipped, who: who.value });
</script>

<template>
  <section :aria-label="`${who} · ${kind.waiting}`" :class="cn(CARD, 'flex flex-col gap-3 px-4 py-3.5')" data-browser-ask>
    <div class="flex items-start justify-between gap-3 text-[15px] leading-6">
      <span class="min-w-0"><span class="mr-2 rounded-md bg-raised px-1.5 py-0.5 align-[2px] text-[11px] text-muted-foreground">{{ kind.what }}</span>{{ question.text }}</span>
      <span v-if="open" class="shrink-0 pt-0.5 text-xs text-warn">{{ who }} · {{ kind.waiting }}</span>
    </div>
    <p v-if="!open" class="flex items-center gap-1.5 text-[13px] text-muted-foreground" data-ask-answer>
      <Check v-if="question.status === 'answered'" class="size-4" :stroke-width="1.8" aria-hidden="true" />{{ question.status === "answered" ? helpAnswer(question.answer) : $t("问题已取消") }}
    </p>
    <template v-else>
      <button v-if="at" type="button" class="flex items-center gap-3 rounded-xl bg-raised/60 p-2.5 text-left hover:bg-raised" :aria-label="$t('看标签页：{title}', { title: tabTitle(at.tab) })" @click="go">
        <span class="flex size-9 shrink-0 items-center justify-center rounded-lg border bg-panel text-muted-foreground"><BrowserIcon :browser="at.browser" class="size-[18px]" /></span>
        <span class="min-w-0 flex-1 text-xs leading-5 text-muted-foreground"><span class="block truncate text-foreground">{{ shortUrl(at.tab.url).split("?")[0] || tabTitle(at.tab) }}</span><template v-if="help.what === 'login'">{{ $t("密码只进网页，不进对话") }}</template><span v-else class="block truncate">{{ tabTitle(at.tab) }}</span></span>
      </button>
      <div class="flex items-center gap-2 [&>button]:max-sm:flex-1">
        <CardButton v-if="at && !looked.has(question.id)" kind="primary" :variant="variant" :disabled="busy" data-ask-go @click="go">{{ kind.go }}</CardButton>
        <CardButton v-else kind="primary" :variant="variant" :busy="busy" data-ask-done @click="reply(false)">{{ $t("完成了") }}</CardButton>
        <CardButton kind="outline" :variant="variant" :disabled="busy" data-ask-skip @click="reply(true)">{{ $t("跳过这一步") }}</CardButton>
      </div>
    </template>
  </section>
</template>
