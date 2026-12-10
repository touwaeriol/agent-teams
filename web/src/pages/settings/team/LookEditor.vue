<script setup lang="ts">
import { $t } from "@/i18n";
/** The role's look controls in the detail's look area (#157): palette, outfit, accessory, or a random one. */
import { Shuffle } from "lucide-vue-next";
import { computed } from "vue";
import { roles as roleActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import type { Look, RoleView } from "@/api/views";
import type { OfficeLayout } from "@/office";
import ToggleChip from "./ToggleChip.vue";

const props = defineProps<{ role: RoleView; layout: OfficeLayout }>();
const emit = defineEmits<{ change: [look: Look] }>();
const look = computed(() => props.role.look);
const set = (patch: Partial<Look>) => emit("change", { ...look.value, ...patch });
const random = useAction(() => roleActions.randomLook(props.role.role), { onSuccess: (l) => emit("change", l) });
const KEY = "w-[30px] shrink-0 text-[11.5px] text-muted-foreground";
</script>

<template>
  <div class="flex min-w-0 flex-col gap-1.5 text-xs" data-look-editor>
    <span class="flex flex-wrap items-center gap-1.5">
      <span :class="KEY">{{ $t("颜色") }}</span>
      <button
        v-for="hex in layout.looks.colors"
        :key="hex"
        type="button"
        :aria-label="$t('颜色 {hex}', { hex })"
        :aria-pressed="look.color === hex"
        class="size-[18px] rounded-full border-2 border-white p-0"
        :style="{ background: hex, boxShadow: look.color === hex ? '0 0 0 2px #1F1E1C' : '0 0 0 1px hsl(var(--border))' }"
        @click="set({ color: hex })"
      />
      <button type="button" :disabled="random.isPending.value" class="ml-auto inline-flex h-6 items-center gap-1 rounded-md border border-dashed border-[#C9C5BC] bg-white px-2 dark:bg-transparent" data-look-random @click="random.mutate()">
        <Shuffle class="size-3" />{{ $t("随机换一个") }}
      </button>
    </span>
    <span class="flex flex-wrap items-center gap-1.5">
      <span :class="KEY">{{ $t("衣着") }}</span>
      <ToggleChip v-for="(piece, key) in layout.looks.outfits" :key="key" :on="look.outfit === key" @click="set({ outfit: String(key) })">{{ piece.label }}</ToggleChip>
    </span>
    <span class="flex flex-wrap items-center gap-1.5">
      <span :class="KEY">{{ $t("配饰") }}</span>
      <ToggleChip v-for="(piece, key) in layout.looks.accessories" :key="key" :on="look.accessory === key" @click="set({ accessory: String(key) })">{{ piece.label }}</ToggleChip>
      <span class="ml-auto text-[11px] text-[#8A877F]">{{ $t("发色和编号按成员自动区分") }}</span>
    </span>
  </div>
</template>
