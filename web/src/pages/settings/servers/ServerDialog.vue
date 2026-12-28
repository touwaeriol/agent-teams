<script setup lang="ts">
import { $t } from "@/i18n";
/** 添加 / 编辑服务器. A password is write-only: editing shows “已保存，留空不修改”, and changing host, port,
 * user, the way in or the auth kind requires entering it again (the server seals it for those values). A private
 * key server picks a key of the SSH key list (新增密钥 adds one in place and picks it); it keeps its key
 * when the address changes. */
import { computed, nextTick, ref, useTemplateRef, watch } from "vue";
import { servers as serverActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useServers, useSshKeys } from "@/api/queries";
import type { ServerView, SshKeyView } from "@/api/views";
import Callout from "@/components/common/Callout.vue";
import Field from "@/components/common/Field.vue";
import FormDialog from "@/components/common/FormDialog.vue";
import { AUTH_LABEL, createBody, credentialRequired, emptyServerForm, jumpOptions, patchBody, serverForm, serverFormProblem, type AuthKind, type ServerForm } from "@/lib/servers";
import { fingerprintTail, keyType } from "@/lib/sshKeys";
import SshKeyDialog from "./SshKeyDialog.vue";

const open = defineModel<boolean>("open", { required: true });
const props = defineProps<{ server?: ServerView | null }>();
const emit = defineEmits<{ saved: [server: ServerView] }>();
const form = ref<ServerForm>(emptyServerForm());
const saved = computed(() => props.server ?? null);
watch(open, (v) => v && (form.value = saved.value ? serverForm(saved.value) : emptyServerForm()), { immediate: true });
const required = computed(() => credentialRequired(saved.value, form.value));
const problem = computed(() => serverFormProblem(saved.value, form.value));
const touched = ref(false);
watch(open, () => (touched.value = false));
const placeholder = computed(() => (saved.value && !required.value ? $t("已保存，留空不修改") : ""));
const kindChanged = (k: AuthKind) => {
  form.value.kind = k;
  form.value.password = "";
  form.value.keyId = saved.value?.auth_kind === k ? (saved.value.ssh_key?.id ?? "") : "";
};

const servers = useServers();
const jumps = computed(() => jumpOptions(servers.data.value ?? [], saved.value));
const viaHint = computed(() =>
  jumps.value.usedBy.length
    ? $t("{servers} 正经由这台服务器连接，它自己只能直接连接。", { servers: jumps.value.usedBy.join("、") })
    : $t("目标在内网、主节点连不到时，选一台能访问它的服务器当跳板；员工照样只用 ssh 名称 连接。跳板要先测试连接、确认主机密钥。"),
);

const sshKeys = useSshKeys();
const keyList = computed(() => sshKeys.data.value ?? []);
const adding = ref(false);
const pick = (id: string) => (form.value.keyId = id);
const picked = (k: SshKeyView) => pick(k.id);

const save = useAction(
  async () => {
    const s = saved.value;
    return s ? serverActions.update(s.id, patchBody(s, form.value)) : serverActions.create(createBody(form.value));
  },
  {
    invalidate: [keys.servers, keys.sshKeys],
    success: () => (saved.value ? $t("已保存") : $t("服务器已添加")),
    onSuccess: (s) => {
      open.value = false;
      emit("saved", s);
    },
  },
);
const alert = useTemplateRef("alert");
async function submit() {
  touched.value = true;
  if (!problem.value) return save.mutate();
  await nextTick();
  alert.value?.scrollIntoView?.({ block: "nearest" }); // on a phone it is below the fold: 保存 would seem dead
}
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="saved ? $t('编辑服务器 {name}', { name: saved.name }) : $t('添加服务器')"
    :description="$t('员工的会话通过主节点登录这台服务器，节点上拿不到密码或私钥。')"
    :submit-label="saved ? $t('保存') : $t('添加')"
    :busy="save.isPending.value"
    width="36rem"
    @submit="submit"
  >
    <Field v-slot="{ id }" :label="$t('名称')" :hint="$t('会话里用 ssh 名称 连接，例如 ssh prod；小写字母、数字和 -')">
      <el-input :id="id" v-model="form.name" class="at-mono" placeholder="prod" />
    </Field>
    <div class="grid grid-cols-[1fr_7rem] gap-3">
      <Field v-slot="{ id }" :label="$t('主机')" :hint="form.viaId ? $t('域名或 IP，由跳板去解析和连接') : $t('域名或 IP')">
        <el-input :id="id" v-model="form.host" class="at-mono" placeholder="203.0.113.10" />
      </Field>
      <Field v-slot="{ id }" :label="$t('端口')">
        <el-input-number :id="id" v-model="form.port" :min="1" :max="65535" :controls="false" class="!w-full" />
      </Field>
    </div>
    <Field v-slot="{ id }" :label="$t('连接方式')" :hint="viaHint">
      <el-select :id="id" v-model="form.viaId" class="w-full" :disabled="jumps.usedBy.length > 0" :empty-values="[null, undefined]" data-via-select>
        <el-option value="" :label="$t('直接连接')" />
        <el-option v-for="s in jumps.options" :key="s.id" :value="s.id" :label="$t('经由 {name}', { name: s.name })" />
      </el-select>
    </Field>
    <Field v-slot="{ id }" :label="$t('用户')">
      <el-input :id="id" v-model="form.username" class="at-mono" placeholder="deploy" />
    </Field>
    <Field :label="$t('认证方式')">
      <el-radio-group :model-value="form.kind" :aria-label="$t('认证方式')" @update:model-value="(k) => kindChanged(k as AuthKind)">
        <el-radio-button v-for="(label, k) in AUTH_LABEL" :key="k" :value="k">{{ label }}</el-radio-button>
      </el-radio-group>
    </Field>
    <template v-if="form.kind === 'password'">
      <Callout v-if="saved && required" tone="warn">{{ $t("改了主机、端口、连接方式、用户或认证方式，旧凭证随之作废，请重新填写密码。") }}</Callout>
      <Field v-slot="{ id }" :label="$t('密码')">
        <el-input :id="id" v-model="form.password" type="password" show-password autocomplete="new-password" :placeholder="placeholder" />
      </Field>
    </template>
    <template v-else>
      <Callout v-if="saved?.key_missing && form.keyId === ''" tone="bad" data-key-missing>{{ $t("这台服务器原来用的 SSH 密钥已删除，请选择另一把密钥。") }}</Callout>
      <Field v-slot="{ id }" :label="$t('SSH 密钥')" :hint="$t('私钥在「SSH 密钥」列表里统一管理；改主机、端口、连接方式或用户不用重新选。')">
        <div class="flex gap-2">
          <el-select :id="id" v-model="form.keyId" class="min-w-0 flex-1" :placeholder="keyList.length ? $t('选择一把密钥') : $t('还没有密钥，点右边新增')" :no-data-text="$t('还没有密钥')" data-key-select>
            <el-option v-for="k in keyList" :key="k.id" :value="k.id" :label="`${k.name} · ${fingerprintTail(k.fingerprint)}`">
              <span class="flex items-center justify-between gap-3">
                <span class="truncate">{{ k.name }}</span>
                <span class="shrink-0 font-mono text-xs text-muted-foreground">{{ keyType(k) }} · {{ fingerprintTail(k.fingerprint) }}</span>
              </span>
            </el-option>
          </el-select>
          <el-button class="!ml-0" data-add-key @click="adding = true">{{ $t("新增密钥") }}</el-button>
        </div>
      </Field>
    </template>
    <p v-if="touched && problem" ref="alert" class="text-[13px] text-bad" role="alert">{{ problem }}</p>
  </FormDialog>
  <SshKeyDialog v-model:open="adding" pickable @created="picked" @pick="pick" />
</template>
