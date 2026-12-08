<script setup lang="ts">
// One row of a GroupedList (#107 design §5): leading (an icon, 40 px; .at-icon-tile for a coloured tile), the title and a one-line subtitle, a value and
// trailing content, and on iOS the › of a row that opens something. At least 44 / 48 px high (--touch-min), the whole
// row is the target. A link with `to`, else a button (emits click); `static` for a row that does nothing.
//
//   <ListRow :to="…" :title="p.name" :subtitle="timeAgo(p.updated_at)" :inset="68" dim>
//     <template #leading>…</template>
//     <template #trailing><Badge /></template>
//   </ListRow>
import { ChevronRight } from "lucide-vue-next";
import { computed } from "vue";
import { RouterLink, type RouteLocationRaw } from "vue-router";
import { usePlatform } from "@/lib/platform";

const props = withDefaults(
  defineProps<{
    to?: RouteLocationRaw;
    href?: string;
    title?: string;
    subtitle?: string;
    value?: string;
    /** The iOS ›: shown by default on links (never on Android, as in Material lists). */
    chevron?: boolean;
    /** Where the iOS separator above the next row starts (px): 16, or past the leading icon (68). */
    inset?: number;
    /** Archived or done: dimmed. */
    dim?: boolean;
    danger?: boolean;
    /** Centred label (a 退出登录 row). */
    center?: boolean;
    selected?: boolean;
    static?: boolean;
  }>(),
  { to: undefined, href: undefined, title: undefined, subtitle: undefined, value: undefined, chevron: undefined, inset: 16 },
);
defineEmits<{ click: [e: MouseEvent] }>();
const ios = usePlatform().platform !== "android";
const tag = computed(() => (props.to ? RouterLink : props.href ? "a" : props.static ? "div" : "button"));
const showChevron = computed(() => ios && (props.chevron ?? Boolean(props.to || props.href)));
</script>

<template>
  <component
    :is="tag"
    :to="to"
    v-bind="tag === 'a' ? { href, target: '_blank', rel: 'noopener noreferrer' } : {}"
    :type="tag === 'button' ? 'button' : undefined"
    class="at-row"
    :class="{ 'is-dim': dim, 'is-danger': danger, 'is-center': center, 'is-selected': selected, 'is-static': static }"
    :style="{ '--inset': `${inset}px` }"
    @click="$emit('click', $event)"
  >
    <slot name="leading" />
    <span class="at-row-body">
      <slot>
        <span v-if="title" class="at-row-title">{{ title }}</span>
        <span v-if="subtitle || $slots.subtitle" class="at-row-sub"><slot name="subtitle">{{ subtitle }}</slot></span>
      </slot>
    </span>
    <span v-if="value" class="at-row-value">{{ value }}</span>
    <slot name="trailing" />
    <ChevronRight v-if="showChevron" class="at-row-chev" aria-hidden="true" />
  </component>
</template>

<style>
.at-row {
  position: relative;
  display: flex;
  width: 100%;
  min-height: max(44px, var(--touch-min));
  align-items: center;
  gap: 12px;
  padding: 0 16px;
  text-align: left;
  background: hsl(var(--panel));
  color: hsl(var(--foreground));
  transition: background-color 0.15s;
  -webkit-touch-callout: none;
  -webkit-tap-highlight-color: transparent;
}
.at-row:not(.is-static):active, .at-row.is-selected { background: hsl(var(--accent)); }
.at-row:focus-visible { outline: 2px solid hsl(var(--ring)); outline-offset: -2px; }
.at-row-body { display: flex; min-width: 0; flex: 1; flex-direction: column; gap: 1px; align-self: stretch; justify-content: center; padding: 10px 0; }
.at-row-title { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 1rem; line-height: 1.35; }
.at-row-sub { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 0.8125rem; line-height: 1.35; color: hsl(var(--muted-foreground)); }
.at-row-value { flex: 0 1 auto; min-width: 0; max-width: 60%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 0.9375rem; color: hsl(var(--muted-foreground)); }
.at-row-chev { flex: none; width: 1em; height: 1em; stroke-width: 2.4; color: hsl(var(--muted-foreground)); opacity: 0.6; }
.at-row.is-dim > * { opacity: 0.55; }
.at-row.is-danger { color: hsl(var(--bad)); }
.at-row.is-center { justify-content: center; }
.at-row.is-center .at-row-body { flex: none; align-items: center; }
/* GroupedList draws the iOS separator as the body's ::before, placed against the row (--inset from its left edge). */
.at-row-body::before { pointer-events: none; }
/* A leading icon tile (40 px): rounded square on iOS, round on Android. */
.at-icon-tile { border-radius: 10px; }
[data-platform="android"] .at-icon-tile { border-radius: 9999px; }
[data-platform="android"] .at-row { min-height: 56px; gap: 16px; background: transparent; }
[data-platform="android"] .at-row-sub { font-size: 0.875rem; }
</style>
