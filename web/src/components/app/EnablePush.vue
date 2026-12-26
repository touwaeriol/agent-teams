<script setup lang="ts">
// 开启通知？ once, after the user's first project was created (lib/pushPrompt.ts), where this device can still be asked. No
// props: put it first in the project home's content. On wide windows it floats at the top right; on phones it takes its
// place in the page, so it never covers the project's name.
import { BellRing, X } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { useMe } from "@/api/queries";
import { $t } from "@/i18n";
import { deviceKind } from "@/lib/notifications";
import { canAskPermission, permission } from "@/lib/pushDevice";
import { pushPromptAnswered, pushPromptWaits } from "@/lib/pushPrompt";
import { toast } from "@/lib/toast";
import { useEnablePush } from "./notifications/enablePush";

const me = useMe();
const user = computed(() => me.data.value?.id);
const waits = ref(false);
watch(user, (id) => (waits.value = Boolean(id && pushPromptWaits(id))), { immediate: true });
const show = computed(() => waits.value && canAskPermission(deviceKind(), permission.value));

function answered() {
  waits.value = false;
  if (user.value) pushPromptAnswered(user.value);
}
const enable = useEnablePush(answered);
function later() {
  answered();
  toast.info($t("之后可以随时在“设置 → 通知”里开启"));
}
</script>

<template>
  <aside
    v-if="show"
    :aria-label="$t('开启通知？')"
    data-enable-push
    class="relative flex w-full items-start gap-2.5 rounded-xl border bg-popover p-4 text-popover-foreground md:fixed md:right-4 md:top-[calc(var(--safe-top)+4rem)] md:z-[2900] md:w-[340px] md:shadow-lg"
  >
    <span class="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-lg bg-brand/15 text-brand"><BellRing class="size-4" /></span>
    <div class="flex min-w-0 flex-1 flex-col gap-1 pr-5">
      <span class="text-[14px] font-semibold leading-5">{{ $t("开启通知？") }}</span>
      <p class="text-[13px] leading-5 text-muted-foreground">{{ $t("有事要你决定、里程碑完成时马上告诉你；其他进展每天汇总一条。") }}</p>
      <div class="mt-2 flex items-center gap-2">
        <el-button type="primary" size="small" :loading="enable.isPending.value" data-enable-push-on @click="enable.mutate()">{{ $t("开启") }}</el-button>
        <el-button size="small" class="!ml-0" data-enable-push-later @click="later">{{ $t("以后再说") }}</el-button>
      </div>
    </div>
    <button type="button" class="tap-area absolute right-2.5 top-2.5 grid size-6 place-items-center rounded-md text-muted-foreground hover:bg-raised hover:text-foreground" :aria-label="$t('关闭')" @click="later">
      <X class="size-3.5" />
    </button>
  </aside>
</template>
