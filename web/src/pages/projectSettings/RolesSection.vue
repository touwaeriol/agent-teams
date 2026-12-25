<script setup lang="ts">
// 岗位: per-project toggles for which member roles this project uses (stored in planOf(pid).roles_disabled),
// making clear other projects are unaffected, with a link to global roles that returns here.
import { computed } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useRoles } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import Loading from "@/components/common/Loading.vue";
import { planOf } from "@/design/plan";
import { runtimeLabel } from "@/lib/runtimes";
import Heading from "./Heading.vue";

const props = defineProps<{ project: ProjectView }>();
const route = useRoute();
const router = useRouter();
const roles = useRoles();
const plan = computed(() => planOf(props.project.id));

const memberRoles = computed(() => (roles.data.value?.roles ?? []).filter((r) => r.tier === "member"));

function isEnabled(roleKey: string): boolean {
  return !plan.value.roles_disabled.includes(roleKey);
}

function toggleRole(roleKey: string, on: boolean): void {
  const cur = new Set(plan.value.roles_disabled);
  if (on) cur.delete(roleKey);
  else cur.add(roleKey);
  plan.value.roles_disabled = [...cur];
}

async function openGlobalRoles() {
  const origin = `/projects/${props.project.id}/settings/roles`;
  if (route.path !== origin) await router.replace(origin);
  await router.push({ path: "/settings/team", query: { from: origin } });
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <Heading>
      岗位
      <template #action>
        <button type="button" class="text-[13px] text-brand hover:underline" data-open-global-roles @click="openGlobalRoles">管理全局岗位</button>
      </template>
    </Heading>
    <p class="-mt-3 text-[13px] leading-5 text-muted-foreground">
      岗位在全局设置里统一定义，这里只选本项目启用哪些。关掉后，本项目的组长不会派活给它，其他项目不受影响。
    </p>

    <Loading v-if="roles.isLoading.value" />
    <p v-else-if="memberRoles.length === 0" class="rounded-xl border border-dashed px-4 py-5 text-center text-[13px] text-muted-foreground">
      还没有成员岗位，去“管理全局岗位”添加。
    </p>
    <div v-else class="flex flex-col divide-y rounded-xl border bg-panel">
      <div
        v-for="r in memberRoles"
        :key="r.role"
        :data-project-role="r.role"
        class="flex items-center justify-between gap-3 px-4 py-3"
      >
        <div class="flex min-w-0 flex-1 items-start gap-2.5">
          <span
            class="mt-1.5 size-2.5 shrink-0 rounded-full"
            :style="{ background: r.look?.color || '#4C7BD0' }"
            aria-hidden="true"
          />
          <div class="flex min-w-0 flex-1 flex-col gap-0.5">
            <div class="flex flex-wrap items-center gap-1.5">
              <span class="text-[14px] font-medium">{{ r.title || r.role }}</span>
              <span class="font-mono text-xs text-muted-foreground">{{ r.role }}</span>
              <span v-if="r.runtime" class="rounded bg-raised px-1.5 py-0.5 text-[11px] text-muted-foreground">{{ runtimeLabel(r.runtime) }}</span>
            </div>
            <span v-if="r.description" class="text-xs leading-5 text-muted-foreground">{{ r.description }}</span>
          </div>
        </div>
        <el-switch
          :model-value="isEnabled(r.role)"
          :aria-label="`在本项目使用 ${r.title || r.role}`"
          class="at-switch-blue shrink-0"
          @change="(v: string | number | boolean) => toggleRole(r.role, Boolean(v))"
        />
      </div>
    </div>

    <p class="text-xs leading-5 text-muted-foreground">
      项目统筹和组长是内置岗位，每个项目始终启用；它们的方案和模型在“模型和并发”里调整。要增删岗位或修改技能、权限，请点右上角“管理全局岗位”。
    </p>
  </div>
</template>
