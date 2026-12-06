<script setup lang="ts">
// A public Markdown document (/node-docker.md) rendered for browsers; curl and AI fetchers get the Markdown from the
// server itself, and this page reads it from the same address with ?raw=1.
import { $t } from "@/i18n";
import { Bot, FileText } from "lucide-vue-next";
import { computed, nextTick, onBeforeUnmount, watch } from "vue";
import { useRoute } from "vue-router";
import CodeBlock from "@/components/CodeBlock.vue";
import EmptyState from "@/components/common/EmptyState.vue";
import Loading from "@/components/common/Loading.vue";
import Markdown from "@/components/Markdown.vue";
import { markdownTree } from "@/lib/markdown";
import { useCopy } from "@/lib/copy";
import { anchorHeadings, decorateDoc, rawPath } from "@/lib/publicDoc";
import { apiUrl } from "@/lib/runtimeOrigin";
import { useText } from "@/pages/design/viewer";

const route = useRoute();
const raw = computed(() => apiUrl(rawPath(route.path)));
const { text, error } = useText(raw);
const { copy } = useCopy();

const components = { pre: CodeBlock };
// The outline is a sidebar on wide screens and folded above the text on narrow ones.
const wide = window.matchMedia?.("(min-width: 1024px)").matches ?? true;
// Title and outline; the rendered copy gets the same ids from decorateDoc.
const doc = computed(() => (text.value === undefined ? undefined : anchorHeadings(markdownTree(text.value))));

const savedTitle = document.title;
onBeforeUnmount(() => (document.title = savedTitle));
watch(doc, async (d) => {
  if (!d) return;
  if (d.title) document.title = d.title;
  await nextTick();
  // The browser jumped to the #anchor before the text arrived.
  if (route.hash) document.getElementById(decodeURIComponent(route.hash.slice(1)))?.scrollIntoView();
});
</script>

<template>
  <div class="h-full overflow-y-auto overflow-x-hidden overscroll-y-contain bg-background px-4 py-6 sm:px-6 sm:py-10">
    <EmptyState v-if="error" class="mx-auto max-w-[820px]" :title="$t('文档加载失败')" :description="$t('刷新页面重试。')" />
    <Loading v-else-if="!doc" class="h-full" />
    <div v-else class="mx-auto flex max-w-[1100px] flex-col gap-6 lg:flex-row-reverse lg:items-start">
      <nav v-if="doc.outline.length" :aria-label="$t('目录')" class="text-[13px] lg:sticky lg:top-6 lg:w-56 lg:shrink-0">
        <details class="group rounded-lg border bg-panel p-3 lg:border-0 lg:bg-transparent lg:p-0" :open="wide">
          <summary class="cursor-pointer font-medium text-muted-foreground lg:pointer-events-none lg:list-none">{{ $t("目录") }}</summary>
          <ol class="mt-2 flex flex-col gap-1">
            <li v-for="item in doc.outline" :key="item.id" :class="item.depth === 3 ? 'pl-3' : ''">
              <a :href="`#${item.id}`" class="block truncate text-muted-foreground hover:text-brand">{{ item.text }}</a>
            </li>
          </ol>
        </details>
      </nav>
      <article class="min-w-0 flex-1 rounded-md bg-panel px-5 py-7 shadow-[0_1px_3px_rgba(0,0,0,0.12)] sm:px-10 sm:py-8 lg:max-w-[820px]">
        <div class="mb-6 flex flex-wrap justify-end gap-2 text-[13px]">
          <a :href="raw" class="inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-muted-foreground hover:text-foreground">
            <FileText class="size-3.5" />{{ $t("查看原文") }}
          </a>
          <button type="button" class="inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-muted-foreground hover:text-foreground" @click="copy(text ?? '')">
            <Bot class="size-3.5" />{{ $t("复制原文给 AI") }}
          </button>
        </div>
        <Markdown class="public-doc" :source="text ?? ''" :decorate="decorateDoc" :components="components" />
      </article>
    </div>
  </div>
</template>

<style>
/* Headings: room under a sticky top when jumped to, and a "#" link on hover. */
.public-doc :is(h1, h2, h3, h4, h5, h6) { scroll-margin-top: 1.5rem; }
.public-doc .doc-anchor { margin-left: 0.4em; color: hsl(var(--muted-foreground)); text-decoration: none; opacity: 0; }
.public-doc :is(h1, h2, h3, h4, h5, h6):hover .doc-anchor,
.public-doc .doc-anchor:focus-visible { opacity: 1; }
.public-doc pre { padding-right: 3rem; }

/* Code colours (highlight.js classes), light and dark. */
.public-doc .hljs-comment, .public-doc .hljs-quote { color: #8a8780; font-style: italic; }
.public-doc .hljs-keyword, .public-doc .hljs-built_in, .public-doc .hljs-selector-tag { color: #a3401b; }
.public-doc .hljs-string, .public-doc .hljs-regexp { color: #2f7a3c; }
.public-doc .hljs-number, .public-doc .hljs-literal { color: #8a4bb0; }
.public-doc .hljs-attr, .public-doc .hljs-attribute, .public-doc .hljs-section, .public-doc .hljs-title { color: #1d5fa8; }
.public-doc .hljs-variable, .public-doc .hljs-template-variable, .public-doc .hljs-subst { color: #9a6700; }
.public-doc .hljs-meta, .public-doc .hljs-punctuation, .public-doc .hljs-bullet { color: #6b6862; }
.dark .public-doc .hljs-comment, .dark .public-doc .hljs-quote { color: #7f8496; }
.dark .public-doc .hljs-keyword, .dark .public-doc .hljs-built_in, .dark .public-doc .hljs-selector-tag { color: #f2a272; }
.dark .public-doc .hljs-string, .dark .public-doc .hljs-regexp { color: #8fd19e; }
.dark .public-doc .hljs-number, .dark .public-doc .hljs-literal { color: #d2a8ff; }
.dark .public-doc .hljs-attr, .dark .public-doc .hljs-attribute, .dark .public-doc .hljs-section, .dark .public-doc .hljs-title { color: #79b8ff; }
.dark .public-doc .hljs-variable, .dark .public-doc .hljs-template-variable, .dark .public-doc .hljs-subst { color: #e3b341; }
.dark .public-doc .hljs-meta, .dark .public-doc .hljs-punctuation, .dark .public-doc .hljs-bullet { color: #a3a7b7; }
</style>
