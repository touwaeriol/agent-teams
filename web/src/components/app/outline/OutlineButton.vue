<script setup lang="ts">
import { $t } from "@/i18n";
/**
 * 「≡ N」: opens the conversation outline. From md up it sits in the chat's header (session, thread,
 * coordinator) and opens a 380px popover; on phones it sits above the message box (ComposerTop)
 * and opens a bottom drawer. Each place renders it only at its own width. The rail's 打开大纲 opens it too.
 */
import { List } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { useUserTurns } from "@/api/queries";
import { useSubtreeActive } from "@/lib/active";
import { useJumpToMessage } from "@/lib/jump";
import { useIsMobile } from "@/lib/media";
import { cn } from "@/lib/utils";
import OutlinePanel from "./OutlinePanel.vue";
import { outlineOpen, setOutlineOpen } from "./state";

const props = withDefaults(defineProps<{ cid: string | undefined; place?: "header" | "composer" }>(), { place: "header" });
const active = useSubtreeActive();
const turns = useUserTurns(() => props.cid);
const count = computed(() => turns.data.value?.length ?? 0);
const phone = useIsMobile();
/** Header from md up, above the message box on phones. */
const here = computed(() => (props.place === "composer") === phone.value);
const panel = ref<InstanceType<typeof OutlinePanel> | null>(null);
const open = computed({
  get: () => active.value && outlineOpen(props.cid),
  set: (on: boolean) => props.cid && setOutlineOpen(props.cid, on),
});
// The jump lives here, not in the panel: the panel unmounts as it closes, which would drop the jump.
const { jump } = useJumpToMessage(() => props.cid);
function pick(id: number) {
  open.value = false;
  void jump({ message: id });
}
watch(active, (on) => {
  if (!on && props.cid && outlineOpen(props.cid)) setOutlineOpen(props.cid, false);
});
const label = computed(() => $t("会话大纲（{n} 轮）", { n: count.value }));
const BUTTON = "flex h-8 shrink-0 items-center gap-1 rounded-lg px-1.5 text-[#4A4843] transition-colors hover:bg-raised dark:text-foreground/80";
</script>

<template>
  <template v-if="cid && here">
    <button
      v-if="phone"
      type="button"
      :aria-label="label"
      :title="label"
      :aria-expanded="open"
      :class="cn(BUTTON, 'h-7 rounded-full border bg-panel px-2.5', open && 'bg-raised')"
      data-outline-button
      @click="open = true"
    >
      <List class="size-[15px]" :stroke-width="1.8" />
      <span class="text-xs tabular-nums">{{ $t("大纲") }} {{ count }}</span>
    </button>
    <el-popover v-else-if="active" v-model:visible="open" trigger="click" placement="bottom-end" :width="380" :show-arrow="false" popper-class="!p-0 !rounded-xl overflow-hidden" @after-enter="panel?.focus()">
      <template #reference>
        <button type="button" :aria-label="label" :title="label" :aria-expanded="open" :class="cn(BUTTON, open && 'bg-raised')" data-outline-button>
          <List class="size-[17px]" :stroke-width="1.8" />
          <span class="text-xs tabular-nums">{{ count }}</span>
        </button>
      </template>
      <div class="h-[min(560px,70vh)]">
        <OutlinePanel v-if="open" ref="panel" :cid="cid" @close="open = false" @pick="pick" />
      </div>
    </el-popover>
    <button v-else type="button" :aria-label="label" :title="label" aria-expanded="false" :class="BUTTON" data-outline-button>
      <List class="size-[17px]" :stroke-width="1.8" />
      <span class="text-xs tabular-nums">{{ count }}</span>
    </button>
    <el-drawer v-if="phone && active" v-model="open" direction="btt" size="78%" append-to-body :with-header="false" class="!rounded-t-2xl" body-class="!p-0">
      <div class="flex h-full flex-col">
        <div class="mx-auto mt-2 h-1 w-9 shrink-0 rounded bg-input" />
        <OutlinePanel v-if="open" :cid="cid" mobile class="min-h-0 flex-1" @close="open = false" @pick="pick" />
      </div>
    </el-drawer>
  </template>
</template>
