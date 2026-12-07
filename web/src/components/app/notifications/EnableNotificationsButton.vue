<script setup lang="ts">
// 开启系统通知 as one icon in a page header (the inbox): shown only while this phone or browser can still ask the OS.
import { useQueryClient } from "@tanstack/vue-query";
import { BellRing } from "lucide-vue-next";
import { computed } from "vue";
import { fetchMyNotifications, notificationKeys } from "@/api/notifications";
import { useAction } from "@/api/mutations";
import IconButton from "@/components/common/IconButton.vue";
import { $t } from "@/i18n";
import { deviceKind } from "@/lib/notifications";
import { announceEnabled, canAskPermission, enableThisDevice, permission } from "@/lib/pushDevice";

const qc = useQueryClient();
const kind = deviceKind();
const show = computed(() => canAskPermission(kind, permission.value));
const enable = useAction(
  async () => {
    const mine = await qc.fetchQuery({ queryKey: notificationKeys.mine, queryFn: fetchMyNotifications, staleTime: 60_000 });
    return enableThisDevice(kind, mine.push.vapid_public_key);
  },
  { invalidate: [notificationKeys.devices], onSuccess: announceEnabled },
);
</script>

<template>
  <IconButton v-if="show" :label="$t('开启系统通知')" :disabled="enable.isPending.value" data-enable-notifications @click="enable.mutate()">
    <BellRing />
  </IconButton>
</template>
