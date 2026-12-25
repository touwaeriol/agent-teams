<script setup lang="ts">
// 设置 → 通知: preserves every existing notification control (current device, send test, master switch, category switches,
// DND, per-project mute, registered devices) reorganized into「马上推 / 每日摘要 / 免打扰 / 设备」, adding 里程碑完成,
// 观察员发现偏离目标, 每日摘要 + 发送时间, DND bundled delivery after window ends, and Android system push note.
import { useQueryClient } from "@tanstack/vue-query";
import { computed, onMounted, ref, watch } from "vue";
import { notificationKeys, notifications, useMyNotifications, usePushDevices } from "@/api/notifications";
import { useAction } from "@/api/mutations";
import { useProjects } from "@/api/queries";
import type { MyNotificationsView, NotificationSettings, NotificationTestResult } from "@/api/views";
import Card from "@/components/app/Card.vue";
import CardTitle from "@/components/app/CardTitle.vue";
import Callout from "@/components/common/Callout.vue";
import Loading from "@/components/common/Loading.vue";
import StatusBadge from "@/components/common/StatusBadge.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { designNotifyPrefs, fallbackNotifications, fallbackPushDevices, saveDesignNotifyPrefs } from "@/design/settings/state";
import { $t } from "@/i18n";
import { deviceKind, webPushOn } from "@/lib/notifications";
import { usePlatform } from "@/lib/platform";
import { announceEnabled, disableWebPush, enableThisDevice, permission, refreshPermission } from "@/lib/pushDevice";
import { toast } from "@/lib/toast";
import { timeAgo } from "@/lib/utils";
import { DEVICE_LABEL, deviceStatus, PLATFORM_LABEL, toggleMuted, TYPE_ROWS, zoneOptions } from "./notifications/notifications";

const qc = useQueryClient();
const mine = useMyNotifications();
const devices = usePushDevices();
const projects = useProjects();

const isAndroid = usePlatform().platform === "android";
const kind = deviceKind();
const status = computed(() =>
  isAndroid ? { text: "安卓暂不支持系统推送", tone: "neutral" as const } : deviceStatus(kind, permission.value, webPushOn.value),
);
const currentDeviceName = computed(() => (isAndroid ? "Android 客户端" : DEVICE_LABEL()[kind]));
const types = TYPE_ROWS();
const platformLabel = PLATFORM_LABEL();
onMounted(() => void refreshPermission(kind));

const usingFallback = computed(() => mine.isError.value);
const mineView = computed(() => (usingFallback.value ? fallbackNotifications : mine.data.value));
const deviceList = computed(() => (devices.isError.value ? fallbackPushDevices : (devices.data.value ?? [])));

/** A plain copy (reactive proxies cannot be structuredClone'd). */
const copy = (s: NotificationSettings): NotificationSettings => JSON.parse(JSON.stringify(s));
const form = ref<NotificationSettings | null>(null);
watch(
  () => mineView.value?.settings,
  (s) => s && (form.value = copy(s)),
  { immediate: true },
);
const zones = computed(() => zoneOptions(form.value?.dnd.timezone ?? ""));
const ownProjects = computed(() => (projects.data.value ?? []).filter((p) => p.kind === "project" && !p.archived));

const save = useAction(
  (body: NotificationSettings) => {
    if (usingFallback.value) {
      fallbackNotifications.settings = copy(body);
      return Promise.resolve(fallbackNotifications);
    }
    return notifications.save(body);
  },
  {
    onSuccess: (view: MyNotificationsView) => qc.setQueryData(notificationKeys.mine, view),
  },
);
const persist = () => form.value && save.mutate(copy(form.value));
function mute(pid: string, muted: boolean) {
  if (!form.value) return;
  form.value.muted_projects = toggleMuted(form.value.muted_projects, pid, muted);
  persist();
}

const devicesChanged = { invalidate: [notificationKeys.devices] };
const enable = useAction(() => enableThisDevice(kind, mineView.value?.push.vapid_public_key ?? ""), {
  ...devicesChanged,
  onSuccess: announceEnabled,
});
const disable = useAction(() => disableWebPush(deviceList.value), { ...devicesChanged, success: $t("已停用本机推送") });
const remove = useAction(
  (id: string) => {
    if (devices.isError.value) {
      const idx = fallbackPushDevices.findIndex((d) => d.id === id);
      if (idx >= 0) fallbackPushDevices.splice(idx, 1);
      return Promise.resolve();
    }
    return notifications.removeDevice(id);
  },
  { ...devicesChanged, success: $t("已移除") },
);

function testResult(r: NotificationTestResult) {
  if (r.errors?.length) toast.error(r.errors.join("\n"));
  if (r.sent > 0) toast.success($t("已发送到 {n} 台设备", { n: r.sent }));
  else if (r.sse) toast.success($t("测试通知已发到打开的页面"));
  else if (!r.errors?.length) toast.info($t("没有可以接收通知的设备"));
}
const test = useAction(
  () => (usingFallback.value ? Promise.resolve({ sent: deviceList.value.length, sse: true, errors: null }) : notifications.test()),
  { onSuccess: testResult },
);

const canEnable = computed(() => !isAndroid && kind !== "desktop" && permission.value !== "granted" && permission.value !== "unsupported");
const webOff = computed(() => kind === "web" && webPushOn.value);
const webNoVapid = computed(() => kind === "web" && mineView.value && !mineView.value.push.vapid_public_key);
</script>

<template>
  <ScrollPage :title="$t('通知')">
  <main class="at-settings px-4 pb-14 pt-4 sm:px-8 sm:pt-8">
    <div class="flex w-full flex-col gap-5">
      <div class="flex flex-col gap-1.5">
        <h1 class="text-2xl font-semibold single:hidden">{{ $t("通知") }}</h1>
        <p class="text-[13px] text-muted-foreground">对所有项目生效：要你决定的事和重要节点马上推，一般进展合成每日摘要；单个项目可在项目设置里单独关。</p>
      </div>
      <Loading v-if="!form" />
      <template v-else>
        <!-- 1. 马上推 -->
        <Card class="gap-3">
          <div class="flex flex-wrap items-center justify-between gap-3">
            <div class="flex flex-col gap-0.5">
              <CardTitle>马上推</CardTitle>
              <span class="text-xs text-muted-foreground">需要你拍板或重要进展，立即发系统通知；右侧是接收系统通知总开关。</span>
            </div>
            <label class="flex items-center gap-2 text-[13px]">
              <span class="text-muted-foreground">{{ $t("接收系统通知") }}</span>
              <el-switch v-model="form.enabled" :aria-label="$t('接收系统通知')" data-notify-enabled @change="persist" />
            </label>
          </div>

          <div v-for="t in types" :key="t.key" class="flex items-center gap-3 rounded-lg bg-background px-3 py-2.5 text-[13px]">
            <span class="min-w-0 flex-1">
              <span class="block font-medium">{{ t.label }}</span>
              <span class="text-xs text-muted-foreground">{{ t.hint }}</span>
            </span>
            <el-switch v-model="form.types[t.key]" :disabled="!form.enabled" :aria-label="t.label" :data-notify-type="t.key" @change="persist" />
          </div>

          <div class="flex items-center gap-3 rounded-lg bg-background px-3 py-2.5 text-[13px]">
            <span class="min-w-0 flex-1">
              <span class="block font-medium">里程碑完成</span>
              <span class="text-xs text-muted-foreground">每完成一个里程碑时发一条推送提醒你</span>
            </span>
            <el-switch
              v-model="designNotifyPrefs.milestone_done"
              :disabled="!form.enabled"
              aria-label="里程碑完成"
              data-notify-extra="milestone_done"
              @change="saveDesignNotifyPrefs"
            />
          </div>

          <div class="flex items-center gap-3 rounded-lg bg-background px-3 py-2.5 text-[13px]">
            <span class="min-w-0 flex-1">
              <span class="block font-medium">观察员发现偏离目标</span>
              <span class="text-xs text-muted-foreground">对照项目目标发现遗漏或严重跑偏时提醒，每个项目每天最多 3 条</span>
            </span>
            <el-switch
              v-model="designNotifyPrefs.observer_drift"
              :disabled="!form.enabled"
              aria-label="观察员发现偏离目标"
              data-notify-extra="observer_drift"
              @change="saveDesignNotifyPrefs"
            />
          </div>
        </Card>

        <!-- 2. 每日摘要 -->
        <Card class="gap-3.5">
          <div class="flex items-center justify-between gap-3">
            <CardTitle>每日摘要</CardTitle>
            <el-switch
              v-model="designNotifyPrefs.digest_enabled"
              :disabled="!form.enabled"
              aria-label="每日摘要"
              data-digest-enabled
              @change="saveDesignNotifyPrefs"
            />
          </div>
          <p class="-mt-1.5 text-[13px] text-muted-foreground">
            每天一条，把所有项目完成的任务、一般风险和仍在等你的事合在一起发；没有变化的日子不发。
          </p>
          <div class="flex flex-wrap items-center justify-between gap-3 rounded-lg bg-background px-3 py-2.5 text-[13px]">
            <span class="flex flex-col gap-0.5">
              <span class="font-medium">发送时间</span>
              <span class="text-xs text-muted-foreground">按下方免打扰所选时区每天定时汇总</span>
            </span>
            <el-time-select
              v-model="designNotifyPrefs.digest_time"
              :disabled="!form.enabled || !designNotifyPrefs.digest_enabled"
              start="06:00"
              end="22:00"
              step="00:30"
              :clearable="false"
              class="!w-32"
              aria-label="发送时间"
              @change="saveDesignNotifyPrefs"
            />
          </div>
        </Card>

        <!-- 3. 免打扰（含按项目静音） -->
        <Card class="gap-3.5">
          <div class="flex items-center justify-between gap-3">
            <CardTitle>免打扰</CardTitle>
            <el-switch v-model="form.dnd.enabled" :aria-label="$t('开启免打扰时段')" data-dnd-enabled @change="persist" />
          </div>
          <p class="-mt-1.5 text-[13px] text-muted-foreground">
            时段内不弹系统通知，期间的通知结束后合成一条发；待处理的事仍然留在收件箱里。
          </p>
          <div class="flex flex-wrap items-center gap-2 text-[13px]">
            <el-time-select v-model="form.dnd.start" :disabled="!form.dnd.enabled" start="00:00" end="23:30" step="00:30" :clearable="false" class="!w-28" :aria-label="$t('开始')" @change="persist" />
            <span>—</span>
            <el-time-select v-model="form.dnd.end" :disabled="!form.dnd.enabled" start="00:00" end="23:30" step="00:30" :clearable="false" class="!w-28" :aria-label="$t('结束')" @change="persist" />
            <el-select v-model="form.dnd.timezone" filterable :disabled="!form.dnd.enabled" class="!w-56" :aria-label="$t('时区')" @change="persist">
              <el-option v-for="z in zones" :key="z" :value="z" :label="z" />
            </el-select>
          </div>

          <template v-if="ownProjects.length">
            <div class="mt-1 border-t pt-3">
              <div class="flex flex-col gap-0.5 pb-2">
                <span class="text-sm font-semibold">{{ $t("按项目静音") }}</span>
                <span class="text-[13px] text-muted-foreground">{{ $t("静音的项目不再发系统通知。") }}</span>
              </div>
              <div class="flex flex-col gap-2">
                <div v-for="p in ownProjects" :key="p.id" class="flex items-center gap-3 rounded-lg bg-background px-3 py-2.5 text-[13px]">
                  <span class="min-w-0 flex-1 truncate">{{ p.name }}</span>
                  <span class="text-xs text-muted-foreground">{{ $t("静音") }}</span>
                  <el-switch :model-value="Boolean(form.muted_projects?.includes(p.id))" :aria-label="$t('静音 {name}', { name: p.name })" :data-mute="p.id" @change="(v) => mute(p.id, Boolean(v))" />
                </div>
              </div>
            </div>
          </template>
        </Card>

        <!-- 4. 设备 -->
        <Card class="gap-3.5" data-device-card>
          <CardTitle>设备</CardTitle>

          <div class="flex flex-col gap-2.5 rounded-lg bg-background px-3.5 py-3">
            <div class="flex flex-wrap items-center justify-between gap-2 text-[13px]">
              <div class="flex flex-wrap items-center gap-2">
                <span class="text-xs text-muted-foreground">{{ $t("当前设备") }}：</span>
                <span class="font-medium">{{ currentDeviceName }}</span>
                <StatusBadge :tone="status.tone" :label="status.text" dot data-device-status />
              </div>
              <div class="flex flex-wrap gap-2">
                <el-button v-if="webOff" size="small" :loading="disable.isPending.value" data-push-disable @click="disable.mutate()">{{ $t("停用本机推送") }}</el-button>
                <el-button v-else-if="canEnable" size="small" type="primary" :disabled="permission === 'denied'" :loading="enable.isPending.value" data-push-enable @click="enable.mutate()">
                  {{ kind === "ios" ? $t("开启系统通知") : $t("开启浏览器推送") }}
                </el-button>
                <el-button size="small" :loading="test.isPending.value" data-push-test @click="test.mutate()">{{ $t("发送测试通知") }}</el-button>
              </div>
            </div>
            <Callout v-if="kind === 'ios' && mineView && !mineView.push.apns_configured" tone="warn">{{ $t("管理员尚未配置服务端 APNs 密钥") }}</Callout>
            <Callout v-if="webNoVapid" tone="info">{{ $t("服务器没有 Web 推送密钥：只有打开着的页面能弹出通知。") }}</Callout>
          </div>

          <div class="flex flex-col gap-2">
            <span class="text-xs font-medium text-muted-foreground">{{ $t("已注册设备") }}</span>
            <p v-if="deviceList.length === 0" class="text-[13px] text-muted-foreground">{{ $t("还没有设备注册推送。") }}</p>
            <div v-for="d in deviceList" :key="d.id" class="flex items-center gap-3 rounded-lg bg-background px-3 py-2.5 text-[13px]" data-push-device>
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
          </div>

          <div class="flex items-center gap-3 rounded-lg border border-dashed border-border bg-background/60 px-3 py-2.5 text-[13px]" data-android-push-note>
            <StatusBadge tone="neutral" label="Android" />
            <span class="min-w-0 flex-1 text-xs leading-5 text-muted-foreground">
              安卓客户端暂不支持系统推送；打开 App 时可在收件箱和项目首页看到所有待处理事项。
            </span>
            <span class="shrink-0 text-xs text-muted-foreground">暂不支持系统推送</span>
          </div>
        </Card>
      </template>
    </div>
  </main>
  </ScrollPage>
</template>
