<script setup lang="ts">
// A section of a phone list (#107 design §5 列表): an optional header, the rows (ListRow, SwipeRow) and an optional
// footer note (.at-search styles the search field above a list). iOS draws an inset grouped card (rounded, separators from the text on), Android a full width
// Material list with the header in the brand colour. The look follows <html data-platform>; the desktop gets the
// iOS look. Used by the project list, the inbox, 我的 and the settings pages.
//
//   <GroupedList :header="$t('已置顶')">
//     <ListRow v-for="p in pinned" :key="p.id" :to="linkOf(p)" :title="p.name" :subtitle="…" :inset="68">
//       <template #leading><ProjectIcon :project="p" :size="40" /></template>
//     </ListRow>
//   </GroupedList>
defineProps<{ header?: string; footer?: string }>();
</script>

<template>
  <section class="at-glist">
    <h2 v-if="header || $slots.header" class="at-glist-head"><slot name="header">{{ header }}</slot></h2>
    <div class="at-glist-body"><slot /></div>
    <p v-if="footer || $slots.footer" class="at-glist-foot"><slot name="footer">{{ footer }}</slot></p>
  </section>
</template>

<style>
/* The search field above a list (.at-search on a <label> around the input): iOS grey pill, Material search bar. */
.at-search { height: 36px; padding: 0 8px; border-radius: 10px; background: hsl(var(--accent)); }
[data-platform="android"] .at-search { height: 56px; padding: 0 16px; gap: 14px; border-radius: 28px; background: hsl(var(--raised)); }
.at-glist { margin: 0 0 22px; }
.at-glist-head { padding: 0 calc(32px + var(--safe-right)) 6px calc(32px + var(--safe-left)); font-size: 0.8125rem; line-height: 1.4; color: hsl(var(--muted-foreground)); text-transform: none; }
.at-glist-body { margin: 0 calc(16px + var(--safe-right)) 0 calc(16px + var(--safe-left)); overflow: hidden; border-radius: 12px; background: hsl(var(--panel)); }
.at-glist-foot { padding: 6px calc(32px + var(--safe-right)) 0 calc(32px + var(--safe-left)); font-size: 0.8125rem; line-height: 1.4; color: hsl(var(--muted-foreground)); }
/* iOS separators start at the text (--inset), not at the edge: above every row that follows another, whether the
   rows are direct children or wrapped (SwipeRow, a drag group). */
.at-glist-body .at-row + .at-row .at-row-body::before,
.at-glist-body .at-swipe + .at-swipe .at-row-body::before {
  content: "";
  position: absolute;
  top: 0;
  right: 0;
  left: var(--inset, 16px);
  border-top: 0.5px solid hsl(var(--border));
}
[data-platform="android"] .at-glist { margin-bottom: 8px; }
[data-platform="android"] .at-glist-head { padding: 12px calc(16px + var(--safe-right)) 8px calc(16px + var(--safe-left)); font-size: 0.875rem; font-weight: 500; color: hsl(var(--brand)); }
[data-platform="android"] .at-glist-body { margin: 0; border-radius: 0; background: transparent; overflow: visible; }
[data-platform="android"] .at-glist-body .at-row-body::before { display: none; }
[data-platform="android"] .at-glist-foot { padding-inline: calc(16px + var(--safe-left)) calc(16px + var(--safe-right)); }
</style>
