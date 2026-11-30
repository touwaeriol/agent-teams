<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * 会话标题模型: an OpenAI-compatible light model that names sessions from their first messages.
 * The key is write-only (sealed on the server, only its last four characters come back); 测试
 * asks the model for a sample title. Without it sessions keep their truncated first line.
 */
import { computed, reactive, ref, watch } from "vue";
import { useAction } from "@/api/mutations";
import { titleModel, titleModelKeys, useTitleModelAdmin, type TitleModelAdmin, type TitleModelInput } from "@/api/titleModel";
import Card from "@/components/app/Card.vue";
import Field from "@/components/common/Field.vue";
import Loading from "@/components/common/Loading.vue";

const saved = useTitleModelAdmin();
const form = reactive({ enabled: false, base_url: "", model: "", api_key: "" });
const result = ref<{ ok: boolean; text: string } | null>(null);
watch(
  () => saved.data.value,
  (v?: TitleModelAdmin) => v && Object.assign(form, { enabled: v.enabled, base_url: v.base_url, model: v.model, api_key: "" }),
  { immediate: true },
);

const v = computed(() => saved.data.value);
const canTest = computed(() => Boolean((form.api_key.trim() || v.value?.key_set) && form.model.trim()));
const keyHint = computed(() => (v.value?.key_set ? $t("已保存，末四位 {n}；留空则不改", { n: v.value.key_last4 || "****" }) : $t("保存后只显示末四位")));
const body = (patch: Partial<TitleModelInput> = {}): TitleModelInput => ({
  enabled: form.enabled,
  base_url: form.base_url.trim(),
  model: form.model.trim(),
  ...(form.api_key.trim() ? { api_key: form.api_key.trim() } : {}),
  ...patch,
});
const invalidate = [titleModelKeys.admin, titleModelKeys.config];
const save = useAction((b: TitleModelInput) => titleModel.save(b), { invalidate, success: $t("已保存") });
const clearKey = useAction(() => titleModel.save({ ...body(), enabled: false, clear_key: true, api_key: undefined }), { invalidate, success: $t("已清除 API Key，标题生成已关闭") });
const test = useAction(() => titleModel.test({ api_key: form.api_key.trim() || undefined, model: form.model.trim(), base_url: form.base_url.trim() }), {
  onSuccess: (r) => (result.value = { ok: true, text: $t("可以用，示例标题：{title}", { title: r.title }) }),
});
watch(test.error, (e) => e && (result.value = { ok: false, text: e.message }));
watch(() => [form.api_key, form.model, form.base_url], () => (result.value = null));
</script>

<template>
  <Loading v-if="!v" />
  <Card v-else class="gap-4" data-testid="title-model-card">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <span class="flex flex-col gap-0.5">
        <span class="font-semibold">{{ $t("会话标题模型") }}</span>
        <span class="text-xs text-muted-foreground">{{ $t("开启后，普通会话发出首条消息时，由这个模型在后台起标题；没配置时沿用首条消息的第一行。接口兼容 OpenAI，API Key 只在服务器上。") }}</span>
      </span>
      <label class="flex items-center gap-2.5 text-[13px]">
        <el-switch v-model="form.enabled" :aria-label="$t('启用会话标题模型')" />
        {{ $t("启用") }}
      </label>
    </div>
    <div class="grid gap-4 sm:grid-cols-2">
      <Field v-slot="{ id }" :label="$t('接口地址')" :hint="$t('OpenAI 兼容的地址，留空用 https://api.openai.com/v1。改地址时要重新填写 API Key。')">
        <el-input :id="id" v-model="form.base_url" placeholder="https://api.openai.com/v1" />
      </Field>
      <Field v-slot="{ id }" label="API Key" :hint="keyHint">
        <el-input :id="id" v-model="form.api_key" type="password" show-password autocomplete="off" :placeholder="v.key_set ? `••••${v.key_last4}` : 'sk-…'" />
      </Field>
      <Field v-slot="{ id }" :label="$t('模型名')" :hint="$t('用便宜、快的轻量模型就够了。')">
        <el-input :id="id" v-model="form.model" placeholder="gpt-5-mini" />
      </Field>
    </div>
    <div class="flex flex-wrap items-center gap-2">
      <el-button type="primary" :loading="save.isPending.value" @click="save.mutate(body())">{{ $t("保存") }}</el-button>
      <el-button :disabled="!canTest" :loading="test.isPending.value" @click="test.mutate()">{{ $t("测试") }}</el-button>
      <el-button v-if="v.key_set" text :loading="clearKey.isPending.value" @click="clearKey.mutate()">{{ $t("清除 API Key") }}</el-button>
      <span v-if="result" :class="['text-[13px]', result.ok ? 'text-ok' : 'text-destructive']" data-testid="title-model-test-result">{{ result.text }}</span>
      <span v-else-if="v.enabled && !v.usable" class="text-[13px] text-destructive">{{ $t("已启用但不可用：服务器读不出 API Key，请重新填写") }}</span>
    </div>
  </Card>
</template>
