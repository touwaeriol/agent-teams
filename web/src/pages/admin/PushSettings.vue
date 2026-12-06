<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * 推送通知: the APNs key the iOS app's notifications are sent with (Team ID, Key ID, Bundle ID, environment and
 * the .p8 private key, write-only: sealed on the server and never shown again), plus the Web Push VAPID key the
 * server generates on its own.
 */
import { computed, reactive, watch } from "vue";
import { notificationKeys, notifications, usePushAdmin } from "@/api/notifications";
import { useAction } from "@/api/mutations";
import type { PushAdminInput, PushAdminView } from "@/api/views";
import Card from "@/components/app/Card.vue";
import Field from "@/components/common/Field.vue";
import Loading from "@/components/common/Loading.vue";

const saved = usePushAdmin();
const form = reactive({ apns_enabled: false, team_id: "", key_id: "", bundle_id: "", default_env: "production" as PushAdminView["default_env"], private_key_p8: "" });

function load(v: PushAdminView | undefined) {
  if (!v) return;
  Object.assign(form, { apns_enabled: v.apns_enabled, team_id: v.team_id, key_id: v.key_id, bundle_id: v.bundle_id, default_env: v.default_env || "production", private_key_p8: "" });
}
watch(() => saved.data.value, load, { immediate: true });

const v = computed(() => saved.data.value);
const keyHint = computed(() => (v.value?.key_set ? $t("已加密保存；留空则不改") : $t("Apple Developer 下载的 AuthKey_XXXXXXXXXX.p8，粘贴内容或选择文件")));

const body = (patch: Partial<PushAdminInput> = {}): PushAdminInput => ({
  apns_enabled: form.apns_enabled,
  team_id: form.team_id.trim(),
  key_id: form.key_id.trim(),
  bundle_id: form.bundle_id.trim(),
  default_env: form.default_env,
  ...(form.private_key_p8.trim() ? { private_key_p8: form.private_key_p8.trim() } : {}),
  ...patch,
});

const invalidate = [notificationKeys.admin, notificationKeys.mine];
const save = useAction((b: PushAdminInput) => notifications.saveAdmin(b), { invalidate, success: $t("已保存"), onSuccess: () => (form.private_key_p8 = "") });
const clearKey = useAction(() => notifications.saveAdmin({ ...body(), apns_enabled: false, private_key_p8: undefined, clear_key: true }), {
  invalidate,
  success: $t("已清除 APNs 私钥，iOS 推送已关闭"),
});

async function readKey(e: Event) {
  const input = e.target as HTMLInputElement;
  const file = input.files?.[0];
  if (file) form.private_key_p8 = await file.text();
  input.value = "";
}
</script>

<template>
  <Loading v-if="!v" />
  <Card v-else class="gap-4" data-testid="push-settings-card">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <span class="flex flex-col gap-0.5">
        <span class="font-semibold">{{ $t("推送通知") }}</span>
        <span class="text-xs text-muted-foreground">{{ $t("有提问、审批或待验收时，通知用户的手机、电脑和浏览器。iOS App 需要 Apple 的 APNs 密钥，私钥只加密保存在服务器上。") }}</span>
      </span>
      <label class="flex items-center gap-2.5 text-[13px]">
        <el-switch v-model="form.apns_enabled" :aria-label="$t('启用 iOS APNs 推送')" />
        {{ $t("启用 iOS APNs 推送") }}
      </label>
    </div>
    <div class="grid gap-4 sm:grid-cols-2">
      <Field v-slot="{ id }" label="Team ID" :hint="$t('10 位，Apple Developer 账号的团队 ID')">
        <el-input :id="id" v-model="form.team_id" maxlength="10" placeholder="ABCDE12345" autocomplete="off" />
      </Field>
      <Field v-slot="{ id }" label="Key ID" :hint="$t('10 位，APNs 密钥的 ID')">
        <el-input :id="id" v-model="form.key_id" maxlength="10" placeholder="XYZ9876543" autocomplete="off" />
      </Field>
      <Field v-slot="{ id }" label="Bundle ID" :hint="$t('iOS App 的包名，推送的 topic')">
        <el-input :id="id" v-model="form.bundle_id" placeholder="ai.prophey.agentteams" autocomplete="off" />
      </Field>
      <Field v-slot="{ id }" :label="$t('默认环境')" :hint="$t('设备没报告环境时用它；TestFlight 和 App Store 用 production。')">
        <el-select :id="id" v-model="form.default_env" data-testid="push-env">
          <el-option value="production" label="production" />
          <el-option value="sandbox" label="sandbox" />
        </el-select>
      </Field>
      <Field v-slot="{ id }" :label="$t('APNs 私钥（.p8）')" :hint="keyHint" class="sm:col-span-2">
        <el-input
          :id="id"
          v-model="form.private_key_p8"
          type="textarea"
          :rows="4"
          autocomplete="off"
          spellcheck="false"
          class="font-mono"
          :placeholder="v.key_set ? $t('已加密保存') : '-----BEGIN PRIVATE KEY-----'"
          data-testid="push-p8"
        />
        <label class="mt-1.5 inline-flex w-fit cursor-pointer items-center text-[13px] text-brand hover:underline">
          {{ $t("读取 .p8 文件") }}
          <input type="file" accept=".p8,text/plain" class="sr-only" data-testid="push-p8-file" @change="readKey" />
        </label>
      </Field>
    </div>
    <p class="text-[13px] text-muted-foreground" data-testid="push-vapid">
      <template v-if="v.vapid_public_key">{{ $t("Web 推送（VAPID）已就绪，浏览器可以订阅。") }}</template>
      <template v-else>{{ $t("Web 推送（VAPID）密钥尚未生成。") }}</template>
    </p>
    <div class="flex flex-wrap items-center gap-2">
      <el-button type="primary" :loading="save.isPending.value" data-testid="push-save" @click="save.mutate(body())">{{ $t("保存") }}</el-button>
      <el-button v-if="v.key_set" text :loading="clearKey.isPending.value" @click="clearKey.mutate()">{{ $t("清除已保存密钥") }}</el-button>
      <span v-if="v.key_set" class="text-[13px] text-ok">{{ $t("私钥已加密保存") }}</span>
      <span v-if="v.apns_enabled && !v.usable" class="text-[13px] text-destructive">{{ $t("已启用但不可用：请检查 Team ID、Key ID、Bundle ID 和私钥") }}</span>
    </div>
  </Card>
</template>
