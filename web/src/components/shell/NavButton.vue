<script setup lang="ts">
/**
 * The back button pages put at the start of their phone header (it was ☰, the drawer, before #107). Shown in the
 * shell's one-column layout (the `single:` variant) on pages below a tab's first page; it goes back one page (shell/nav.ts useBack). By platform:
 * iOS 「‹ 项目」 (the page it returns to, or 返回), Android an ← icon, elsewhere a round ‹ button.
 */
import { ArrowLeft, ChevronLeft } from "lucide-vue-next";
import { usePlatform } from "@/lib/platform";
import { cn } from "@/lib/utils";
import { useBack } from "./nav";
import { ROUND_BUTTON } from "./shell";

defineProps<{ class?: string }>();
const back = useBack();
const { platform } = usePlatform();
/** In a bar with 首页 / 统筹 (NavBar) the label goes as a whole when it does not fit: it wraps out of sight, leaving the ‹.
 * The shrink is that large so that no fraction of a pixel is taken from the tabs, which would cut a label that fits. */
const LABEL = "flex h-10 min-w-0 items-center group-has-[[data-project-tabs]]/bar:flex-wrap group-has-[[data-project-tabs]]/bar:overflow-hidden";
const IOS = "tap-area -ml-1 flex h-10 min-w-0 max-w-[40%] shrink-0 items-center text-[17px] text-primary active:opacity-50 group-has-[[data-project-tabs]]/bar:min-w-7 group-has-[[data-project-tabs]]/bar:shrink-[99999]";
const ANDROID = "tap-area flex size-10 shrink-0 items-center justify-center rounded-full text-foreground hover:bg-muted active:bg-muted";
</script>

<template>
  <button
    v-if="back.show.value"
    type="button"
    :aria-label="back.label.value"
    :class="cn(platform === 'ios' ? IOS : platform === 'android' ? ANDROID : ROUND_BUTTON, 'hidden single:flex', $props.class)"
    data-back-button
    @click="back.go"
  >
    <span v-if="platform === 'ios'" :class="LABEL">
      <ChevronLeft class="h-10 w-7 shrink-0" :stroke-width="2" />
      <span class="-ml-1 truncate leading-10 group-has-[[data-project-tabs]]/bar:shrink-0">{{ back.label.value }}</span>
    </span>
    <ArrowLeft v-else-if="platform === 'android'" class="size-6" :stroke-width="2" />
    <ChevronLeft v-else class="size-5" :stroke-width="1.8" />
  </button>
</template>
