<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * 新增 / 编辑语音识别渠道. The type is picked first (fixed once saved) and decides the other fields
 * (its options). The key is write-only: a saved channel shows ••••末四位 and an empty box keeps it.
 */
import { computed, ref, watch } from "vue";
import { useAction } from "@/api/mutations";
import { voice, voiceKeys, type VoiceChannel, type VoiceChannelType, type VoiceOption } from "@/api/voice";
import Callout from "@/components/common/Callout.vue";
import Field from "@/components/common/Field.vue";
import FormDialog from "@/components/common/FormDialog.vue";
import { anyOptionShown, channelBody, channelForm, channelProblem, DELAY_LABEL, emptyChannelForm, fieldShown, KEY_HINT, KEY_PLACEHOLDER, keyMask, modelOptions, NOISE_LABEL, testBody, TRANSPORT_LABEL, TYPE_NOTE, typeOf, type ChannelForm } from "@/lib/voice/channels";
import VoiceTypeIcon from "./VoiceTypeIcon.vue";

const open = defineModel<boolean>("open", { required: true });
const props = defineProps<{ channel?: VoiceChannel | null; types: VoiceChannelType[] }>();
const saved = computed(() => props.channel ?? null);
const form = ref<ChannelForm>(emptyChannelForm(props.types[0]));
const type = computed(() => typeOf(props.types, form.value.type));
const touched = ref(false);
const result = ref<{ ok: boolean; text: string } | null>(null);
watch(
  open,
  (v) => {
    if (!v) return;
    form.value = saved.value ? channelForm(saved.value) : emptyChannelForm(props.types[0]);
    touched.value = false;
    result.value = null;
  },
  { immediate: true },
);
watch(() => [form.value.type, form.value.api_key, form.value.base_url, form.value.models, form.value.transport], () => (result.value = null), { deep: true });

const pickType = (t: string) => (form.value = { ...emptyChannelForm(typeOf(props.types, t)), name: form.value.name });
const shows = (o: VoiceOption) => fieldShown(type.value, form.value, o);
const hasOptions = computed(() => anyOptionShown(type.value, form.value));
const models = computed(() => modelOptions(type.value, form.value.models));
const problem = computed(() => channelProblem(form.value, Boolean(saved.value)));
const canTest = computed(() => Boolean(form.value.api_key.trim() || saved.value?.key_set) && form.value.models.length > 0);
const keyHint = computed(() => (saved.value?.key_set ? $t("已保存，末四位 {n}；留空则不改", { n: saved.value.key_last4 || "****" }) : $t("保存后只显示末四位")) + (KEY_HINT[form.value.type] ? `；${KEY_HINT[form.value.type]}` : ""));

const save = useAction(() => (saved.value ? voice.updateChannel(saved.value.id, channelBody(type.value, form.value)) : voice.createChannel(channelBody(type.value, form.value))), {
  invalidate: [voiceKeys.admin, voiceKeys.config],
  success: () => (saved.value ? $t("已保存") : $t("渠道已添加")),
  onSuccess: () => (open.value = false),
});
const test = useAction(() => voice.test(testBody(type.value, form.value, saved.value?.id)), {
  onSuccess: (r) => (result.value = { ok: r.ok, text: r.ok ? $t("✓ 连接成功，{ms} ms", { ms: r.latency_ms }) : $t("测试没有通过") }),
});
watch(test.error, (e) => e && (result.value = { ok: false, text: e.message }));

function submit() {
  touched.value = true;
  if (!problem.value) save.mutate();
}
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="saved ? $t('编辑渠道 {name}', { name: saved.name }) : $t('新增识别渠道')"
    :submit-label="$t('保存')"
    :busy="save.isPending.value"
    width="40rem"
    @submit="submit"
  >
    <Field :label="$t('类型')">
      <el-radio-group :model-value="form.type" :disabled="Boolean(saved)" :aria-label="$t('类型')" data-testid="voice-channel-type" @update:model-value="(t) => pickType(String(t))">
        <el-radio-button v-for="t in types" :key="t.type" :value="t.type">
          <span class="inline-flex items-center gap-1.5"><VoiceTypeIcon :type="t.type" :name="t.name" />{{ t.name }}</span>
        </el-radio-button>
      </el-radio-group>
    </Field>
    <Callout v-if="TYPE_NOTE[form.type]">{{ TYPE_NOTE[form.type] }}</Callout>
    <Field v-slot="{ id }" :label="$t('名称')">
      <el-input :id="id" v-model="form.name" :placeholder="$t('例如 {name}-主', { name: type?.name ?? '' })" />
    </Field>
    <Field v-slot="{ id }" label="API Key" :hint="keyHint">
      <el-input
        :id="id"
        v-model="form.api_key"
        type="password"
        show-password
        autocomplete="new-password"
        :placeholder="saved?.key_set ? keyMask(saved) : (KEY_PLACEHOLDER[form.type] ?? '')"
      />
    </Field>
    <Field v-slot="{ id }" :label="$t('模型')" :hint="$t('可多选；没有列出的模型直接输入 id 后回车。')">
      <el-select :id="id" v-model="form.models" multiple filterable allow-create default-first-option :reserve-keyword="false" data-testid="voice-channel-models">
        <el-option v-for="m in models" :key="m.id" :value="m.id" :label="m.name">
          <span>{{ m.name }}</span>
          <span v-if="m.name !== m.id" class="ml-2 font-mono text-xs text-muted-foreground">{{ m.id }}</span>
        </el-option>
      </el-select>
    </Field>
    <div v-if="hasOptions" class="grid gap-4 sm:grid-cols-2">
      <Field v-if="shows('base_url')" v-slot="{ id }" :label="$t('接口地址（可选）')" :hint="$t('留空用 https://api.openai.com/v1{n}。改地址时要重新填写 API Key。', { n: form.transport === 'webrtc' ? $t('；浏览器也会连这个地址') : '' })">
        <el-input :id="id" v-model="form.base_url" placeholder="https://api.openai.com/v1" />
      </Field>
      <Field v-if="shows('transport')" v-slot="{ id }" :label="$t('连接方式')" :hint="$t('直连时声音不经过本平台，但用户的浏览器连不上 OpenAI 时麦克风用不了。')">
        <el-select :id="id" v-model="form.transport" data-testid="voice-transport">
          <el-option v-for="t in type?.transports ?? []" :key="t" :value="t" :label="TRANSPORT_LABEL[t] ?? t" />
        </el-select>
      </Field>
      <Field v-if="shows('noise_reduction')" v-slot="{ id }" :label="$t('降噪')">
        <el-select :id="id" v-model="form.noise_reduction">
          <el-option v-for="(label, k) in NOISE_LABEL" :key="k" :value="k" :label="label" />
        </el-select>
      </Field>
      <Field v-if="shows('delay')" v-slot="{ id }" :label="$t('延迟')" :hint="$t('越低文字出来越快，越高越准。')">
        <el-select :id="id" v-model="form.delay" :empty-values="[null, undefined]">
          <el-option v-for="(label, k) in DELAY_LABEL" :key="k" :value="k" :label="label" />
        </el-select>
      </Field>
    </div>
    <p v-if="touched && problem" class="text-[13px] text-bad" role="alert">{{ problem }}</p>
    <template #footer-start>
      <el-button :disabled="!canTest" :loading="test.isPending.value" data-testid="voice-channel-test" @click="test.mutate()">{{ $t("测试连接") }}</el-button>
      <span v-if="result" :class="['text-[13px]', result.ok ? 'text-ok' : 'text-destructive']" data-testid="voice-test-result">{{ result.text }}</span>
    </template>
  </FormDialog>
</template>
