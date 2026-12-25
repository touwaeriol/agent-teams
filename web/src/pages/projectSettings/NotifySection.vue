<script setup lang="ts">
// 通知和确认: this project's push switch, ask notifications, observer switch, daily digest switch,
// default auto-approve, and lead review timeout.
import { useQueryClient } from "@tanstack/vue-query";
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { notificationKeys, notifications, useMyNotifications } from "@/api/notifications";
import { useRoles } from "@/api/queries";
import type { MyNotificationsView, NotificationSettings, ProjectView } from "@/api/views";
import { planOf } from "@/design/plan";
import { projectPushDisabled } from "@/design/settings/state";
import { $t } from "@/i18n";
import { usesAsk } from "@/lib/roles";
import { toggleMuted } from "@/pages/settings/notifications/notifications";
import ApprovalRows from "./ApprovalRows.vue";
import Divider from "./Divider.vue";
import Heading from "./Heading.vue";
import SwitchRow from "./SwitchRow.vue";
import { useUpdate } from "./useUpdate";

const props = defineProps<{ project: ProjectView }>();
const qc = useQueryClient();
const update = useUpdate(() => props.project.id);
const roles = useRoles();
const ask = computed(() => usesAsk(roles.data.value?.roles ?? []));
const plan = computed(() => planOf(props.project.id));

const mine = useMyNotifications();
const pushEnabled = computed(() => {
  const muted = mine.data.value?.settings.muted_projects;
  if (muted) return !muted.includes(props.project.id);
  return !projectPushDisabled[props.project.id];
});

async function setPushEnabled(on: boolean) {
  projectPushDisabled[props.project.id] = !on;
  const current = mine.data.value?.settings;
  if (!current) return;
  const next: NotificationSettings = {
    ...(JSON.parse(JSON.stringify(current)) as NotificationSettings),
    muted_projects: toggleMuted(current.muted_projects, props.project.id, !on),
  };
  try {
    const saved: MyNotificationsView = await notifications.save(next);
    qc.setQueryData(notificationKeys.mine, saved);
  } catch {
    // standalone mock without /api/me/notifications keeps local state
  }
}
</script>

<template>
  <div class="flex flex-col">
    <Heading>
      通知和确认
      <template #action>
        <RouterLink to="/settings/notifications" class="text-[13px] text-brand hover:underline">全局通知设置</RouterLink>
      </template>
    </Heading>
    <p class="-mt-1 pb-2 text-[13px] leading-5 text-muted-foreground">只管这个项目。手机与桌面设备、免打扰时段在“设置 → 通知”里设。</p>

    <SwitchRow
      title="本项目的推送"
      desc="打开时，本项目需要你处理的事、里程碑完成和严重偏离会发系统推送；关掉则对本项目静音。"
      :checked="pushEnabled"
      @change="setPushEnabled"
    />
    <SwitchRow
      :title="$t('成员提问时通知我')"
      :desc="$t('员工提问或请求审批时给你发通知（含手机和桌面推送）。关掉后不再通知，卡片照样在待处理里等你。')"
      :checked="project.delivery.notify_on_ask"
      @change="(v: boolean) => update.mutate({ delivery: { notify_on_ask: v } })"
    />
    <SwitchRow
      title="项目观察员"
      desc="每天对照项目目标检查一次，发现遗漏或跑偏时写进首页“值得关注”并提醒你。没有变化的日子不运行。"
      :checked="plan.observer"
      @change="(v: boolean) => (plan.observer = v)"
    />
    <SwitchRow
      title="每日摘要"
      desc="每天 09:00 把本项目的进展和仍在等你的事归入每日摘要；没有变化的日子不发。"
      :checked="plan.digest"
      @change="(v: boolean) => (plan.digest = v)"
    />

    <Divider />
    <span class="pb-1 pt-1 text-[13px] font-medium text-muted-foreground">权限确认</span>
    <ApprovalRows :project="project" />
    <span v-if="!ask" class="pt-1 text-xs leading-[18px] text-muted-foreground">
      提示：当前所有成员岗位都是“直接执行”，有岗位改成“逐条问”时上面两项审批规则生效。
    </span>
  </div>
</template>
