<script setup lang="ts">
// 岗位: which member roles this project's leads may use (roles_disabled). The roles themselves are global (设置 → 团队岗位).
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { useRoles } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import Loading from "@/components/common/Loading.vue";
import { $t } from "@/i18n";
import { settingsPath } from "@/lib/projectSettings";
import { roleName } from "@/lib/roles";
import { runtimeLabel } from "@/lib/runtimes";
import Heading from "./Heading.vue";
import { memberRoles, toggleRoleOff } from "./logic";
import { useUpdate } from "./useUpdate";

const props = defineProps<{ project: ProjectView }>();
const update = useUpdate(() => props.project.id);
const roles = useRoles();
const members = computed(() => memberRoles(roles.data.value?.roles ?? []));
const off = computed(() => props.project.roles_disabled ?? []);
const toggle = (role: string, on: boolean) => update.mutate({ roles_disabled: toggleRoleOff(off.value, role, on, members.value.map((r) => r.role)) });
</script>

<template>
  <div class="flex flex-col gap-3">
    <Heading>
      {{ $t("岗位") }}
      <template #action>
        <RouterLink :to="{ path: '/settings/team', query: { from: settingsPath(project.id, 'roles') } }" class="text-[13px] text-brand hover:underline">{{ $t("管理全局岗位") }}</RouterLink>
      </template>
    </Heading>
    <p class="-mt-3 text-[13px] leading-5 text-muted-foreground">{{ $t("岗位在全局设置里统一定义，这里只选本项目用哪些。关掉后，本项目的组长不会派活给它，其他项目不受影响。") }}</p>
    <Loading v-if="roles.isLoading.value" />
    <p v-else-if="members.length === 0" class="rounded-xl border border-dashed px-4 py-5 text-center text-[13px] text-muted-foreground">{{ $t("还没有成员岗位，去“管理全局岗位”添加。") }}</p>
    <div v-else class="flex flex-col divide-y rounded-xl border bg-panel">
      <div v-for="r in members" :key="r.role" :data-project-role="r.role" class="flex items-center gap-2.5 px-4 py-3">
        <span class="mt-1.5 size-2.5 shrink-0 self-start rounded-full bg-muted-foreground" :style="{ background: r.look?.color }" aria-hidden="true" />
        <div class="flex min-w-0 flex-1 flex-col gap-0.5">
          <div class="flex flex-wrap items-center gap-1.5">
            <span class="text-[14px] font-medium">{{ roleName(r) }}</span>
            <span class="font-mono text-xs text-muted-foreground">{{ r.role }}</span>
            <span v-if="r.runtime" class="rounded bg-raised px-1.5 py-0.5 text-[11px] text-muted-foreground">{{ runtimeLabel(r.runtime) }}</span>
          </div>
          <span v-if="r.description" class="text-xs leading-5 text-muted-foreground">{{ r.description }}</span>
        </div>
        <el-switch
          :model-value="!off.includes(r.role)"
          :aria-label="$t('在本项目使用 {role}', { role: roleName(r) })"
          class="at-switch-blue shrink-0"
          @change="(v: string | number | boolean) => toggle(r.role, Boolean(v))"
        />
      </div>
    </div>
    <p class="text-xs leading-5 text-muted-foreground">{{ $t("项目统筹和组长每个项目都有，不能关；它们的方案和模型在“模型和并发”里改。") }}</p>
  </div>
</template>
