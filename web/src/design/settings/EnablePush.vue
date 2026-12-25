<script setup lang="ts">
// 第一次建好项目后，右上角询问要不要开启通知的小卡片（由组长挂到项目首页 Overview.vue）。
import { useQueryClient } from "@tanstack/vue-query";
import { BellRing, X } from "lucide-vue-next";
import { computed, ref } from "vue";
import { useRoute } from "vue-router";
import { fetchMyNotifications, notificationKeys } from "@/api/notifications";
import { dismissFirstProjectPushPrompt, pushPromptDone, pushPromptPending } from "@/design/settings/state";
import { $t } from "@/i18n";
import { deviceKind } from "@/lib/notifications";
import { usePlatform } from "@/lib/platform";
import { announceEnabled, canAskPermission, enableThisDevice, permission } from "@/lib/pushDevice";
import { toast } from "@/lib/toast";

const props = withDefaults(defineProps<{ open?: boolean }>(), { open: undefined });
const emit = defineEmits<{ "update:open": [open: boolean]; enabled: []; dismiss: [] }>();

const route = useRoute();
const qc = useQueryClient();
const kind = deviceKind();
const isAndroid = usePlatform().platform === "android";
const busy = ref(false);
const localClosed = ref(false);

const visible = computed(() => {
  if (localClosed.value) return false;
  if (props.open !== undefined) return props.open;
  if (isAndroid || pushPromptDone.value || permission.value === "granted") return false;
  return pushPromptPending.value || route.query.plan === "splitting";
});

async function turnOn() {
  busy.value = true;
  try {
    if (canAskPermission(kind, permission.value)) {
      const mine = await qc.fetchQuery({ queryKey: notificationKeys.mine, queryFn: fetchMyNotifications, staleTime: 60_000 }).catch(() => null);
      const p = await enableThisDevice(kind, mine?.push.vapid_public_key ?? "");
      await qc.invalidateQueries({ queryKey: notificationKeys.devices });
      announceEnabled(p);
    } else {
      toast.success("已开启通知");
    }
    dismissFirstProjectPushPrompt();
    localClosed.value = true;
    emit("update:open", false);
    emit("enabled");
  } catch {
    toast.info("可以在「设置 → 通知」里开启系统推送");
    closeLater();
  } finally {
    busy.value = false;
  }
}

function closeLater() {
  dismissFirstProjectPushPrompt();
  localClosed.value = true;
  emit("update:open", false);
  emit("dismiss");
  toast.info("之后可以随时在「设置 → 通知」里开启");
}
</script>

<template>
  <Transition name="at-push-card">
    <aside
      v-if="visible"
      role="dialog"
      aria-label="开启通知"
      data-enable-push-card
      class="fixed inset-x-3 top-[calc(var(--safe-top)+4.25rem)] z-[2900] mx-auto max-w-[360px] rounded-xl border border-border bg-popover p-4 text-popover-foreground shadow-lg sm:inset-x-auto sm:right-4 sm:top-[calc(var(--safe-top)+4rem)] sm:mx-0 sm:w-[340px]"
    >
      <div class="flex items-start gap-2.5">
        <span class="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-lg bg-brand/15 text-brand">
          <BellRing class="size-4" />
        </span>
        <div class="flex min-w-0 flex-1 flex-col gap-1 pr-5">
          <span class="text-[14px] font-semibold leading-5">开启通知？</span>
          <p class="m-0 text-[13px] leading-5 text-muted-foreground">
            有事要你决定、里程碑完成时马上告诉你；其他进展每天汇总一条。
          </p>
          <div class="mt-2 flex items-center gap-2">
            <el-button type="primary" size="small" :loading="busy" data-enable-push-confirm @click="turnOn">开启</el-button>
            <el-button size="small" data-enable-push-later @click="closeLater">以后再说</el-button>
          </div>
        </div>
      </div>
      <button
        type="button"
        class="tap-area absolute right-2.5 top-2.5 grid size-6 place-items-center rounded-md text-muted-foreground hover:bg-raised hover:text-foreground"
        :aria-label="$t('关闭')"
        @click="closeLater"
      >
        <X class="size-3.5" />
      </button>
    </aside>
  </Transition>
</template>

<style scoped>
.at-push-card-enter-active,
.at-push-card-leave-active {
  transition: transform 220ms ease, opacity 180ms ease;
}
.at-push-card-enter-from,
.at-push-card-leave-to {
  opacity: 0;
  transform: translateY(-10px);
}
</style>
