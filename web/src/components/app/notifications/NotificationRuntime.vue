<script setup lang="ts">
// Mounted once in the signed-in shell (ShellFrame): turns the user stream's notification frames into this
// device's notifications (lib/notifications.ts), opens the page a clicked notification points at, registers the
// device on sign-in. Without the OS's permission a notification is only a passing toast; the inbox keeps it.
// The Android app's new versions are announced here too: 更新 opens 更新与版本, which downloads it.
import { onMounted, onScopeDispose } from "vue";
import { useRouter } from "vue-router";
import { $t } from "@/i18n";
import { currentClient } from "@/lib/clientShell";
import { desktopBridge } from "@/lib/desktop";
import { nativeHost } from "@/lib/host";
import { createNotifier, deviceKind, onNotificationFrame, webPushOn, hintText, type Shown } from "@/lib/notifications";
import { permission, refreshPermission, registerIos, syncOnce } from "@/lib/pushDevice";
import { toast } from "@/lib/toast";
import { safeFrom } from "@/router";

// It draws nothing: frames become system notifications or toasts.
defineOptions({ render: () => null });

const router = useRouter();
const kind = deviceKind();
const desktop = desktopBridge();
const host = nativeHost();

const go = (url: string) => {
  const to = safeFrom(url);
  if (to) void router.push(to);
};

const offerUpdate = ({ version }: { version: string }) => toast.info($t("发现新版本 {version}", { version }), { label: $t("更新"), onClick: () => currentClient()?.openSettings(true) });

const inApp = (n: Shown) => toast.info(hintText(n), { label: $t("去处理"), onClick: () => go(n.url) });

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
      inApp,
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
  const update = host?.onUpdateAvailable?.(offerUpdate);
  [desk, open, token, update].forEach((stop) => stop && stops.push(stop));
  const sw = navigator.serviceWorker;
  if (!sw) return;
  sw.addEventListener("message", onWorkerMessage);
  stops.push(() => sw.removeEventListener("message", onWorkerMessage));
});
</script>
