<script setup lang="ts">
// A whole-number field of the role dialog. Plain text with a numeric keyboard, no min / max / step:
// the browser's own checks (a step mismatch, bad input) would block the dialog's form without a word,
// so the rules live in lib/roles (contextProblems, maxTurnsProblems) and show next to the fields.
import { numberOf } from "@/lib/roles";

const value = defineModel<number | null | undefined>({ required: true });
</script>

<template>
  <el-input inputmode="numeric" :model-value="value == null ? '' : String(value)" @update:model-value="(v: string) => (value = numberOf(v))" />
</template>
