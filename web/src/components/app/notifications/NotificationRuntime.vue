<script setup lang="ts">
// Mounted once in the signed-in shell (ShellFrame): turns the user stream's notification frames into this
// device's notifications (lib/notifications.ts), keeps the iOS app badge on the server's count (lib/badgeSync.ts),
// opens the page a clicked notification points at, registers the device on sign-in. In front (or without the OS's permission) a notification is an in-app card (NotificationToasts);
// the inbox keeps it.
// The Android app's new versions are announced here too: 更新 opens 更新与版本, which downloads it.
import { onMounted, onScopeDispose } from "vue";
import { useRouter } from "vue-router";
import { fetchMyNotifications } from "@/api/notifications";
import { $t } from "@/i18n";
import { startBadgeSync } from "@/lib/badgeSync";
import { currentClient } from "@/lib/clientShell";
import { desktopBridge } from "@/lib/desktop";
import { nativeHost } from "@/lib/host";
import { inAppToasts } from "@/lib/inAppToasts";
import { createNotifier, deviceKind, emitNotification, onNotificationFrame, webPushOn } from "@/lib/notifications";
import { permission, refreshPermission, registerIos, syncOnce } from "@/lib/pushDevice";
import { toast } from "@/lib/toast";
import { safeFrom } from "@/router";
import NotificationToasts from "./NotificationToasts.vue";

const router = useRouter();
const kind = deviceKind();
const desktop = desktopBridge();
const host = nativeHost();

const go = (url: string) => {
  const to = safeFrom(url);
  if (to) void router.push(to);
};

const offerUpdate = ({ version }: { version: string }) => toast.info($t("发现新版本 {version}", { version }), { label: $t("更新"), onClick: () => currentClient()?.openSettings(true) });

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
      inApp: inAppToasts,
    }),
  ),
);

const onWorkerMessage = (e: MessageEvent) => e.data?.type === "at:navigate" && go(e.data.url);
onMounted(() => {
  void refreshPermission(kind);
  syncOnce(kind);
  const desk = desktop?.onNavigate?.(go);
  const open = host?.onNotificationOpen?.(go);
  const token = host?.onPushToken?.(({ token, apnsEnv, bundleId }) => void registerIos(token, apnsEnv, bundleId).catch(() => {}));
  const update = host?.onUpdateAvailable?.(offerUpdate);
  const badge = startBadgeSync({ kind, total: async () => (await fetchMyNotifications()).unread_total, emit: emitNotification });
  [desk, open, token, update, badge].forEach((stop) => stop && stops.push(stop));
  const sw = navigator.serviceWorker;
  if (!sw) return;
  sw.addEventListener("message", onWorkerMessage);
  stops.push(() => sw.removeEventListener("message", onWorkerMessage));
});
</script>

<template>
  <!-- On body: out of the shell's overflow and stacking contexts, and not a column of its flex row. -->
  <Teleport to="body"><NotificationToasts :stack="inAppToasts" @open="go" /></Teleport>
</template>
