<script setup lang="ts">
/** A long text of the project with its own 保存: what is typed stays a draft until it is saved, also when saving fails. */
import { computed, ref, watch } from "vue";
import { $t } from "@/i18n";

const props = defineProps<{ id: string; label: string; hint: string; placeholder: string; value: string; max: number; rows: number; busy: boolean }>();
const emit = defineEmits<{ save: [text: string] }>();
const text = ref(props.value);
watch(() => props.value, (v) => (text.value = v));
const dirty = computed(() => text.value !== props.value);
const over = computed(() => text.value.length > props.max);
</script>

<template>
  <div class="flex flex-col gap-2 pb-2">
    <span class="flex flex-col gap-0.5">
      <label :for="id" class="font-medium">{{ label }}</label>
      <span class="text-[13px] leading-5 text-muted-foreground">{{ hint }}</span>
    </span>
    <el-input :id="id" v-model="text" type="textarea" :rows="rows" class="at-raised" :placeholder="placeholder" />
    <span class="flex items-center justify-end gap-3 text-[13px] text-muted-foreground">
      <template v-if="dirty">
        <el-button size="small" text @click="text = value">{{ $t("取消") }}</el-button>
        <el-button size="small" type="primary" class="!ml-0" :disabled="over || busy" @click="emit('save', text)">{{ $t("保存") }}</el-button>
      </template>
      <span :class="['tabular-nums', over && 'text-destructive']">{{ text.length.toLocaleString() }} / {{ max.toLocaleString() }}</span>
    </span>
  </div>
</template>
