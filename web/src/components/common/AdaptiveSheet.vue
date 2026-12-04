<script setup lang="ts">
// A modal that takes the window's form (lib/sheet.ts sheetForm): the desktop's centred el-dialog as
// before, a BottomSheet on phones, the iPad form card, the Android tablet's ≤ 640 sheet. Same slots
// either way: header (or title / description), default, footer. `v-model:open`.
// The default slot is rendered once and teleported into whichever form is up (an empty [data-sheet-host] in its body),
// so a window that crosses 1024 while the sheet is open (rotating an iPad, a fold, Stage Manager) moves the content
// instead of remounting it: field values, focus-independent component state and drafts survive. Scroll positions do not
// (the scrolling box is the form's own body, which is new), so the content starts at its top again; focus goes to the
// new form. Between two forms it waits in a detached box.
import { DIALOG_CLASS, useSheetForm, type Detent } from "@/lib/sheet";
import { computed, reactive, ref, watch } from "vue";
import BottomSheet from "./BottomSheet.vue";

const props = withDefaults(
  defineProps<{
    title?: string;
    description?: string;
    /** Desktop dialog width (any CSS length). */
    width?: string;
    /** The desktop dialog's classes (replace the default at-dialog ones). */
    class?: string;
    /** Desktop: Element's own title bar instead of the h2 + description header. */
    plainTitle?: boolean;
    /** Desktop: centred vertically (Element's default when false: 15vh from the top). */
    alignCenter?: boolean;
    /** The sheet's detent when it opens. */
    detent?: Detent;
    /** Classes for the sheet. */
    sheetClass?: string;
    showClose?: boolean;
    /** The sheet follows its content's height instead of the medium / large detents. */
    fit?: boolean;
    role?: "dialog" | "alertdialog";
    ariaLabel?: string;
    destroyOnClose?: boolean;
  }>(),
  { title: undefined, description: undefined, width: "32rem", class: DIALOG_CLASS, sheetClass: undefined, showClose: true, role: "dialog", ariaLabel: undefined, detent: "medium", alignCenter: true },
);
defineOptions({ inheritAttrs: false });
const open = defineModel<boolean>("open", { required: true });
const emit = defineEmits<{ opened: []; closed: [] }>();
const form = useSheetForm();
const detentNow = ref<Detent>(props.detent);
watch(open, (o) => o && (detentNow.value = props.detent));

const hosts = reactive<{ dialog: Element | null; sheet: Element | null }>({ dialog: null, sheet: null });
const setDialogHost = (el: unknown) => void (hosts.dialog = el as Element | null);
const setSheetHost = (el: unknown) => void (hosts.sheet = el as Element | null);
const host = computed(() => (form.value === "dialog" ? hosts.dialog : hosts.sheet));
const parking = typeof document === "undefined" ? null : document.createElement("div");
/** The content is mounted once a form shows it and stays while open (parked between forms) or while that form keeps its body. */
const live = ref(false);
watch([host, open], ([h, o]) => (live.value = h !== null || (o && live.value)), { flush: "sync" });
</script>

<template>
  <el-dialog
    v-if="form === 'dialog'"
    v-bind="$attrs"
    v-model="open"
    :align-center="alignCenter"
    append-to-body
    :class="$props.class"
    :title="plainTitle ? title : undefined"
    :width="width"
    :show-close="showClose"
    :role="role"
    :aria-label="ariaLabel"
    :destroy-on-close="destroyOnClose"
    @opened="emit('opened')"
    @closed="emit('closed')"
  >
    <template v-if="!plainTitle || $slots.header" #header>
      <slot name="header">
        <div class="flex flex-col gap-1.5 pr-6">
          <h2 class="text-lg font-semibold">{{ title }}</h2>
          <p v-if="description || $slots.description" class="text-[13px] leading-5 text-muted-foreground"><slot name="description">{{ description }}</slot></p>
        </div>
      </slot>
    </template>
    <div :ref="setDialogHost" data-sheet-host />
    <template v-if="$slots.footer" #footer><slot name="footer" /></template>
  </el-dialog>
  <BottomSheet
    v-else
    v-bind="$attrs"
    v-model:open="open"
    v-model:detent="detentNow"
    :title="title"
    :description="description"
    :fit="fit"
    :hide-close="!showClose"
    :role="role"
    :aria-label="ariaLabel"
    :class="sheetClass"
    @opened="emit('opened')"
    @closed="emit('closed')"
  >
    <template v-if="$slots.header" #header><slot name="header" /></template>
    <template v-if="$slots.description" #description><slot name="description" /></template>
    <div :ref="setSheetHost" data-sheet-host />
    <template v-if="$slots.footer" #footer><slot name="footer" /></template>
  </BottomSheet>
  <Teleport v-if="live && (host ?? parking)" :to="(host ?? parking)!"><slot /></Teleport>
</template>
