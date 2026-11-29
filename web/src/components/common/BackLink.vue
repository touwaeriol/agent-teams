<script setup lang="ts">
// A "返回" link (see lib/back): back where the user came from in this app, else to `fallback`.
import type { RouteLocationRaw } from "vue-router";
import { useBack } from "@/lib/back";

const props = defineProps<{ fallback: RouteLocationRaw }>();
const { href, onClick } = useBack(() => props.fallback);
</script>

<template>
  <a :href="href" data-back-link="" @click="onClick"><slot /></a>
</template>
