<script setup lang="ts">
// A box in the home's side column: title (with an optional count), a link or a note on the right, its content.
// On phones it can be one line: `brief` stands for the content, or, with `collapsible`, a tap on the title shows it.
import { ChevronDown, ChevronRight } from "lucide-vue-next";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import { useSingleColumn } from "@/components/shell/nav";

const props = defineProps<{ title: string; count?: number; to?: string; link?: string; note?: string; brief?: string; collapsible?: boolean }>();
const single = useSingleColumn();
const open = ref(false);
const folds = computed(() => single.value && props.collapsible);
const hidden = computed(() => (folds.value ? !open.value : single.value && Boolean(props.brief)));
</script>

<template>
  <section class="flex flex-col gap-2 rounded-xl border bg-panel p-4 single:px-3.5 single:py-2.5">
    <div class="flex items-center justify-between gap-2">
      <h2 class="flex min-w-0 items-center gap-1.5 text-sm font-semibold">
        <button v-if="folds" type="button" class="tap-area flex shrink-0 items-center gap-1.5" :aria-expanded="open" data-side-fold @click="open = !open">
          {{ title }}<ChevronDown :class="['size-3.5 text-muted-foreground transition-transform duration-150', !open && '-rotate-90']" :stroke-width="1.8" />
        </button>
        <template v-else>{{ title }}</template>
        <span v-if="count" class="flex h-[18px] min-w-[18px] items-center justify-center rounded-full bg-warn/15 px-1.5 text-[11px] text-warn">{{ count }}</span>
        <span v-if="hidden && brief" class="truncate text-xs font-normal text-muted-foreground" data-side-brief>{{ brief }}</span>
      </h2>
      <RouterLink v-if="to" :to="to" class="tap-area inline-flex shrink-0 items-center gap-0.5 text-xs text-muted-foreground transition-colors hover:text-foreground hover:underline">
        {{ link }}<ChevronRight class="size-3.5" :stroke-width="1.8" />
      </RouterLink>
      <span v-else-if="note" class="text-xs text-muted-foreground">{{ note }}</span>
    </div>
    <!-- Kept while hidden: the findings answer ?finding= even when there are none. -->
    <div v-show="!hidden" class="flex flex-col gap-2"><slot /></div>
  </section>
</template>
