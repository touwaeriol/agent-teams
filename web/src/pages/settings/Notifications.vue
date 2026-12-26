<script setup lang="ts">
// 设置 → 通知: what is pushed at once (master switch, per kind), the daily digest, 免打扰 hours with the muted projects, and
// the devices (this one: turn push on, send a test; all registered ones). Every switch saves at once.
import { computed, onMounted } from "vue";
import { notificationKeys, notifications, useMyNotifications, usePushDevices, useSaveNotifications } from "@/api/notifications";
import { useAction } from "@/api/mutations";
import { useProjects } from "@/api/queries";
import type { NotificationKind, NotificationSettings, NotificationTestResult } from "@/api/views";
import Card from "@/components/app/Card.vue";
import CardTitle from "@/components/app/CardTitle.vue";
import Callout from "@/components/common/Callout.vue";
import Loading from "@/components/common/Loading.vue";
import StatusBadge from "@/components/common/StatusBadge.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { $t } from "@/i18n";
import { deviceKind, webPushOn } from "@/lib/notifications";
import { usePlatform } from "@/lib/platform";
import { announceEnabled, disableWebPush, enableThisDevice, permission, refreshPermission } from "@/lib/pushDevice";
import { toast } from "@/lib/toast";
import { timeAgo } from "@/lib/utils";
import { DEVICE_LABEL, deviceStatus, PLATFORM_LABEL, toggleMuted, typeRows, zoneOptions } from "./notifications/notifications";

const mine = useMyNotifications();
const devices = usePushDevices();
const projects = useProjects();

const kind = deviceKind();
const { platform, shell } = usePlatform();
/** The Android app has no system push yet (Chrome on Android does Web Push). */
const androidApp = platform === "android" && shell === "app";
const status = computed(() => deviceStatus(kind, permission.value, webPushOn.value, androidApp));
const platformLabel = PLATFORM_LABEL();
onMounted(() => void refreshPermission(kind));

const settings = computed(() => mine.data.value?.settings);
const save = useSaveNotifications();
const set = (patch: Partial<NotificationSettings>) => settings.value && save.mutate({ ...settings.value, ...patch });
const setType = (key: NotificationKind, on: boolean) => settings.value && set({ types: { ...settings.value.types, [key]: on } });
const setDnd = (patch: Partial<NotificationSettings["dnd"]>) => settings.value && set({ dnd: { ...settings.value.dnd, ...patch } });
const setDigest = (patch: Partial<NonNullable<NotificationSettings["digest"]>>) => settings.value?.digest && set({ digest: { ...settings.value.digest, ...patch } });
const mute = (pid: string, muted: boolean) => set({ muted_projects: toggleMuted(settings.value?.muted_projects ?? null, pid, muted) });
const zones = computed(() => zoneOptions(settings.value?.dnd.timezone ?? ""));
const ownProjects = computed(() => (projects.data.value ?? []).filter((p) => p.kind === "project" && !p.archived));

const devicesChanged = { invalidate: [notificationKeys.devices] };
const enable = useAction(() => enableThisDevice(kind, mine.data.value?.push.vapid_public_key ?? ""), {
  ...devicesChanged,
  onSuccess: announceEnabled,
});
const disable = useAction(() => disableWebPush(devices.data.value ?? []), { ...devicesChanged, success: $t("已停用本机推送") });
const remove = useAction((id: string) => notifications.removeDevice(id), { ...devicesChanged, success: $t("已移除") });

function testResult(r: NotificationTestResult) {
  if (r.errors?.length) toast.error(r.errors.join("\n"));
  if (r.sent > 0) toast.success($t("已发送到 {n} 台设备", { n: r.sent }));
  else if (r.sse) toast.success($t("测试通知已发到打开的页面"));
  else if (!r.errors?.length) toast.info($t("没有可以接收通知的设备"));
}
const test = useAction(() => notifications.test(), { onSuccess: testResult });

const canEnable = computed(() => !androidApp && kind !== "desktop" && permission.value !== "granted" && permission.value !== "unsupported");
const webOff = computed(() => kind === "web" && webPushOn.value);
const webNoVapid = computed(() => kind === "web" && mine.data.value && !mine.data.value.push.vapid_public_key);
const ROW = "flex items-center gap-3 rounded-lg bg-background px-3 py-2.5 text-[13px]";
</script>

<template>
  <ScrollPage :title="$t('通知')">
  <main class="at-settings px-4 pb-14 pt-4 sm:px-8 sm:pt-8">
    <div class="flex w-full flex-col gap-5">
      <div class="flex flex-col gap-1.5">
        <h1 class="text-2xl font-semibold single:hidden">{{ $t("通知") }}</h1>
        <p class="text-[13px] text-muted-foreground">{{ $t("对所有项目生效：要你决定的事和重要节点马上推，一般进展合成每日摘要；单个项目可以在它的项目设置里关。") }}</p>
      </div>
      <Loading v-if="!settings" />
      <template v-else>
        <Card class="gap-3">
          <div class="flex items-center justify-between gap-3">
            <CardTitle>{{ $t("马上推") }}</CardTitle>
            <span class="flex shrink-0 items-center gap-2">
              <span class="text-xs text-muted-foreground">{{ $t("接收系统通知") }}</span>
              <el-switch :model-value="settings.enabled" :aria-label="$t('接收系统通知')" data-notify-enabled @change="(v) => set({ enabled: Boolean(v) })" />
            </span>
          </div>
          <p class="-mt-1.5 text-[13px] text-muted-foreground">{{ $t("要你拍板的事和重要进展，立即发系统通知；右上角是总开关，关着时摘要也不发。") }}</p>
          <div v-for="t in typeRows(settings.types)" :key="t.key" :class="ROW">
            <span class="min-w-0 flex-1">
              <span class="block font-medium">{{ t.label }}</span>
              <span class="text-xs text-muted-foreground">{{ t.hint }}</span>
            </span>
            <el-switch :model-value="settings.types[t.key]" :disabled="!settings.enabled" :aria-label="t.label" :data-notify-type="t.key" @change="(v) => setType(t.key, Boolean(v))" />
          </div>
        </Card>

        <Card v-if="settings.digest" class="gap-3.5" data-digest-card>
          <div class="flex items-center justify-between gap-3">
            <CardTitle>{{ $t("每日摘要") }}</CardTitle>
            <el-switch :model-value="settings.digest.enabled" :disabled="!settings.enabled" :aria-label="$t('每日摘要')" data-digest-enabled @change="(v) => setDigest({ enabled: Boolean(v) })" />
          </div>
          <p class="-mt-1.5 text-[13px] text-muted-foreground">{{ $t("每天一条，把所有项目的进展、一般风险和仍在等你的事合在一起发；没有变化的日子不发。") }}</p>
          <div :class="[ROW, 'flex-wrap justify-between']">
            <span class="flex flex-col gap-0.5">
              <span class="font-medium">{{ $t("发送时间") }}</span>
              <span class="text-xs text-muted-foreground">{{ $t("按下面免打扰所选的时区（{zone}）", { zone: settings.dnd.timezone }) }}</span>
            </span>
            <el-time-select :model-value="settings.digest.time" :disabled="!settings.enabled || !settings.digest.enabled" start="00:00" end="23:30" step="00:30" :clearable="false" class="!w-32" :aria-label="$t('发送时间')" @change="(time: string) => setDigest({ time })" />
          </div>
        </Card>

        <Card class="gap-3.5">
          <div class="flex items-center justify-between gap-3">
            <CardTitle>{{ $t("免打扰") }}</CardTitle>
            <el-switch :model-value="settings.dnd.enabled" :aria-label="$t('开启免打扰时段')" data-dnd-enabled @change="(v) => setDnd({ enabled: Boolean(v) })" />
          </div>
          <p class="-mt-1.5 text-[13px] text-muted-foreground">{{ $t("这段时间里不发系统通知，结束后把期间的合成一条发；待处理的事仍然留在收件箱里。") }}</p>
          <div class="flex flex-wrap items-center gap-2 text-[13px]">
            <el-time-select :model-value="settings.dnd.start" :disabled="!settings.dnd.enabled" start="00:00" end="23:30" step="00:30" :clearable="false" class="!w-28" :aria-label="$t('开始')" @change="(start: string) => setDnd({ start })" />
            <span>—</span>
            <el-time-select :model-value="settings.dnd.end" :disabled="!settings.dnd.enabled" start="00:00" end="23:30" step="00:30" :clearable="false" class="!w-28" :aria-label="$t('结束')" @change="(end: string) => setDnd({ end })" />
            <el-select :model-value="settings.dnd.timezone" filterable :disabled="!settings.dnd.enabled && !settings.digest?.enabled" class="!w-56" :aria-label="$t('时区')" @change="(timezone: string) => setDnd({ timezone })">
              <el-option v-for="z in zones" :key="z" :value="z" :label="z" />
            </el-select>
          </div>
          <div v-if="ownProjects.length" class="flex flex-col gap-2 border-t pt-3">
            <span class="text-sm font-semibold">{{ $t("按项目静音") }}</span>
            <span class="-mt-1.5 text-[13px] text-muted-foreground">{{ $t("静音的项目不再发系统通知。") }}</span>
            <div v-for="p in ownProjects" :key="p.id" :class="ROW">
              <span class="min-w-0 flex-1 truncate">{{ p.name }}</span>
              <span class="text-xs text-muted-foreground">{{ $t("静音") }}</span>
              <el-switch :model-value="Boolean(settings.muted_projects?.includes(p.id))" :aria-label="$t('静音 {name}', { name: p.name })" :data-mute="p.id" @change="(v) => mute(p.id, Boolean(v))" />
            </div>
          </div>
        </Card>

        <Card class="gap-3.5" data-device-card>
          <CardTitle>{{ $t("设备") }}</CardTitle>
          <div class="flex flex-col gap-2.5 rounded-lg bg-background px-3 py-3 text-[13px]">
            <div class="flex flex-wrap items-center gap-2">
              <span class="text-xs text-muted-foreground">{{ $t("当前设备") }}</span>
              <span class="font-medium">{{ androidApp ? "Android" : DEVICE_LABEL()[kind] }}</span>
              <StatusBadge :tone="status.tone" :label="status.text" dot data-device-status />
              <span class="ml-auto flex flex-wrap gap-2">
                <el-button v-if="webOff" size="small" :loading="disable.isPending.value" data-push-disable @click="disable.mutate()">{{ $t("停用本机推送") }}</el-button>
                <el-button v-else-if="canEnable" size="small" type="primary" :disabled="permission === 'denied'" :loading="enable.isPending.value" data-push-enable @click="enable.mutate()">
                  {{ kind === "ios" ? $t("开启系统通知") : $t("开启浏览器推送") }}
                </el-button>
                <el-button size="small" class="!ml-0" :loading="test.isPending.value" data-push-test @click="test.mutate()">{{ $t("发送测试通知") }}</el-button>
              </span>
            </div>
            <Callout v-if="kind === 'ios' && mine.data.value && !mine.data.value.push.apns_configured" tone="warn">{{ $t("管理员尚未配置服务端 APNs 密钥") }}</Callout>
            <Callout v-if="webNoVapid && !androidApp" tone="info">{{ $t("服务器没有 Web 推送密钥：只有打开着的页面能弹出通知。") }}</Callout>
          </div>
          <span class="-mb-1.5 text-xs font-medium text-muted-foreground">{{ $t("已注册设备") }}</span>
          <p v-if="devices.data.value?.length === 0" class="text-[13px] text-muted-foreground">{{ $t("还没有设备注册推送。") }}</p>
          <div v-for="d in devices.data.value ?? []" :key="d.id" :class="ROW" data-push-device>
            <StatusBadge tone="neutral" :label="platformLabel[d.platform] ?? d.platform" />
            <span class="min-w-0 flex-1">
              <span class="flex items-center gap-2">
                <span class="truncate">{{ d.device_name || platformLabel[d.platform] }}</span>
                <StatusBadge v-if="d.current_session" tone="primary" :label="$t('当前设备')" />
              </span>
              <span class="text-xs text-muted-foreground">{{ $t("最近活动 {ago}", { ago: timeAgo(d.last_active_at || d.created_at) }) }}</span>
            </span>
            <el-button size="small" :loading="remove.isPending.value && remove.variables.value === d.id" @click="remove.mutate(d.id)">{{ $t("移除") }}</el-button>
          </div>
          <p class="text-xs leading-5 text-muted-foreground" data-android-push-note>{{ $t("安卓客户端暂不支持系统推送：打开 App 后在收件箱和项目首页看等你处理的事。") }}</p>
        </Card>
      </template>
    </div>
  </main>
  </ScrollPage>
</template>
