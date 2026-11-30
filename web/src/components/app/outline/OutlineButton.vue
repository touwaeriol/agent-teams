<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * 「≡ N」 in a chat's header (session, thread, coordinator): opens the conversation outline, a
 * 380px popover under it on desktop and a bottom drawer on phones. The rail's 打开大纲 opens it too.
 * `place`: the header copy shows on desktop only, the dock copy (above the message box) on phones only.
 */
import { List } from "lucide-vue-next";
import { computed, ref } from "vue";
import { useUserTurns } from "@/api/queries";
import { useIsMobile } from "@/lib/media";
import { cn } from "@/lib/utils";
import OutlinePanel from "./OutlinePanel.vue";
import { outlineOpen, setOutlineOpen } from "./state";

const props = withDefaults(defineProps<{ cid: string | undefined; place?: "header" | "dock" }>(), { place: "header" });
const turns = useUserTurns(() => props.cid);
const count = computed(() => turns.data.value?.length ?? 0);
const phone = useIsMobile();
const here = computed(() => phone.value === (props.place === "dock"));
const panel = ref<InstanceType<typeof OutlinePanel> | null>(null);
const open = computed({
  get: () => outlineOpen(props.cid),
  set: (on: boolean) => props.cid && setOutlineOpen(props.cid, on),
});
const label = computed(() => $t("会话大纲（{n} 轮）", { n: count.value }));
const BUTTON = "flex h-8 shrink-0 items-center gap-1 rounded-lg px-1.5 text-[#4A4843] transition-colors hover:bg-raised dark:text-foreground/80";
</script>

<template>
  <template v-if="here && cid">
    <button v-if="phone" type="button" :aria-label="label" :title="label" :aria-expanded="open" :class="cn(BUTTON, open && 'bg-raised')" data-outline-button @click="open = true">
      <List class="size-[17px]" :stroke-width="1.8" />
      <span class="text-xs tabular-nums">{{ count }}</span>
    </button>
    <el-popover v-else v-model:visible="open" trigger="click" placement="bottom-end" :width="380" :show-arrow="false" popper-class="!p-0 !rounded-xl overflow-hidden" @after-enter="panel?.focus()">
      <template #reference>
        <button type="button" :aria-label="label" :title="label" :aria-expanded="open" :class="cn(BUTTON, open && 'bg-raised')" data-outline-button>
          <List class="size-[17px]" :stroke-width="1.8" />
          <span class="text-xs tabular-nums">{{ count }}</span>
        </button>
      </template>
      <div class="h-[min(560px,70vh)]">
        <OutlinePanel v-if="open" ref="panel" :cid="cid" @close="open = false" />
      </div>
    </el-popover>
    <el-drawer v-if="phone" v-model="open" direction="btt" size="78%" append-to-body :with-header="false" class="!rounded-t-2xl" body-class="!p-0">
      <div class="flex h-full flex-col">
        <div class="mx-auto mt-2 h-1 w-9 shrink-0 rounded bg-input" />
        <OutlinePanel v-if="open" :cid="cid" mobile class="min-h-0 flex-1" @close="open = false" />
      </div>
    </el-drawer>
  </template>
</template>
