<script setup lang="ts">
/**
 * The agent of the box's employee (project coordinator or thread lead) as a chip that opens the
 * switch menu (#143, #151; a popover on the desktop, a bottom sheet on phones). Same-runtime picks
 * go out at once; a cross-runtime pick asks first (the session ends and a new one on the other
 * runtime gets the whole transcript), with 本轮结束后 / 立即 while the employee is mid-turn. A pick
 * lasts (the coordinator's is the project setting, a lead's stays on the thread) and the chip shows
 * it as soon as the PUT returns. The chip shows the agent, model and effort, a switch being sent,
 * one waiting for the turn, one handing off (the old record being read), or no node. Hidden until the conversation's model is loaded.
 */
import { AlertTriangle, ArrowRight, ChevronDown, Clock, Loader2, Pin } from "lucide-vue-next";
import { useQueryClient } from "@tanstack/vue-query";
import { computed, ref } from "vue";
import { conversations } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useConversationModel, useCoordinator, useRoles, useThread } from "@/api/queries";
import BottomSheet from "@/components/common/BottomSheet.vue";
import FormDialog from "@/components/common/FormDialog.vue";
import { $t } from "@/i18n";
import { isWorking } from "@/lib/live";
import { useIsMobile } from "@/lib/media";
import { agentText, chipOf, crossRuntime, currentAgent, effortBody, RESET_BODY, resultText, scopeRole, switchBody, type AgentChoice, type ChipKind, type Effort, type ModelState, type SwitchBody, type When } from "@/lib/modelSwitch";
import { runtimeLabel } from "@/lib/runtimes";
import { cn } from "@/lib/utils";
import RuntimeModelMenu from "../models/RuntimeModelMenu.vue";
import type { AssistOptions } from "./useComposerAssist";

const props = defineProps<{ assist: AssistOptions }>();
const q = useConversationModel(() => props.assist.cid);
const state = computed(() => q.data.value as ModelState | undefined);
const coordinator = computed(() => state.value?.scope === "coordinator");
const roles = useRoles();
const role = computed(() => scopeRole(roles.data.value?.roles, state.value?.scope));
const thread = useThread(() => (state.value && !coordinator.value ? props.assist.cid : ""));
const coord = useCoordinator(() => (coordinator.value ? props.assist.pid : ""));
const employee = computed(() => (coordinator.value ? coord.data.value?.employee : thread.data.value?.members.find((m) => m.tier === "lead")));
const working = computed(() => Boolean(state.value?.live && employee.value && isWorking(employee.value)));
const who = computed(() => (coordinator.value ? $t("统筹") : $t("组长")));
const title = computed(() => (coordinator.value ? $t("切换统筹的模型") : $t("切换组长的模型")));

const narrow = useIsMobile();
const open = ref(false);
const sent = ref<SwitchBody | null>(null);
const chip = computed(() => (state.value?.runtime ? chipOf(state.value, sent.value) : null));
const ICONS: Partial<Record<ChipKind, unknown>> = { pinned: Pin, sending: Loader2, handing_off: Loader2, after_turn: Clock, no_node: AlertTriangle };
const TONES: Record<ChipKind, string> = {
  default: "bg-raised text-muted-foreground hover:text-foreground",
  pinned: "border-[#D6D3CC] bg-panel text-foreground",
  sending: "bg-raised text-muted-foreground",
  handing_off: "bg-raised text-muted-foreground",
  after_turn: "bg-[#FEF3C7] text-[#B45309]",
  no_node: "bg-[#FEF3C7] text-[#B45309]",
};

const client = useQueryClient();
const put = useAction((body: SwitchBody) => conversations.setModel(props.assist.cid, body), {
  invalidate: () => [keys.conversationModel(props.assist.cid), ...(coordinator.value ? [keys.project(props.assist.pid)] : [])],
  success: (r) => resultText(r, Boolean(sent.value?.reset)),
  onSuccess: (r) => {
    // The server's view right after the change: a handoff shows as one until the new session takes.
    if (r?.state) client.setQueryData(keys.conversationModel(props.assist.cid), r.state);
    sent.value = null;
    open.value = confirm.value = false;
  },
});
function send(body: SwitchBody) {
  if (put.isPending.value) return;
  sent.value = body;
  put.mutate(body, { onError: () => (sent.value = null) });
}

/** The cross-runtime pick waiting for the confirmation. */
const target = ref<{ choice: AgentChoice; model: string } | null>(null);
const confirm = ref(false);
const when = ref<When>("after_turn");
function pick(choice: AgentChoice, model: string, w?: When) {
  if (w || !state.value || !crossRuntime(state.value, choice)) return send(switchBody(choice, model, w));
  target.value = { choice, model };
  when.value = "after_turn";
  open.value = false;
  confirm.value = true;
}
const setEffort = (effort: Effort) => state.value && send(effortBody(state.value, effort));
const submitConfirm = () => target.value && send(switchBody(target.value.choice, target.value.model, working.value ? when.value : undefined));
const from = computed(() => (state.value ? agentText(currentAgent(state.value).runtime, state.value.model) : ""));
const to = computed(() => (target.value ? agentText(target.value.choice.runtime, target.value.model || target.value.choice.model) : ""));
const toRuntime = computed(() => runtimeLabel(target.value?.choice.runtime));
const WHEN_ROWS = computed(() => [
  { id: "after_turn" as const, label: $t("本轮结束后切换（推荐）"), sub: $t("等这一轮说完，迁移的记录是完整的") },
  { id: "now" as const, label: $t("立即切换"), sub: $t("打断当前这一轮，没跑完的工具调用会标成「被打断」") },
]);
const chipClass = "inline-flex h-6 max-w-[16rem] shrink-0 items-center gap-1 rounded-full border border-transparent px-2 text-[11px] leading-4 whitespace-nowrap";
</script>

<template>
  <template v-if="state && chip">
    <el-popover v-if="!narrow" v-model:visible="open" trigger="click" placement="top-start" :width="350" popper-class="at-session-menu !p-1.5">
      <template #reference>
        <button type="button" :class="cn(chipClass, TONES[chip.kind])" data-testid="composer-model" :data-state="chip.kind" :title="chip.tip" :aria-label="chip.tip" aria-haspopup="menu" :aria-expanded="open">
          <component :is="ICONS[chip.kind]" v-if="ICONS[chip.kind]" :class="cn('size-3 shrink-0', (chip.kind === 'sending' || chip.kind === 'handing_off') && 'animate-spin')" />
          <span class="truncate">{{ chip.text }}</span>
          <ChevronDown class="size-3 shrink-0" />
        </button>
      </template>
      <RuntimeModelMenu :state="state" :role="role" :title="title" :disabled="put.isPending.value" @pick="pick" @effort="setEffort" @reset="send(RESET_BODY)" />
    </el-popover>
    <template v-else>
      <button type="button" :class="cn(chipClass, TONES[chip.kind])" data-testid="composer-model" :data-state="chip.kind" :title="chip.tip" :aria-label="chip.tip" @click="open = true">
        <component :is="ICONS[chip.kind]" v-if="ICONS[chip.kind]" :class="cn('size-3 shrink-0', (chip.kind === 'sending' || chip.kind === 'handing_off') && 'animate-spin')" />
        <span class="truncate">{{ chip.text }}</span>
        <ChevronDown class="size-3 shrink-0" />
      </button>
      <BottomSheet v-model:open="open" fit :title="title">
        <RuntimeModelMenu :state="state" :role="role" :title="title" :disabled="put.isPending.value" touch class="pb-2" @pick="pick" @effort="setEffort" @reset="send(RESET_BODY)" />
      </BottomSheet>
    </template>
    <FormDialog v-model:open="confirm" :title="$t('把{who}切换到 {runtime}？', { who, runtime: toRuntime })" :submit-label="$t('切换')" cancelable :busy="put.isPending.value" @submit="submitConfirm">
      <div class="flex flex-wrap items-center gap-2 text-[13px]" data-testid="switch-confirm">
        <span class="rounded-lg border bg-raised px-2.5 py-1">{{ from }}</span>
        <ArrowRight class="size-4 text-muted-foreground" />
        <span class="rounded-lg border bg-raised px-2.5 py-1 font-medium">{{ to }}</span>
      </div>
      <p class="text-[13px] leading-[22px]">
        {{ state.live
          ? $t("换 runtime 没办法沿用原来的会话。平台会结束当前会话，在 {runtime} 上新开一个，并把完整的会话记录迁移过去：你的消息、{who}的回复、工具调用和结果、思考摘要都会带上。", { runtime: toRuntime, who })
          : $t("{who}现在没有打开的会话：下一条消息就用 {runtime}，并迁移之前的会话记录。", { runtime: toRuntime, who }) }}
      </p>
      <p class="text-xs leading-5 text-muted-foreground">{{ coordinator ? $t("会保存到项目设置，统筹之后一直用它，直到再切换；不改岗位配置。") : $t("已经派出的子代理不受影响，结果照常送到新会话。本讨论串的组长之后一直用它，直到再切换；不改岗位配置。") }}</p>
      <p v-if="target && !target.choice.ready" class="text-xs leading-5 text-[#B45309]">{{ $t("{runtime} 现在没有可用节点，切换后会等有节点再开会话。", { runtime: toRuntime }) }}</p>
      <div v-if="working" class="flex flex-col gap-2" role="radiogroup" :aria-label="$t('什么时候切换')">
        <label v-for="r in WHEN_ROWS" :key="r.id" :class="cn('flex cursor-pointer items-start gap-2.5 rounded-lg border px-3 py-2 text-[13px]', when === r.id && 'border-[#2563EB] bg-[#EFF6FF]')">
          <input v-model="when" type="radio" name="switch-when" :value="r.id" class="mt-1" />
          <span class="flex flex-col leading-5">
            <span class="font-medium">{{ r.label }}</span>
            <span class="text-xs text-muted-foreground">{{ r.sub }}</span>
          </span>
        </label>
      </div>
    </FormDialog>
  </template>
</template>
