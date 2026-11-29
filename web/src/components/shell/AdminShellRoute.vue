<script setup lang="ts">
/** Route wrapper: 设置 → 管理 (/admin/*) in the settings shell. The router guard already turns non-admins away (404);
 * the role check here is a second line so nothing admin-only renders for them. */
import { useMe } from "@/api/queries";
import SettingsShell from "./SettingsShell.vue";

const me = useMe();
</script>

<template>
  <SettingsShell v-if="me.data.value?.role === 'admin'" :me="me.data.value" />
</template>
