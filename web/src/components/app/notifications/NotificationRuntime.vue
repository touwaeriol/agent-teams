<script setup lang="ts">
// Mounted once in the signed-in shell (ShellFrame): turns the user stream's notification frames into this
// device's notifications (lib/notifications.ts), opens the page a clicked notification points at, registers the
// device on sign-in, and — only once there is something waiting for the user — offers to turn notifications on.
import { useQueryClient } from "@tanstack/vue-query";
import { Bell, X } from "lucide-vue-next";
import { computed, onMounted, onScopeDispose, ref } from "vue";
import { useRouter } from "vue-router";
import { fetchMyNotifications, notificationKeys } from "@/api/notifications";
import { errorText } from "@/api/mutations";
import { useProjects } from "@/api/queries";
import { $t } from "@/i18n";
import { desktopBridge } from "@/lib/desktop";
import { nativeHost } from "@/lib/host";
import { banners, createNotifier, deviceKind, dismissBanner, onNotificationFrame, PROMPT_DISMISSED, webPushOn, type NotificationBanner } from "@/lib/notifications";
import { enableThisDevice, permission, refreshPermission, registerIos, syncOnce } from "@/lib/pushDevice";
import { toast } from "@/lib/toast";
import { safeFrom } from "@/router";

const router = useRouter();
const qc = useQueryClient();
const kind = deviceKind();
const desktop = desktopBridge();
const host = nativeHost();

const go = (url: string) => {
  const to = safeFrom(url);
  if (to) void router.push(to);
};

const stops: (() => void)[] = [];
onScopeDispose(() => stops.forEach((stop) => stop()));

stops.push(
  onNotificationFrame(
    createNotifier({
      kind,
      desktop,
      host,
      hostPermission: () => (permission.value === "unsupported" ? undefined : permission.value),
      Notification: "Notification" in window ? window.Notification : undefined,
      webPushOn: () => webPushOn.value,
      focused: () => document.visibilityState === "visible" && document.hasFocus(),
      currentPath: () => router.currentRoute.value.path,
      navigate: go,
      appBadge: (n) => void (n > 0 ? navigator.setAppBadge?.(n) : navigator.clearAppBadge?.())?.catch(() => {}),
    }),
  ),
);

const onWorkerMessage = (e: MessageEvent) => e.data?.type === "at:navigate" && go(e.data.url);
onMounted(() => {
  void refreshPermission(kind);
  syncOnce(kind);
  const desk = desktop?.onNavigate?.(go);
  const open = host?.onNotificationOpen?.(go);
  const token = host?.onPushToken?.(({ token, apnsEnv }) => void registerIos(token, apnsEnv).catch(() => {}));
  [desk, open, token].forEach((stop) => stop && stops.push(stop));
  const sw = navigator.serviceWorker;
  if (!sw) return;
  sw.addEventListener("message", onWorkerMessage);
  stops.push(() => sw.removeEventListener("message", onWorkerMessage));
});

// The prompt: never on page load by itself, only once a card or a thread waits for the user and the OS can still ask.
const projects = useProjects();
const waiting = computed(() => (projects.data.value ?? []).reduce((n, p) => n + (p.archived ? 0 : p.waiting), 0));
const dismissed = ref(localStorage.getItem(PROMPT_DISMISSED) === "1");
const prompt = computed(() => kind !== "desktop" && permission.value === "prompt" && !dismissed.value && waiting.value > 0);
const asking = ref(false);

function later() {
  localStorage.setItem(PROMPT_DISMISSED, "1");
  dismissed.value = true;
}

async function enable() {
  asking.value = true;
  try {
    const mine = await qc.fetchQuery({ queryKey: notificationKeys.mine, queryFn: fetchMyNotifications, staleTime: 60_000 });
    const result = await enableThisDevice(kind, mine.push.vapid_public_key);
    if (result === "granted") toast.success($t("系统通知已开启"));
    else if (result === "denied") toast.info($t("通知被拒绝了，可以稍后在系统或浏览器设置里开启"));
  } catch (e) {
    toast.error(errorText(e));
  } finally {
    asking.value = false;
  }
}

function open(b: NotificationBanner) {
  dismissBanner(b.tag);
  go(b.url);
}
</script>

<template>
  <div
    v-if="banners.length || prompt"
    class="pointer-events-none fixed inset-x-0 top-0 z-[60] flex flex-col items-center gap-2 px-3 pt-[calc(env(safe-area-inset-top)+12px)] sm:items-end sm:px-5"
    data-notification-layer
  >
    <div
      v-for="b in banners"
      :key="b.tag"
      role="status"
      class="pointer-events-auto flex w-full max-w-[380px] gap-3 rounded-xl border border-border bg-panel p-3.5 shadow-lg"
      data-notification-banner
    >
      <Bell class="mt-0.5 size-4 shrink-0 text-brand" />
      <div class="flex min-w-0 flex-1 flex-col gap-1">
        <span class="truncate text-[13px] font-semibold">{{ b.title }}</span>
        <span v-if="b.body" class="line-clamp-2 text-[13px] text-muted-foreground">{{ b.body }}</span>
        <div class="mt-1.5 flex items-center gap-3">
          <el-button size="small" type="primary" data-banner-open @click="open(b)">{{ $t("去处理") }}</el-button>
          <button v-if="b.canAsk" type="button" class="text-xs text-muted-foreground underline-offset-2 hover:underline" data-banner-enable @click="enable">
            {{ $t("开启系统通知") }}
          </button>
        </div>
      </div>
      <button type="button" class="size-6 shrink-0 text-muted-foreground" :aria-label="$t('关闭')" @click="dismissBanner(b.tag)"><X class="size-4" /></button>
    </div>
    <div v-if="prompt" role="dialog" :aria-label="$t('开启通知')" class="pointer-events-auto flex w-full max-w-[380px] gap-3 rounded-xl border border-border bg-panel p-3.5 shadow-lg" data-notification-prompt>
      <Bell class="mt-0.5 size-4 shrink-0 text-brand" />
      <div class="flex min-w-0 flex-1 flex-col gap-2">
        <span class="text-[13px] leading-5">{{ $t("开启系统通知，有需要你拍板的问题或审批时第一时间提醒你") }}</span>
        <div class="flex items-center gap-2">
          <el-button size="small" type="primary" :loading="asking" data-prompt-enable @click="enable">{{ $t("开启通知") }}</el-button>
          <el-button size="small" text data-prompt-later @click="later">{{ $t("暂不") }}</el-button>
        </div>
      </div>
    </div>
  </div>
</template>
