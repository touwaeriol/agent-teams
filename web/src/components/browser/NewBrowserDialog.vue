<script setup lang="ts">
// 新建独立浏览器: everything has a default, so 新建 works at once.
import { computed, ref, watch } from "vue";
import type { BrowserSetup } from "@/api/views";
import Field from "@/components/common/Field.vue";
import FormDialog from "@/components/common/FormDialog.vue";
import SegmentedTabs from "@/components/common/SegmentedTabs.vue";
import { $t } from "@/i18n";
import { LANGUAGES, TIMEZONES } from "@/lib/browser/browsers";

type Device = "desktop" | "phone";
const SIZES: Record<Device, readonly string[]> = { desktop: ["1280x800", "1440x900", "1920x1080"], phone: ["390x844", "360x800", "430x932"] };
const DEVICES = [
  { id: "desktop", label: $t("电脑") },
  { id: "phone", label: $t("手机") },
] as const;
const empty = () => ({ device: "desktop" as Device, size: SIZES.desktop[0]!, language: "", timezone: "", proxy: "" });

const open = defineModel<boolean>("open", { required: true });
const emit = defineEmits<{ create: [setup: BrowserSetup] }>();
const form = ref(empty());
watch(open, (o) => o && (form.value = empty()));
watch(() => form.value.device, (d) => (form.value.size = SIZES[d][0]!));
const languages = computed(() => [{ value: "", label: $t("默认") }, ...LANGUAGES]);
const timezones = computed(() => [{ value: "", label: $t("默认") }, ...TIMEZONES]);
function submit() {
  const { size, proxy, ...rest } = form.value;
  const [width, height] = size.split("x").map(Number);
  open.value = false;
  emit("create", { ...rest, width, height, proxy: proxy.trim() });
}
</script>

<template>
  <FormDialog v-model:open="open" :title="$t('新建独立浏览器')" :description="$t('只给这个任务用，不带登录，任务结束就清空。')" :submit-label="$t('新建')" cancelable width="28rem" @submit="submit">
    <div class="grid grid-cols-2 gap-x-3 gap-y-4" data-new-browser>
      <Field :label="$t('设备')"><SegmentedTabs v-model="form.device" :items="DEVICES" :aria-label="$t('设备')" class="w-full [&>button]:flex-1" /></Field>
      <Field v-slot="{ id }" :label="$t('窗口大小')"><el-select :id="id" v-model="form.size"><el-option v-for="s in SIZES[form.device]" :key="s" :value="s" :label="s.replace('x', ' × ')" /></el-select></Field>
      <Field v-slot="{ id }" :label="$t('语言')"><el-select :id="id" v-model="form.language" :empty-values="[null, undefined]"><el-option v-for="l in languages" :key="l.value" :value="l.value" :label="l.label" /></el-select></Field>
      <Field v-slot="{ id }" :label="$t('时区')"><el-select :id="id" v-model="form.timezone" :empty-values="[null, undefined]"><el-option v-for="z in timezones" :key="z.value" :value="z.value" :label="z.label" /></el-select></Field>
      <Field v-slot="{ id }" :label="$t('代理（选填）')" class="col-span-2"><el-input :id="id" v-model="form.proxy" placeholder="http://user:password@host:port" autocomplete="off" /></Field>
    </div>
  </FormDialog>
</template>
