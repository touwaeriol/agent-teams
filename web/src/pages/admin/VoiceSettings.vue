<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * 语音输入: the speech-to-text channels (each a type, its models and a write-only key) and the
 * route every user's mic button uses (当前使用: one channel and one of its models). Switching the
 * route or the 启用 switch saves at once.
 */
import { Plus } from "lucide-vue-next";
import { computed, ref } from "vue";
import { useAction } from "@/api/mutations";
import { useVoiceAdmin, voice, voiceKeys, type VoiceAdminInput, type VoiceChannel } from "@/api/voice";
import Card from "@/components/app/Card.vue";
import Loading from "@/components/common/Loading.vue";
import { modelName, routeChannels, routeTo } from "@/lib/voice/channels";
import VoiceChannelDialog from "./voice/VoiceChannelDialog.vue";
import VoiceChannelRow from "./voice/VoiceChannelRow.vue";
import VoiceTypeIcon from "./voice/VoiceTypeIcon.vue";

const saved = useVoiceAdmin();
const v = computed(() => saved.data.value);
const choices = computed(() => routeChannels(v.value?.channels ?? []));
const current = computed(() => v.value?.channels.find((c) => c.id === v.value?.route.channel_id));
const columns = [$t("名称"), $t("类型"), $t("模型"), "API Key", $t("状态"), $t("操作")];

const save = useAction((b: VoiceAdminInput) => voice.save(b), { invalidate: [voiceKeys.admin, voiceKeys.config], success: $t("已保存") });
const setEnabled = (enabled: boolean) => v.value && save.mutate({ enabled, route: v.value.route });
function setChannel(id: string) {
  const c = v.value?.channels.find((x) => x.id === id);
  if (v.value && c) save.mutate({ enabled: v.value.enabled, route: routeTo(c, v.value.types) });
}
const setModel = (model: string) => v.value && save.mutate({ enabled: v.value.enabled, route: { channel_id: v.value.route.channel_id, model } });

const dialogOpen = ref(false);
const editing = ref<VoiceChannel | null>(null);
function openDialog(c: VoiceChannel | null) {
  editing.value = c;
  dialogOpen.value = true;
}
</script>

<template>
  <Loading v-if="!v" />
  <Card v-else class="gap-4" data-testid="voice-settings-card">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <span class="flex flex-col gap-0.5">
        <span class="font-semibold">{{ $t("语音输入") }}</span>
        <span class="text-xs text-muted-foreground">{{ $t("开启后，所有用户的输入框旁都有麦克风按钮，说话实时转成文字。API Key 只保存在服务器上。") }}</span>
      </span>
      <label class="flex items-center gap-2.5 text-[13px]">
        <el-switch :model-value="v.enabled" :loading="save.isPending.value" :aria-label="$t('启用语音输入')" @update:model-value="(on: string | number | boolean) => setEnabled(on === true)" />
        {{ $t("启用") }}
      </label>
    </div>

    <div class="flex flex-wrap items-center gap-x-4 gap-y-2.5 rounded-xl bg-muted px-4 py-3 text-[13px]" data-testid="voice-route">
      <div class="flex w-full items-center gap-2 sm:w-auto">
        <span class="w-14 shrink-0 text-muted-foreground sm:w-auto">{{ $t("当前使用") }}</span>
        <el-select
          :model-value="v.route.channel_id || undefined"
          class="min-w-0 flex-1 sm:!w-44 sm:flex-none"
          :placeholder="choices.length ? $t('选择渠道') : $t('先添加渠道')"
          :disabled="!choices.length"
          :aria-label="$t('当前渠道')"
          data-testid="voice-route-channel"
          @update:model-value="setChannel"
        >
          <template v-if="current" #prefix><VoiceTypeIcon :type="current.type" /></template>
          <el-option v-for="c in choices" :key="c.id" :value="c.id" :label="c.name">
            <span class="flex items-center gap-2"><VoiceTypeIcon :type="c.type" />{{ c.name }}</span>
          </el-option>
        </el-select>
      </div>
      <div class="flex w-full items-center gap-2 sm:w-auto">
        <span class="w-14 shrink-0 text-muted-foreground sm:w-auto">{{ $t("模型") }}</span>
        <el-select
          :model-value="v.route.model || undefined"
          class="min-w-0 flex-1 sm:!w-56 sm:flex-none"
          :disabled="!current"
          :aria-label="$t('当前模型')"
          data-testid="voice-route-model"
          @update:model-value="setModel"
        >
          <el-option v-for="m in current?.models ?? []" :key="m" :value="m" :label="modelName(v.types, current?.type ?? '', m)" />
        </el-select>
      </div>
      <span v-if="v.usable" class="font-medium text-ok">● {{ $t("可用") }}</span>
      <span v-else-if="v.enabled" class="font-medium text-destructive">● {{ $t("已启用但不可用：检查当前渠道的 API Key") }}</span>
      <span class="text-xs text-muted-foreground">{{ $t("切换后立即生效") }}</span>
    </div>

    <div class="flex items-center justify-between gap-3 pt-1">
      <span class="font-semibold">{{ $t("识别渠道") }}</span>
      <el-button type="primary" data-testid="voice-channel-add" @click="openDialog(null)"><Plus class="size-3.5" />{{ $t("新增渠道") }}</el-button>
    </div>
    <div class="divide-y rounded-lg border overflow-hidden [--voice-cols:minmax(6rem,1fr)_5rem_minmax(8rem,2fr)_5.5rem_5.5rem_13rem]" data-testid="voice-channels">
      <div class="hidden gap-3 bg-well px-4 py-2.5 text-[13px] font-medium text-muted-foreground md:grid md:grid-cols-[var(--voice-cols)]">
        <span v-for="(h, i) in columns" :key="i">{{ h }}</span>
      </div>
      <VoiceChannelRow v-for="c in v.channels" :key="c.id" :channel="c" :admin="v" @edit="openDialog(c)" />
      <p v-if="!v.channels.length" class="px-4 py-6 text-center text-[13px] text-muted-foreground">{{ $t("还没有识别渠道，点「新增渠道」添加。") }}</p>
    </div>
    <VoiceChannelDialog v-model:open="dialogOpen" :channel="editing" :types="v.types" />
  </Card>
</template>
