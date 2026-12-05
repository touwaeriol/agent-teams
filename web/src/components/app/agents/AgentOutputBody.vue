<script setup lang="ts">
// The inside of a run's output panel (AgentOutput.vue, #119): its instruction, result, the tail
// of its output (kept live from the session stream while it runs), its recent activity, and a box
// to send it a message (the lead gets a copy).
import { $t } from "@/i18n";
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { threads as threadActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useActorActivity, useAgent } from "@/api/queries";
import { openEventStream } from "@/api/sse";
import Disclosure from "@/components/common/Disclosure.vue";
import Loading from "@/components/common/Loading.vue";
import { appendTail, defLine, runBusy, runLook, runMessageable, sessionStreamPath } from "./agents";

const props = defineProps<{ tid: string; handle: string; focusMessage?: boolean }>();
const detail = useAgent(() => props.tid, () => props.handle);
const run = computed(() => detail.data.value);
const look = computed(() => (run.value ? runLook(run.value.status) : null));
const activity = useActorActivity(() => props.tid, () => props.handle);
const lines = computed(() => activity.data.value?.items ?? []);

// The live tail: the stored tail, then the session's deltas while the run is busy.
const live = ref("");
watch(
  () => run.value?.output_tail,
  (t) => (live.value = t ?? ""),
  { immediate: true },
);
let close: (() => void) | null = null;
const stop = () => (close?.(), (close = null));
watch(
  () => (run.value && runBusy(run.value) ? run.value.session_id : null),
  (sid) => {
    stop();
    if (!sid) return;
    close = openEventStream({
      url: sessionStreamPath(sid),
      events: ["delta"],
      onEvent: (_type, data) => (live.value = appendTail(live.value, (data as { text?: string }).text ?? "")),
      onState: () => {},
    });
  },
  { immediate: true },
);
onBeforeUnmount(stop);

const text = ref("");
const box = ref<HTMLTextAreaElement | null>(null);
onMounted(() => props.focusMessage && setTimeout(() => box.value?.focus(), 50));
const send = useAction((content: string) => threadActions.messageAgent(props.tid, props.handle, content), {
  invalidate: () => [keys.agents(props.tid)],
  success: () => $t("已发给 {name}", { name: props.handle }),
  onSuccess: () => (text.value = ""),
});
const submit = () => text.value.trim() && !send.isPending.value && send.mutate(text.value.trim());
</script>

<template>
  <Loading v-if="!run" class="py-6" />
  <div v-else class="flex min-h-full flex-col gap-3 text-[13px]" data-agent-output>
    <span class="flex flex-wrap items-center gap-x-1 text-xs text-muted-foreground">
      <span :style="{ color: look?.tone }">{{ look?.label }}</span>
      <span>· {{ defLine(run) }}</span>
      <span v-if="run.node_name">· {{ run.node_name }}</span>
      <span v-if="run.branch" class="font-mono">· {{ run.branch }}</span>
    </span>
    <Disclosure :summary="$t('指令')">
      <p class="at-wrap whitespace-pre-wrap">{{ run.instruction }}</p>
    </Disclosure>
    <section v-if="run.result?.summary" class="flex flex-col gap-1">
      <span class="text-xs text-muted-foreground">{{ $t("结果") }}</span>
      <p class="at-wrap whitespace-pre-wrap">{{ run.result.summary }}</p>
      <ul v-if="run.result.checks?.length" class="flex flex-col gap-0.5 text-xs">
        <li v-for="c in run.result.checks" :key="c.command" :class="c.ok ? 'text-[#2E7D4F]' : 'text-destructive'">
          {{ c.ok ? "✓" : "✗" }} <code class="font-mono">{{ c.command }}</code>
        </li>
      </ul>
    </section>
    <section class="flex min-h-0 flex-col gap-1">
      <span class="text-xs text-muted-foreground">{{ $t("输出") }}</span>
      <pre v-if="live" class="scroll-thin max-h-[40vh] overflow-auto whitespace-pre-wrap rounded-md bg-raised p-2 font-mono text-[11px] leading-relaxed" data-output-tail>{{ live }}</pre>
      <span v-else class="text-xs text-muted-foreground">{{ $t("还没有输出") }}</span>
    </section>
    <section v-if="lines.length" class="flex flex-col gap-0.5">
      <span class="text-xs text-muted-foreground">{{ $t("最近动态") }}</span>
      <span v-for="(a, i) in lines" :key="i" class="at-wrap text-xs text-[#4A4843]">{{ a.text }}</span>
    </section>
    <form v-if="runMessageable(run)" class="mt-auto flex items-end gap-2 border-t pt-3" @submit.prevent="submit">
      <textarea
        ref="box"
        v-model="text"
        rows="2"
        maxlength="50000"
        :aria-label="$t('发给 {name}', { name: run.handle })"
        :placeholder="$t('发给 {name}（组长会收到抄送）', { name: run.handle })"
        class="min-h-[44px] flex-1 resize-none rounded-md border bg-background px-2 py-1.5 text-[13px] outline-none focus:border-foreground/40"
        @keydown.enter.exact.prevent="submit"
      />
      <el-button type="primary" native-type="submit" :disabled="!text.trim()" :loading="send.isPending.value">{{ $t("发送") }}</el-button>
    </form>
  </div>
</template>
