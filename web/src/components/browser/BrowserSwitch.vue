<script setup lang="ts">
// The browser being looked at and, in its menu, the others of this task: what kind each is, closing the task's own ones,
// and making a new one.
import { Check, ChevronDown, HatGlasses, Plus, X } from "lucide-vue-next";
import { computed, ref } from "vue";
import type { BrowserSetup, BrowserView } from "@/api/views";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import DropdownMenu from "@/components/common/DropdownMenu.vue";
import { $t } from "@/i18n";
import { browserName, describe, removable, tabsIn } from "@/lib/browser/browsers";
import BrowserIcon from "./BrowserIcon.vue";
import NewBrowserDialog from "./NewBrowserDialog.vue";

const props = defineProps<{
  list: BrowserView[];
  browser: BrowserView | undefined;
  /** The icon alone, where the header has something else to say. */
  bare?: boolean;
}>();
const emit = defineEmits<{ select: [key: string]; create: [kind: "task" | "incognito", setup?: BrowserSetup]; remove: [browser: BrowserView] }>();
const creating = ref(false);
const closing = ref<BrowserView | null>(null);
const asking = ref(false);
const menu = ref<InstanceType<typeof DropdownMenu> | null>(null);
const nameOf = (b: BrowserView | undefined) => (b ? browserName(b, props.list) : $t("浏览器"));
const name = computed(() => nameOf(props.browser));
/** A session has its one browser; the others are a task's. */
const extra = computed(() => props.browser?.kind !== "session");

const COMMANDS: Record<string, () => void> = { new: () => (creating.value = true), incognito: () => emit("create", "incognito"), close: () => closable.value && remove(closable.value) };
const closable = computed(() => (props.browser && removable(props.browser) ? props.browser : undefined));
const command = (c: string) => (Object.hasOwn(COMMANDS, c) ? COMMANDS[c]!() : emit("select", c));
/** One an employee is at asks first. */
function remove(b: BrowserView) {
  menu.value?.close();
  if (!tabsIn(b).some((t) => t.who)) return emit("remove", b);
  closing.value = b;
  asking.value = true;
}
</script>

<template>
  <DropdownMenu ref="menu" popper-class="w-[272px]" @command="command">
    <button type="button" class="flex h-8 min-w-0 shrink-0 items-center gap-1.5 rounded-lg px-2 text-sm font-medium hover:bg-raised aria-expanded:bg-raised" :aria-label="$t('当前是{name}，切换浏览器', { name })" data-browser-switch>
      <BrowserIcon :browser="browser" class="size-4 shrink-0" /><span v-if="!bare" class="max-w-[160px] truncate">{{ name }}</span><ChevronDown class="size-3.5 shrink-0 text-muted-foreground" :stroke-width="1.8" />
    </button>
    <template #menu>
      <el-dropdown-item v-for="b in list" :key="b.id" :command="b.id" :data-browser-pick="b.kind">
        <span class="flex w-full min-w-0 items-center gap-2.5 py-0.5">
          <BrowserIcon :browser="b" class="!size-[17px] shrink-0" />
          <span class="flex min-w-0 flex-1 flex-col"><span class="truncate leading-5">{{ nameOf(b) }}</span><span class="truncate text-xs leading-[18px] text-muted-foreground">{{ describe(b) }}</span></span>
          <Check v-if="b.id === browser?.id" class="!size-4 shrink-0" :stroke-width="2" :aria-label="$t('正在看')" />
          <button v-if="removable(b)" type="button" :aria-label="$t('关闭{name}', { name: nameOf(b) })" :title="$t('关闭{name}', { name: nameOf(b) })" class="tap-area flex size-6 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-accent hover:text-foreground" data-browser-remove @click.stop="remove(b)"><X class="!size-3.5" :stroke-width="2" /></button>
        </span>
      </el-dropdown-item>
      <template v-if="extra">
        <el-dropdown-item :divided="list.length > 0" command="new" data-browser-new><span class="flex items-center gap-2.5"><Plus class="!size-[17px]" :stroke-width="1.8" />{{ $t("新建独立浏览器…") }}</span></el-dropdown-item>
        <el-dropdown-item command="incognito" data-browser-incognito><span class="flex items-center gap-2.5"><HatGlasses class="!size-[17px]" :stroke-width="1.8" />{{ $t("新建无痕浏览器") }}</span></el-dropdown-item>
        <el-dropdown-item v-if="closable" command="close"><span class="flex items-center gap-2.5" data-browser-close-own><X class="!size-[17px]" :stroke-width="1.8" />{{ $t("关闭{name}", { name }) }}</span></el-dropdown-item>
      </template>
    </template>
  </DropdownMenu>
  <NewBrowserDialog v-model:open="creating" @create="(setup) => emit('create', 'task', setup)" />
  <ConfirmAction v-model:open="asking" :title="$t('关闭{name}？', { name: nameOf(closing ?? undefined) })" :description="$t('员工还在用它。关闭后，里面的登录和记录都会清空。')" :confirm-label="$t('关闭')" @confirm="closing && emit('remove', closing)" />
</template>
