<script setup lang="ts">
/** The chat's line of an employee that opened a browser: its tab, or the newest it still has; nothing once all are closed. */
import { computed } from "vue";
import { useBrowsers } from "@/api/queries";
import type { MessageView } from "@/api/views";
import { cardTab } from "@/lib/browser/browsers";
import BrowserCard from "./BrowserCard.vue";

const props = defineProps<{ message: MessageView; cid: string; pid: string }>();
const { data } = useBrowsers(() => props.cid);
const at = computed(() => cardTab(data.value, props.message.meta.browser?.target_id ?? "", props.message.author));
</script>

<template><BrowserCard v-if="at" :at="at" :cid="cid" :pid="pid" /></template>
