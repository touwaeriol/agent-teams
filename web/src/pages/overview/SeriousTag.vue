<script setup lang="ts">
// The mark of a serious finding: an icon and the word, not only a colour.
import { $t } from "@/i18n";
import { TriangleAlert } from "lucide-vue-next";
</script>

<template>
  <span class="inline-flex items-center gap-1 whitespace-nowrap rounded-md bg-bad/10 px-1.5 py-px align-[1px] text-xs font-medium leading-[18px] text-bad" data-finding-serious><TriangleAlert class="size-3" :stroke-width="2.2" aria-hidden="true" />{{ $t("严重") }}</span>
</template>
