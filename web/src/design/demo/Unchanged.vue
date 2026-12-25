<script setup lang="ts">
// Stands in for a page the design demo leaves out.
import EmptyState from "@/components/common/EmptyState.vue";
import ScrollPage from "@/components/shell/ScrollPage.vue";
</script>

<template>
  <ScrollPage>
    <EmptyState class="m-auto" title="这页没有改动" description="演示里没有放这一页，它和现在的产品一样。" />
  </ScrollPage>
</template>
