<script setup lang="ts">
// 设置 → 通知: this device's push state (turn it on, send a test), which notifications the account gets (master
// switch, per kind), 免打扰 hours, muted projects, and the devices registered for push. Every switch saves at once.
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
import { $t } from "@/i18n";
import { deviceKind, webPushOn } from "@/lib/notifications";
import { disableWebPush, enableThisDevice, permission, refreshPermission } from "@/lib/pushDevice";
import { toast } from "@/lib/toast";
import { timeAgo } from "@/lib/utils";
import { DEVICE_LABEL, deviceStatus, PLATFORM_LABEL, toggleMuted, TYPE_ROWS, zoneOptions } from "./notifications/notifications";

const qc = useQueryClient();
const mine = useMyNotifications();
const devices = usePushDevices();
const projects = useProjects();

const kind = deviceKind();
const status = computed(() => deviceStatus(kind, permission.value, webPushOn.value));
const types = TYPE_ROWS();
const platformLabel = PLATFORM_LABEL();
onMounted(() => void refreshPermission(kind));

/** A plain copy (reactive proxies cannot be structuredClone'd). */
const copy = (s: NotificationSettings): NotificationSettings => JSON.parse(JSON.stringify(s));
const form = ref<NotificationSettings | null>(null);
watch(
  () => mine.data.value?.settings,
  (s) => s && (form.value = copy(s)),
  { immediate: true },
);
const zones = computed(() => zoneOptions(form.value?.dnd.timezone ?? ""));
const ownProjects = computed(() => (projects.data.value ?? []).filter((p) => p.kind === "project" && !p.archived));

const save = useAction((body: NotificationSettings) => notifications.save(body), {
  onSuccess: (view: MyNotificationsView) => qc.setQueryData(notificationKeys.mine, view),
});
const persist = () => form.value && save.mutate(copy(form.value));
function mute(pid: string, muted: boolean) {
  if (!form.value) return;
  form.value.muted_projects = toggleMuted(form.value.muted_projects, pid, muted);
  persist();
}

const devicesChanged = { invalidate: [notificationKeys.devices] };
const enable = useAction(() => enableThisDevice(kind, mine.data.value?.push.vapid_public_key ?? ""), {
  ...devicesChanged,
  onSuccess: (p) => (p === "granted" ? toast.success($t("系统通知已开启")) : toast.info($t("通知被拒绝了，可以稍后在系统或浏览器设置里开启"))),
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

const canEnable = computed(() => kind !== "desktop" && permission.value !== "granted" && permission.value !== "unsupported");
const webOff = computed(() => kind === "web" && webPushOn.value);
const webNoVapid = computed(() => kind === "web" && mine.data.value && !mine.data.value.push.vapid_public_key);
</script>

<template>
  <ScrollPage :title="$t('通知')">
  <main class="at-settings px-4 pb-14 pt-4 sm:px-8 sm:pt-8">
    <div class="flex w-full flex-col gap-5">
      <div class="flex flex-col gap-1.5">
        <h1 class="text-2xl font-semibold single:hidden">{{ $t("通知") }}</h1>
        <p class="text-[13px] text-muted-foreground">{{ $t("有需要你拍板的提问、审批或待验收时，发系统通知到你的手机、电脑和浏览器。") }}</p>
      </div>
      <Loading v-if="!form" />
      <template v-else>
        <Card class="gap-3.5" data-device-card>
          <CardTitle>{{ $t("当前设备") }}</CardTitle>
          <div class="flex flex-wrap items-center gap-2 text-[13px]">
            <span class="font-medium">{{ DEVICE_LABEL()[kind] }}</span>
            <StatusBadge :tone="status.tone" :label="status.text" dot data-device-status />
          </div>
          <Callout v-if="kind === 'ios' && mine.data.value && !mine.data.value.push.apns_configured" tone="warn">{{ $t("管理员尚未配置服务端 APNs 密钥") }}</Callout>
          <Callout v-if="webNoVapid" tone="info">{{ $t("服务器没有 Web 推送密钥：只有打开着的页面能弹出通知。") }}</Callout>
          <div class="flex flex-wrap gap-2">
            <el-button v-if="webOff" :loading="disable.isPending.value" data-push-disable @click="disable.mutate()">{{ $t("停用本机推送") }}</el-button>
            <el-button v-else-if="canEnable" type="primary" :disabled="permission === 'denied'" :loading="enable.isPending.value" data-push-enable @click="enable.mutate()">
              {{ kind === "ios" ? $t("开启系统通知") : $t("开启浏览器推送") }}
            </el-button>
            <el-button :loading="test.isPending.value" data-push-test @click="test.mutate()">{{ $t("发送测试通知") }}</el-button>
          </div>
        </Card>

        <Card class="gap-3">
          <div class="flex items-center justify-between gap-3">
            <CardTitle>{{ $t("接收系统通知") }}</CardTitle>
            <el-switch v-model="form.enabled" :aria-label="$t('接收系统通知')" data-notify-enabled @change="persist" />
          </div>
          <div v-for="t in types" :key="t.key" class="flex items-center gap-3 rounded-lg bg-background px-3 py-2.5 text-[13px]">
            <span class="min-w-0 flex-1">
              <span class="block font-medium">{{ t.label }}</span>
              <span class="text-xs text-muted-foreground">{{ t.hint }}</span>
            </span>
            <el-switch v-model="form.types[t.key]" :disabled="!form.enabled" :aria-label="t.label" :data-notify-type="t.key" @change="persist" />
          </div>
        </Card>

        <Card class="gap-3.5">
          <div class="flex items-center justify-between gap-3">
            <CardTitle>{{ $t("开启免打扰时段") }}</CardTitle>
            <el-switch v-model="form.dnd.enabled" :aria-label="$t('开启免打扰时段')" data-dnd-enabled @change="persist" />
          </div>
          <p class="-mt-1.5 text-[13px] text-muted-foreground">{{ $t("这段时间里不发系统通知，待处理的事仍然留在收件箱里。") }}</p>
          <div class="flex flex-wrap items-center gap-2 text-[13px]">
            <el-time-select v-model="form.dnd.start" :disabled="!form.dnd.enabled" start="00:00" end="23:30" step="00:30" :clearable="false" class="!w-28" :aria-label="$t('开始')" @change="persist" />
            <span>—</span>
            <el-time-select v-model="form.dnd.end" :disabled="!form.dnd.enabled" start="00:00" end="23:30" step="00:30" :clearable="false" class="!w-28" :aria-label="$t('结束')" @change="persist" />
            <el-select v-model="form.dnd.timezone" filterable :disabled="!form.dnd.enabled" class="!w-56" :aria-label="$t('时区')" @change="persist">
              <el-option v-for="z in zones" :key="z" :value="z" :label="z" />
            </el-select>
          </div>
        </Card>

        <Card v-if="ownProjects.length" class="gap-3">
          <CardTitle>{{ $t("按项目静音") }}</CardTitle>
          <p class="-mt-1 text-[13px] text-muted-foreground">{{ $t("静音的项目不再发系统通知。") }}</p>
          <div v-for="p in ownProjects" :key="p.id" class="flex items-center gap-3 rounded-lg bg-background px-3 py-2.5 text-[13px]">
            <span class="min-w-0 flex-1 truncate">{{ p.name }}</span>
            <span class="text-xs text-muted-foreground">{{ $t("静音") }}</span>
            <el-switch :model-value="Boolean(form.muted_projects?.includes(p.id))" :aria-label="$t('静音 {name}', { name: p.name })" :data-mute="p.id" @change="(v) => mute(p.id, Boolean(v))" />
          </div>
        </Card>

        <Card class="gap-3">
          <CardTitle>{{ $t("已注册设备") }}</CardTitle>
          <p v-if="devices.data.value?.length === 0" class="text-[13px] text-muted-foreground">{{ $t("还没有设备注册推送。") }}</p>
          <div v-for="d in devices.data.value ?? []" :key="d.id" class="flex items-center gap-3 rounded-lg bg-background px-3 py-2.5 text-[13px]" data-push-device>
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
        </Card>
      </template>
    </div>
  </main>
  </ScrollPage>
</template>
