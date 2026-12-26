<script setup lang="ts">
// 通知和确认: this project's push, the observer and the daily digest, and what its employees may do without asking.
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { useMyNotifications, useSaveNotifications } from "@/api/notifications";
import { useRoles } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import { $t } from "@/i18n";
import { usesAsk } from "@/lib/roles";
import { toggleMuted } from "@/pages/settings/notifications/notifications";
import ApprovalRows from "./ApprovalRows.vue";
import Divider from "./Divider.vue";
import Heading from "./Heading.vue";
import SwitchRow from "./SwitchRow.vue";
import { useUpdate } from "./useUpdate";

const props = defineProps<{ project: ProjectView }>();
const update = useUpdate(() => props.project.id);
const roles = useRoles();
const ask = computed(() => usesAsk(roles.data.value?.roles ?? []));
const mine = useMyNotifications();
const settings = computed(() => mine.data.value?.settings);
const save = useSaveNotifications();
const setPush = (on: boolean) => settings.value && save.mutate({ ...settings.value, muted_projects: toggleMuted(settings.value.muted_projects, props.project.id, !on) });
</script>

<template>
  <div class="flex flex-col">
    <Heading>
      {{ $t("通知和确认") }}
      <template #action>
        <RouterLink to="/settings/notifications" class="text-[13px] text-brand hover:underline">{{ $t("全局通知设置") }}</RouterLink>
      </template>
    </Heading>
    <p class="-mt-1 pb-2 text-[13px] leading-5 text-muted-foreground">{{ $t("只管这个项目。手机与桌面设备、免打扰时段在“设置 → 通知”里设。") }}</p>
    <SwitchRow
      v-if="settings"
      :title="$t('本项目的推送')"
      :desc="settings.enabled ? $t('需要你处理的事、里程碑完成和严重偏离会发系统推送；关掉就对本项目静音。') : $t('“接收系统通知”总开关关着，现在所有项目都不推送；到“全局通知设置”里打开。')"
      :checked="!settings.muted_projects?.includes(project.id)"
      @change="setPush"
    />
    <SwitchRow
      :title="$t('成员提问时通知我')"
      :desc="$t('员工提问或请求审批时给你发通知（含手机和桌面推送）。关掉后不再通知，卡片照样在收件箱里等你。')"
      :checked="project.delivery.notify_on_ask"
      @change="(v: boolean) => update.mutate({ delivery: { notify_on_ask: v } })"
    />
    <SwitchRow
      :title="$t('项目观察员')"
      :desc="$t('每天早上 8 点和里程碑完成时，对照项目目标检查一次，发现遗漏或跑偏就写进首页“值得关注”，严重的会马上提醒你；和上次相比没有变化就跳过。检查会用你的模型额度，所以以前建的项目默认关着。')"
      :note="$t('关掉后，没推进、CI 失败、节点离线这类问题仍会提示，它们不用模型。')"
      :checked="project.observer"
      @change="(v: boolean) => update.mutate({ observer: v })"
    />
    <SwitchRow
      :title="$t('每日摘要')"
      :desc="$t('把本项目的进展和仍在等你的事放进每天的摘要；没有变化的日子不发。发送时间在“全局通知设置”里改。')"
      :checked="project.digest"
      @change="(v: boolean) => update.mutate({ digest: v })"
    />
    <Divider />
    <span class="pb-1 pt-1 text-[13px] font-medium text-muted-foreground">{{ $t("权限确认") }}</span>
    <ApprovalRows :project="project" />
    <span v-if="!ask" class="pt-1 text-xs leading-[18px] text-muted-foreground">{{ $t("现在所有成员岗位都是“直接执行”，不会弹权限确认；有岗位改成“逐条问”时，上面两项才起作用。") }}</span>
  </div>
</template>
