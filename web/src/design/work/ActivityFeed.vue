<script setup lang="ts">
/** 收件箱的“动态”：不用处理、知道一下就好的事。`list`：手机的分组列表。 */
import { RouterLink } from "vue-router";
import { useProjects } from "@/api/queries";
import GroupedList from "@/components/common/GroupedList.vue";
import ListRow from "@/components/common/ListRow.vue";
import { timeAgo } from "@/lib/utils";
import { ACTIVITY_LOOK, activityAt, activityDays, type Activity } from "./activity";

defineProps<{ list?: boolean }>();
const projects = useProjects();
const days = activityDays();
const projectOf = (a: Activity) => projects.data.value?.find((p) => p.id === a.pid)?.name ?? "";
const meta = (a: Activity) => [ACTIVITY_LOOK[a.kind].label, projectOf(a), timeAgo(activityAt(a))].filter(Boolean).join(" · ");
</script>

<template>
  <template v-if="list">
    <GroupedList v-for="d in days" :key="d.day" :header="d.day">
      <ListRow v-for="a in d.items" :key="a.id" :to="a.to" :title="a.title" :subtitle="meta(a)" :inset="68" data-activity>
        <template #leading>
          <span class="at-icon-tile flex size-10 shrink-0 items-center justify-center text-white" :style="{ background: ACTIVITY_LOOK[a.kind].tile }"><component :is="ACTIVITY_LOOK[a.kind].icon" class="size-5" /></span>
        </template>
      </ListRow>
    </GroupedList>
  </template>
  <div v-else class="flex flex-col gap-5">
    <section v-for="d in days" :key="d.day" class="flex flex-col gap-2">
      <h2 class="text-xs text-muted-foreground">{{ d.day }}</h2>
      <div class="divide-y overflow-hidden rounded-xl border bg-panel">
        <RouterLink v-for="a in d.items" :key="a.id" :to="a.to" class="flex items-start gap-3 px-4 py-3 hover:bg-raised/50" data-activity>
          <span :class="['mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-full', ACTIVITY_LOOK[a.kind].tone]"><component :is="ACTIVITY_LOOK[a.kind].icon" class="size-4" :stroke-width="1.8" /></span>
          <span class="min-w-0 flex-1">
            <span class="block text-sm font-medium leading-5">{{ a.title }}</span>
            <span class="block text-[13px] leading-5 text-muted-foreground">{{ a.detail }}</span>
            <span class="block text-xs leading-5 text-muted-foreground">{{ meta(a) }}</span>
          </span>
        </RouterLink>
      </div>
    </section>
  </div>
</template>
