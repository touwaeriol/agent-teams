<script setup lang="ts">
// 开启系统通知 as one icon in a page header (the inbox): shown only while this phone or browser can still ask the OS.
import { BellRing } from "lucide-vue-next";
import { computed } from "vue";
import IconButton from "@/components/common/IconButton.vue";
import { $t } from "@/i18n";
import { deviceKind } from "@/lib/notifications";
import { canAskPermission, permission } from "@/lib/pushDevice";
import { useEnablePush } from "./enablePush";

const show = computed(() => canAskPermission(deviceKind(), permission.value));
const enable = useEnablePush();
</script>

<template>
  <IconButton v-if="show" :label="$t('开启系统通知')" :disabled="enable.isPending.value" data-enable-notifications @click="enable.mutate()">
    <BellRing />
  </IconButton>
</template>
