<script setup lang="ts">
import { $t } from "@/i18n";
/** One 识别渠道 row: name, type, models, the masked key and its status; 测试 / 设为当前 / 编辑 / 删除. A grid row on wide screens, stacked on phones. */
import { computed } from "vue";
import { useAction } from "@/api/mutations";
import { voice, voiceKeys, type VoiceAdmin, type VoiceChannel } from "@/api/voice";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import StatusBadge from "@/components/common/StatusBadge.vue";
import { toast } from "@/lib/toast";
import { channelStatus, keyMask, modelName, routeTo, savedTestBody, typeOf } from "@/lib/voice/channels";

const props = defineProps<{ channel: VoiceChannel; admin: VoiceAdmin }>();
const emit = defineEmits<{ edit: [] }>();
const c = computed(() => props.channel);
const status = computed(() => channelStatus(c.value, props.admin.route));
const typeName = computed(() => typeOf(props.admin.types, c.value.type)?.name ?? c.value.type);
const models = computed(() => c.value.models.map((m) => modelName(props.admin.types, c.value.type, m)).join("、"));

const invalidate = [voiceKeys.admin, voiceKeys.config];
const test = useAction(() => voice.test(savedTestBody(c.value, props.admin.route)), {
  onSuccess: (r) => (r.ok ? toast.success($t("{name} 可以用：耗时 {ms} ms", { name: c.value.name, ms: r.latency_ms })) : toast.error($t("测试没有通过"))),
});
const makeCurrent = useAction(() => voice.save({ enabled: props.admin.enabled, route: routeTo(c.value, props.admin.types) }), {
  invalidate,
  success: () => $t("已切换到 {name}", { name: c.value.name }),
});
const remove = useAction(() => voice.removeChannel(c.value.id), { invalidate, success: $t("渠道已删除") });
</script>

<template>
  <div class="grid gap-1.5 px-4 py-3 text-[13px] md:grid-cols-[var(--voice-cols)] md:items-center md:gap-3" :data-channel="channel.name">
    <span class="flex min-w-0 items-center gap-2">
      <span class="truncate font-medium">{{ channel.name }}</span>
      <StatusBadge class="md:hidden" :tone="status.tone" :label="status.label" dot />
    </span>
    <span class="text-muted-foreground md:text-foreground">{{ typeName }}</span>
    <span class="min-w-0 break-words">{{ models }}</span>
    <span class="font-mono text-xs text-muted-foreground">{{ keyMask(channel) || $t("未填") }}</span>
    <span class="hidden md:block"><StatusBadge :tone="status.tone" :label="status.label" dot /></span>
    <span class="flex flex-wrap gap-1.5 pt-1 md:justify-end md:pt-0 [&>.el-button]:!ml-0">
      <el-button size="small" :disabled="!channel.key_set" :loading="test.isPending.value" @click="test.mutate()">{{ $t("测试") }}</el-button>
      <el-button v-if="!status.current" size="small" :disabled="!channel.key_set || !channel.models.length" :loading="makeCurrent.isPending.value" @click="makeCurrent.mutate()">{{ $t("设为当前") }}</el-button>
      <el-button size="small" @click="emit('edit')">{{ $t("编辑") }}</el-button>
      <el-tooltip v-if="status.current" :content="$t('正在使用的渠道不能删除，先切换到别的渠道')" placement="top">
        <span><el-button size="small" disabled>{{ $t("删除") }}</el-button></span>
      </el-tooltip>
      <ConfirmAction
        v-else
        :title="$t('删除渠道 {name}？', { name: channel.name })"
        :description="$t('它的 API Key 会一起删除，不能恢复。')"
        size="small"
        @confirm="remove.mutate()"
      >{{ $t("删除") }}</ConfirmAction>
    </span>
  </div>
</template>
