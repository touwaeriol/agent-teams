<script setup lang="ts">
import { $t } from "@/i18n";
/** 新增 SSH 密钥: upload one (paste or pick a file, read in the browser) or have the platform generate an
 * Ed25519 pair, then show its public key and offer its private key for download or copy this once (the
 * mobile app's WebView can't save a blob download, so there copying comes first). The private
 * key lives only in this component until it closes: never in a query cache, storage or a log. `pickable`
 * (opened from the server dialog): a key already in the list can be picked instead. */
import { computed, ref, shallowRef, watch } from "vue";
import { sshKeys } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import type { SshKeyView } from "@/api/views";
import Callout from "@/components/common/Callout.vue";
import CopyBlock from "@/components/common/CopyBlock.vue";
import Field from "@/components/common/Field.vue";
import FormDialog from "@/components/common/FormDialog.vue";
import SegmentedTabs from "@/components/common/SegmentedTabs.vue";
import { currentClient } from "@/lib/clientShell";
import { useCopy } from "@/lib/copy";
import {
  authorizedKeysCommand, emptyKeyForm, existingKey, keyBody, keyFileName, keyFileText, keyFormProblem, KEY_MODES, keyType, nameTaken, readTextFile, saveTextFile, splitCreated,
} from "@/lib/sshKeys";

const open = defineModel<boolean>("open", { required: true });
defineProps<{ pickable?: boolean }>();
const emit = defineEmits<{ created: [key: SshKeyView]; pick: [id: string] }>();

const form = ref(emptyKeyForm());
const touched = ref(false);
const generated = ref<SshKeyView | null>(null);
const privateKey = shallowRef("");
const existing = ref<{ id: string; name: string } | null>(null);
const taken = ref(false);
function reset() {
  form.value = emptyKeyForm();
  touched.value = taken.value = false;
  generated.value = existing.value = null;
  privateKey.value = "";
}
watch(open, reset);
const problem = computed(() => keyFormProblem(form.value));

const save = useAction(
  async () => {
    existing.value = null;
    taken.value = false;
    try {
      const { key, privateKey: pk } = splitCreated(await sshKeys.create(keyBody(form.value)));
      privateKey.value = pk;
      return key;
    } catch (e) {
      existing.value = existingKey(e);
      taken.value = nameTaken(e);
      throw e;
    }
  },
  {
    invalidate: [keys.sshKeys],
    success: (k) => $t("已添加密钥 {name}", { name: k.name }),
    onSuccess: (k) => {
      emit("created", k);
      if (form.value.mode === "generate") generated.value = k;
      else open.value = false;
    },
  },
);
function submit() {
  if (generated.value) return void (open.value = false);
  touched.value = true;
  if (!problem.value) save.mutate();
}
async function readFile(e: Event) {
  const input = e.target as HTMLInputElement;
  const file = input.files?.[0];
  if (file) form.value.privateKey = await readTextFile(file);
  input.value = "";
}
const download = () => generated.value && saveTextFile(keyFileName(generated.value.name), privateKey.value);
const inApp = currentClient() !== null;
const { copy } = useCopy();
const copyKey = () => copy(keyFileText(privateKey.value));
function pickExisting() {
  emit("pick", existing.value!.id);
  open.value = false;
}
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="generated ? $t('已生成 {name}', { name: generated.name }) : $t('新增 SSH 密钥')"
    :description="generated ? $t('把公钥加到要登录的服务器上，然后在服务器卡片上点“测试连接”。') : $t('私钥加密保存在主节点上，保存后只能看到公钥和指纹。')"
    :submit-label="generated ? (pickable ? $t('完成并选用') : $t('完成')) : form.mode === 'generate' ? $t('生成') : $t('保存')"
    :busy="save.isPending.value"
    width="36rem"
    @submit="submit"
  >
    <template v-if="generated">
      <p class="font-mono text-xs text-muted-foreground">{{ keyType(generated) }} · {{ generated.fingerprint }}</p>
      <Field :label="$t('公钥')" :hint="$t('加到服务器上要登录的那个用户的 ~/.ssh/authorized_keys 里；以后在「SSH 密钥」列表里也能再复制。')">
        <CopyBlock :text="generated.public_key" data-public-key />
      </Field>
      <Field :label="$t('在服务器上执行（以要登录的用户）')">
        <CopyBlock :text="authorizedKeysCommand(generated.public_key)" />
      </Field>
      <Callout v-if="privateKey" tone="warn" data-private-key-once>
        <div class="flex flex-col items-start gap-2">
          <span v-if="inApp" data-in-app-hint>{{ $t("App 里无法直接下载文件，请复制私钥后保存到安全的地方。") }}</span>
          <span v-else>{{ $t("要在自己电脑上也用这把密钥，现在下载或复制私钥。") }}</span>
          <span>{{ $t("只显示这一次，关闭后无法再获取，平台不会再返回私钥。") }}</span>
          <div class="flex flex-wrap gap-2" :class="{ 'flex-row-reverse': inApp }">
            <el-button size="small" :type="inApp ? undefined : 'primary'" data-download-key @click="download">{{ $t("下载私钥") }}</el-button>
            <el-button size="small" :type="inApp ? 'primary' : undefined" data-copy-key @click="copyKey">{{ $t("复制私钥") }}</el-button>
          </div>
        </div>
      </Callout>
    </template>
    <template v-else>
      <SegmentedTabs v-model="form.mode" :items="KEY_MODES" :aria-label="$t('新增方式')" class="self-start" />
      <Field v-slot="{ id }" :label="$t('名称')" :hint="$t('给自己看的名字，例如用途或来源。')">
        <el-input :id="id" v-model="form.name" :maxlength="80" placeholder="deploy-ed25519" />
        <p v-if="taken" class="text-xs text-bad" role="alert">{{ $t("已经有同名的密钥了，换个名字") }}</p>
      </Field>
      <template v-if="form.mode === 'upload'">
        <Field :label="$t('私钥')">
          <template #default="{ id }">
            <el-input :id="id" v-model="form.privateKey" type="textarea" :rows="5" class="at-mono" spellcheck="false" autocomplete="off" placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" />
          </template>
          <template #hint>
            <span class="flex flex-wrap items-center justify-between gap-2">
              <span>{{ $t("OpenSSH 或 PEM 格式（-----BEGIN … PRIVATE KEY-----），支持 Ed25519、RSA（≥2048）、ECDSA") }}</span>
              <label class="cursor-pointer text-primary hover:underline">
                {{ $t("选择文件") }}
                <input type="file" class="sr-only" data-key-file @change="readFile" />
              </label>
            </span>
          </template>
        </Field>
        <Field v-slot="{ id }" :label="$t('私钥口令（可选）')" :hint="$t('私钥加了 passphrase 才需要填；只用来解开校验，不保存。')">
          <el-input :id="id" v-model="form.passphrase" type="password" show-password autocomplete="new-password" />
        </Field>
      </template>
      <p v-else class="text-[13px] leading-5 text-muted-foreground">
        {{ $t("平台生成一对 Ed25519 密钥：私钥加密保存在主节点上，生成后给你公钥去放到服务器上，并可下载或复制一次私钥。需要 RSA 的老系统请在本机生成后上传。") }}
      </p>
      <Callout v-if="existing" tone="warn" data-key-exists>
        <span>{{ $t("这把密钥已经在列表里了：{name}", { name: existing.name }) }}</span>
        <el-button v-if="pickable" link type="primary" class="!ml-2 align-baseline" data-pick-existing @click="pickExisting">{{ $t("直接选用") }}</el-button>
      </Callout>
      <p v-if="touched && problem" class="text-[13px] text-bad" role="alert">{{ problem }}</p>
    </template>
  </FormDialog>
</template>
