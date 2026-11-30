<script setup lang="ts">
// Office board: the pixel office (src/office) for one project, a full-screen page of the project
// shell (route meta.full): the shell keeps the project's event stream; the page paints the body dark.
import { $t } from "@/i18n";
import { computed, onBeforeUnmount, onMounted } from "vue";
import { useRoute } from "vue-router";
import { errorText } from "@/api/mutations";
import { useOfficeSnapshot, useProject } from "@/api/queries";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import NavButton from "@/components/shell/NavButton.vue";
import { DARK } from "./office/logic";
import OfficeView from "./office/OfficeView.vue";

const route = useRoute();
const pid = computed(() => String(route.params.pid ?? ""));
const project = useProject(pid);
const snapshot = useOfficeSnapshot(pid);
let previous = "";
onMounted(() => {
  previous = document.body.style.background;
  document.body.style.background = DARK.page;
});
onBeforeUnmount(() => (document.body.style.background = previous));
</script>

<template>
  <div v-if="snapshot.error.value" class="flex h-full flex-col">
    <div class="p-3 md:hidden"><NavButton /></div>
    <EmptyState class="flex-1" :title="$t('办公室打不开')" :description="errorText(snapshot.error.value)" />
  </div>
  <div v-else-if="!snapshot.data.value || !project.data.value" class="flex h-full flex-col" :style="{ background: DARK.page }">
    <div class="p-3 md:hidden"><NavButton class="border-[#343844] bg-[#23262F] text-[#F0EDE6] hover:bg-[#2E323D]" /></div>
    <Loading class="flex-1" />
  </div>
  <OfficeView
    v-else
    :key="pid"
    :pid="pid"
    :name="project.data.value.name"
    :snapshot="snapshot.data.value"
    :layout-id="snapshot.data.value.layout_id || project.data.value.office_layout"
  />
</template>
