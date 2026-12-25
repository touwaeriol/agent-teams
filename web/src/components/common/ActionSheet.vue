<script setup lang="ts">
// An action sheet (design #107 §5 确认 / 菜单), the touch platforms' answer to a confirm dialog: on iOS
// a group of actions over the bottom edge with 取消 apart (destructive ones in red; centred on iPad), on
// Android a bottom sheet list. `v-model:open`; picking an action closes it and emits `select`.
import { $t } from "@/i18n";
import { haptic } from "@/lib/haptics";
import { useReducedMotion } from "@/lib/motion";
import { usePlatform } from "@/lib/platform";
import { useSheetForm } from "@/lib/sheet";
import type { Component } from "vue";
import { computed, useId } from "vue";
import BottomSheet from "./BottomSheet.vue";
import { useModalLayer } from "./useModalLayer";

export interface SheetAction {
  key: string;
  label: string;
  danger?: boolean;
  icon?: Component;
}

const props = withDefaults(defineProps<{ title?: string; description?: string; actions: SheetAction[]; cancelLabel?: string }>(), {
  title: undefined,
  description: undefined,
  cancelLabel: () => $t("取消"),
});
const open = defineModel<boolean>("open", { required: true });
const emit = defineEmits<{ select: [key: string] }>();

const ios = usePlatform().platform === "ios";
const form = useSheetForm();
const reduced = useReducedMotion();
const centred = computed(() => form.value === "card" || form.value === "dialog");
const role = computed(() => (props.actions.some((a) => a.danger) ? "alertdialog" : "dialog"));
const headId = useId();
const motion = computed(() => (reduced.value || centred.value ? { in: "at-fade at-fade-in", out: "at-fade at-fade-out" } : { in: "at-sheet-up-in", out: "at-sheet-up-out" }));

// iOS draws its own layer; Android reuses BottomSheet (which runs its own copy of this plumbing).
const iosOpen = computed({ get: () => ios && open.value, set: (v: boolean) => (open.value = v) });
const { mounted, zIndex, layer, panel, close, onLeft } = useModalLayer(iosOpen);

function pick(key: string) {
  if (props.actions.find((a) => a.key === key)?.danger) haptic("warning");
  // First the choice: the caller may forget what the sheet was about once it is closed.
  emit("select", key);
  open.value = false;
}
</script>

<template>
  <Teleport v-if="ios" to="body">
    <div v-if="mounted" ref="layer" class="at-sheet-layer" :style="{ zIndex }">
      <Transition enter-active-class="at-fade at-fade-in" leave-active-class="at-fade at-fade-out" appear>
        <div v-if="open" class="at-sheet-scrim is-light" @click="close" />
      </Transition>
      <Transition :enter-active-class="motion.in" :leave-active-class="motion.out" appear @after-leave="onLeft">
        <div v-if="open" ref="panel" class="at-asheet" :class="{ 'is-centred': centred }" :role="role" aria-modal="true" :aria-labelledby="title ? headId : undefined" tabindex="-1">
          <div class="at-asheet-group">
            <div v-if="title || description" class="at-asheet-head">
              <div v-if="title" :id="headId" class="font-semibold">{{ title }}</div>
              <div v-if="description">{{ description }}</div>
            </div>
            <button v-for="a in actions" :key="a.key" type="button" :class="{ 'is-danger': a.danger }" @click="pick(a.key)">{{ a.label }}</button>
          </div>
          <div class="at-asheet-group">
            <button type="button" class="font-semibold" @click="close">{{ cancelLabel }}</button>
          </div>
        </div>
      </Transition>
    </div>
  </Teleport>
  <BottomSheet v-else v-model:open="open" fit hide-close :role="role" :aria-label="title">
    <div v-if="title || description" class="px-1 pb-2">
      <h2 v-if="title" class="text-[17px] font-semibold leading-6">{{ title }}</h2>
      <p v-if="description" class="mt-1 text-[13px] leading-5 text-muted-foreground">{{ description }}</p>
    </div>
    <div class="flex flex-col">
      <button v-for="a in actions" :key="a.key" type="button" class="at-msheet-row" :class="{ 'is-danger': a.danger }" @click="pick(a.key)">
        <component :is="a.icon" v-if="a.icon" class="size-5 shrink-0" />
        <span class="truncate">{{ a.label }}</span>
      </button>
      <button type="button" class="at-msheet-row" @click="open = false">{{ cancelLabel }}</button>
    </div>
  </BottomSheet>
</template>

<style>
.at-asheet {
  position: absolute;
  inset-inline: max(8px, var(--safe-left)) max(8px, var(--safe-right));
  bottom: calc(var(--safe-bottom) + 8px);
  display: flex;
  flex-direction: column;
  gap: 8px;
  outline: none;
  pointer-events: auto;
}
.at-asheet.is-centred { inset: 0; margin: auto; width: min(340px, calc(100% - 40px)); height: max-content; }
.at-asheet-group {
  overflow: hidden;
  border-radius: 14px;
  background: hsl(var(--panel) / 0.94);
  -webkit-backdrop-filter: blur(30px);
  backdrop-filter: blur(30px);
}
.at-asheet-head { padding: 12px 16px; font-size: 13px; line-height: 18px; text-align: center; color: hsl(var(--muted-foreground)); }
.at-asheet-group > button {
  display: block;
  width: 100%;
  min-height: 56px;
  padding: 0 16px;
  font-size: 1.1rem;
  color: hsl(var(--info));
  border-top: 0.5px solid hsl(var(--border));
}
.at-asheet-group > button:first-child { border-top: 0; }
.at-asheet-group > button:active { background: hsl(var(--raised)); }
.at-asheet-group > button.is-danger { color: hsl(var(--bad)); }
.at-msheet-row { display: flex; align-items: center; gap: 16px; min-height: 56px; padding: 0 8px; border-radius: 12px; font-size: 1rem; text-align: left; }
.at-msheet-row:active { background: hsl(var(--raised)); }
.at-msheet-row.is-danger { color: hsl(var(--bad)); }
</style>
