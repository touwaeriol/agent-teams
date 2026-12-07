<script setup lang="ts">
import { $t } from "@/i18n";
/** One 识别渠道 row: name, type, models, the masked key and its status; 测试 / 设为当前 / 编辑 / 删除 as text links. A grid row on wide screens, a card on phones. */
import { computed, ref } from "vue";
import { useAction } from "@/api/mutations";
import { voice, voiceKeys, type VoiceAdmin, type VoiceChannel } from "@/api/voice";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import { toast } from "@/lib/toast";
import { cn } from "@/lib/utils";
import { channelStatus, keyMask, modelName, routeTo, savedTestBody, typeOf, type StatusKind } from "@/lib/voice/channels";
import VoiceTypeIcon from "./VoiceTypeIcon.vue";

const props = defineProps<{ channel: VoiceChannel; admin: VoiceAdmin }>();
const emit = defineEmits<{ edit: [] }>();
const c = computed(() => props.channel);
const status = computed(() => channelStatus(c.value, props.admin.route));
const current = computed(() => status.value.kind === "current");
const typeName = computed(() => typeOf(props.admin.types, c.value.type)?.name ?? c.value.type);
const models = computed(() => c.value.models.map((m) => modelName(props.admin.types, c.value.type, m)).join("、"));
const confirming = ref(false);

/** 当前: a solid dark pill; 可用: green outline; 不可用: red; 未填 Key: amber. */
const PILL: Record<StatusKind, string> = {
  current: "border-foreground bg-foreground text-background",
  usable: "border-ok/60 text-ok",
  unusable: "border-bad/60 text-bad",
  no_key: "border-warn/60 text-warn",
};

const invalidate = [voiceKeys.admin, voiceKeys.config];
const test = useAction(() => voice.test(savedTestBody(c.value, props.admin.route)), {
  onSuccess: (r) => (r.ok ? toast.success($t("{name} 连接成功，{ms} ms", { name: c.value.name, ms: r.latency_ms })) : toast.error($t("测试没有通过"))),
});
const makeCurrent = useAction(() => voice.save({ enabled: props.admin.enabled, route: routeTo(c.value, props.admin.types) }), {
  invalidate,
  success: () => $t("已切换到 {name}", { name: c.value.name }),
});
const remove = useAction(() => voice.removeChannel(c.value.id), { invalidate, success: $t("渠道已删除") });
</script>

<template>
  <div class="grid gap-1.5 px-4 py-3 text-[13px] md:grid-cols-[var(--voice-cols)] md:items-center md:gap-3" :data-channel="channel.name">
    <span class="flex min-w-0 items-center justify-between gap-2">
      <span class="truncate font-semibold">{{ channel.name }}</span>
      <span :class="cn('inline-flex rounded-full border px-2 py-px text-xs font-medium md:hidden', PILL[status.kind])">{{ status.label }}</span>
    </span>
    <span class="flex items-center gap-1.5"><VoiceTypeIcon :type="channel.type" :name="typeName" />{{ typeName }}</span>
    <span class="min-w-0 break-words">{{ models }}</span>
    <span class="font-mono text-xs text-muted-foreground">{{ keyMask(channel) || $t("未填") }}</span>
    <span class="hidden md:block"><span :class="cn('inline-flex rounded-full border px-2 py-px text-xs font-medium', PILL[status.kind])" data-testid="voice-channel-status">{{ status.label }}</span></span>
    <span class="flex flex-wrap items-center gap-x-3 gap-y-1 pt-1 md:justify-end md:pt-0 [&>.el-button]:!ml-0">
      <el-button link type="primary" :disabled="!channel.key_set" :loading="test.isPending.value" @click="test.mutate()">{{ $t("测试") }}</el-button>
      <el-button v-if="!current" link type="primary" :disabled="!channel.key_set || !channel.models.length" :loading="makeCurrent.isPending.value" @click="makeCurrent.mutate()">{{ $t("设为当前") }}</el-button>
      <el-button link type="primary" @click="emit('edit')">{{ $t("编辑") }}</el-button>
      <el-tooltip v-if="current" :content="$t('正在使用，先切换到其他渠道')" placement="top">
        <span><el-button link disabled>{{ $t("删除") }}</el-button></span>
      </el-tooltip>
      <el-button v-else link type="danger" @click="confirming = true">{{ $t("删除") }}</el-button>
    </span>
    <ConfirmAction v-model:open="confirming" :title="$t('删除渠道 {name}？', { name: channel.name })" :description="$t('它的 API Key 会一起删除，不能恢复。')" @confirm="remove.mutate()" />
  </div>
</template>
