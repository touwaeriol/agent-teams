<script setup lang="ts">
// Deliverables board (资料库, full page): the library table, plus the “新做一个” chips that
// hand a templated request to the coordinator.
import { $t } from "@/i18n";
import { ArrowLeft } from "lucide-vue-next";
import { computed, ref } from "vue";
import { RouterLink, useRoute } from "vue-router";
import { useMe, useProject } from "@/api/queries";
import BackLink from "@/components/common/BackLink.vue";
import LibraryBrowser from "@/components/app/deliverables/LibraryBrowser.vue";
import { boardLink } from "@/components/shell/lastBoard";
import NavButton from "@/components/shell/NavButton.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import { deliverableKind } from "@/lib/present";
import MakeDialog from "./deliverables/MakeDialog.vue";

const MAKE = ["design", "doc", "slides", "dashboard", "board"].map((k) => ({ kind: k, look: deliverableKind(k) }));
const route = useRoute();
const pid = computed(() => String(route.params.pid ?? ""));
const project = useProject(pid);
const me = useMe();
/** 返回 without in-app history: the project as the user left it (lastBoard). */
const up = computed(() => boardLink(me.data.value?.id, `/projects/${pid.value}`));
const making = ref<string | null>(null);
</script>

<template>
  <ScrollPage :title="$t('资料库')">
    <main class="flex flex-1 flex-col px-4 pb-6 pt-4 sm:px-8 sm:pt-8">
      <div class="mx-auto flex w-full max-w-[1080px] flex-1 flex-col gap-5">
        <div class="flex items-start gap-1">
          <NavButton class="shrink-0 single:hidden" />
          <BackLink :fallback="up" :aria-label="$t('返回')" class="flex size-11 shrink-0 items-center justify-center rounded-lg hover:bg-raised single:hidden md:-ml-2">
            <ArrowLeft class="size-5" :stroke-width="1.8" />
          </BackLink>
          <div class="flex min-w-0 flex-col gap-1">
            <RouterLink :to="`/projects/${pid}`" class="truncate text-xs text-muted-foreground hover:text-foreground">{{ project.data.value?.name ?? $t("项目") }}</RouterLink>
            <h1 class="text-[22px] font-semibold single:hidden">{{ $t("资料库") }}</h1>
          </div>
        </div>
      <section class="flex flex-col gap-2">
        <span class="text-xs text-muted-foreground">{{ $t("让团队做一个新的（交给项目统筹，它会开讨论串去做）") }}</span>
        <div class="flex flex-wrap gap-2">
          <button
            v-for="m in MAKE"
            :key="m.kind"
            type="button"
            class="flex h-9 items-center gap-2 rounded-lg border bg-panel px-3 text-[13px] hover:border-input"
            @click="making = m.kind"
          >
            <span class="flex size-5 items-center justify-center rounded text-[11px] font-bold" :style="{ background: m.look.bg, color: m.look.fg }">{{ m.look.glyph }}</span>
            {{ m.look.label }}
          </button>
        </div>
      </section>
      <section class="flex min-h-[420px] flex-1 flex-col rounded-[14px] border bg-panel px-4 pt-3">
        <LibraryBrowser :pid="pid" variant="page" />
      </section>
    </div>
      <MakeDialog :pid="pid" :kind="making" @close="making = null" />
    </main>
  </ScrollPage>
</template>
