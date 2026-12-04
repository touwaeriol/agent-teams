<script setup lang="ts">
/** Route wrapper: the project shell for the signed-in user. */
import { useMe } from "@/api/queries";
import type { Component } from "vue";
import ProjectShell from "./ProjectShell.vue";

defineProps<{ overview?: Component }>();

const me = useMe();
</script>

<template>
  <ProjectShell v-if="me.data.value" :me="me.data.value" :overview="overview" />
</template>
