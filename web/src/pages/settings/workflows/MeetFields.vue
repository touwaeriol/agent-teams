<script setup lang="ts">
// A meeting step's panel: the attendees (the review steps arrowing into it), who writes the result
// (执笔人), who confirms and ends it (主持人, the writer when not set), who lands it (落地人) and its
// limits ('' / 0 = start_meeting's defaults).
import { $t } from "@/i18n";
import { computed } from "vue";
import type { FlowDraft, FlowStep, StepMeet } from "@/api/views";
import Field from "@/components/common/Field.vue";
import type { RoleChoice } from "./flow";
import { attendees, landerChoices, meetChoices } from "./panel";

const props = defineProps<{ step: FlowStep; flow: FlowDraft; roles: RoleChoice[] }>();
const emit = defineEmits<{ patch: [p: Partial<FlowStep>] }>();
const meet = computed<StepMeet>(() => props.step.meet ?? {});
const who = computed(() => attendees(props.flow, props.step.id));
const choices = computed(() => meetChoices(props.flow, props.step.id));
const landers = computed(() => landerChoices(props.flow, props.roles));

const set = (p: Partial<StepMeet>) => emit("patch", { meet: { ...meet.value, ...p } });
const opt = (v: string) => v || undefined;
</script>

<template>
  <Field :label="$t('参会者')" :hint="$t('连进这一步的审核步骤的执行人；多人审核的每个人都参会。')">
    <p v-if="who.length === 0" class="text-xs text-muted-foreground">{{ $t("还没有审核步骤连进来") }}</p>
    <ul v-else class="flex flex-col gap-0.5 text-[13px]">
      <li v-for="a in who" :key="a.step.id">{{ a.step.name }}<span v-if="a.count > 1" class="text-muted-foreground"> ×{{ a.count }}</span></li>
    </ul>
  </Field>
  <Field v-slot="{ id }" :label="$t('执笔人')" :hint="$t('在会上给出结果的人；不选时是第一个参会者。')">
    <el-select :id="id" :model-value="meet.writer ?? ''" @update:model-value="(v: string) => set({ writer: opt(v) })">
      <el-option value="" :label="$t('第一个参会者')" />
      <el-option v-for="c in choices.writers" :key="c.value" :value="c.value" :label="c.label" />
    </el-select>
  </Field>
  <Field v-slot="{ id }" :label="$t('主持人')" :hint="$t('确认结果并结束会议；不选时等于执笔人。')">
    <el-select :id="id" :model-value="meet.host ?? ''" @update:model-value="(v: string) => set({ host: opt(v) })">
      <el-option value="" :label="$t('同执笔人')" />
      <el-option v-for="c in choices.hosts" :key="c.value" :value="c.value" :label="c.label" />
    </el-select>
  </Field>
  <Field v-slot="{ id }" :label="$t('落地人')" :hint="$t('会后把结果合成最终版的人。')">
    <el-select :id="id" :model-value="meet.lander ?? ''" @update:model-value="(v: string) => set({ lander: opt(v) })">
      <el-option v-for="c in landers" :key="c.value" :value="c.value" :label="c.label" />
    </el-select>
  </Field>
  <div class="grid grid-cols-2 gap-3">
    <Field v-slot="{ id }" :label="$t('时长（分钟）')" :hint="$t('5–60，不填用默认')">
      <el-input-number :id="id" :model-value="meet.max_minutes || undefined" :min="5" :max="60" size="small" controls-position="right" @update:model-value="(v: number | undefined) => set({ max_minutes: v || undefined })" />
    </Field>
    <Field v-slot="{ id }" :label="$t('每人发言次数')" :hint="$t('1–8，不填用默认')">
      <el-input-number :id="id" :model-value="meet.max_turns || undefined" :min="1" :max="8" size="small" controls-position="right" @update:model-value="(v: number | undefined) => set({ max_turns: v || undefined })" />
    </Field>
  </div>
</template>
