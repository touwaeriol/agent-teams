<script setup lang="ts">
// A design or any file published with publish_file, shown full size, with a version switcher,
// comments, "新窗口打开" and "通过，按这个做" (tells the lead to go ahead). It fills the shell's scroller so the header
// stays put (#87): below lg the body under it scrolls as one; from lg up the content and the comment list scroll apart.
import { $t } from "@/i18n";
import { ArrowLeft, ExternalLink } from "lucide-vue-next";
import { computed, ref, watch } from "vue";
import { conversations } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useDeliverableFiles } from "@/api/queries";
import type { DeliverableView, ThreadView } from "@/api/views";
import BackLink from "@/components/common/BackLink.vue";
import NavButton from "@/components/shell/NavButton.vue";
import { isHosted } from "@/lib/artifacts";
import { ctxDeliverable } from "@/lib/contextAttrs";
import { deliverableKind } from "@/lib/present";
import { safeHref } from "@/lib/safeurl";
import Comments from "./Comments.vue";
import HostedContent from "./HostedContent.vue";
import { personName } from "@/lib/people";
import LinkFrame from "./LinkFrame.vue";
import VersionPicker from "./VersionPicker.vue";
import { approvalText, viewerSubtitle } from "./viewer";

const props = defineProps<{ pid: string; item: DeliverableView; thread?: ThreadView }>();
const hosted = computed(() => isHosted(props.item));
const version = ref(0);
watch(() => [props.item.id, props.item.detail.version], () => (version.value = 0));
const files = useDeliverableFiles(() => props.item, version, hosted);
const by = computed(() => String(props.item.detail.author ?? props.item.published_by ?? ""));
const author = computed(() => by.value && personName(by.value));
const shown = computed<number | undefined>(() => files.data.value?.version ?? (props.item.detail.version as number | undefined));
const label = computed(() => deliverableKind(props.item.kind).label);
const approve = useAction(() => conversations.send(props.thread?.id ?? "", approvalText(label.value, props.item.title, shown.value)), {
  invalidate: () => [keys.messages(props.thread?.id ?? "")],
  success: $t("已告诉组长按这个做"),
});
const sub = computed(() => viewerSubtitle(props.thread, author.value, props.item.updated_at));
const external = computed(() => (hosted.value ? files.data.value?.entry_url : safeHref(props.item.url)));
</script>

<template>
  <div class="flex min-h-0 flex-1 flex-col overflow-hidden bg-[#ECEAE5] dark:bg-background">
    <header class="flex min-h-[52px] shrink-0 flex-wrap items-center gap-x-2.5 gap-y-2.5 border-b bg-panel px-4 py-2 sm:gap-x-4">
      <NavButton />
      <BackLink :fallback="`/projects/${pid}/deliverables`" :aria-label="$t('返回')" class="flex size-9 items-center justify-center rounded-lg hover:bg-raised">
        <ArrowLeft class="size-[18px]" :stroke-width="1.8" />
      </BackLink>
      <span v-bind="ctxDeliverable(pid, item.id)" class="flex min-w-0 flex-[1_1_180px] flex-col">
        <span class="truncate font-semibold">{{ item.title }} · {{ label }}</span>
        <span class="truncate text-xs text-muted-foreground">{{ sub }}</span>
      </span>
      <span class="flex min-w-0 flex-wrap items-center gap-1.5">
        <VersionPicker v-if="hosted && files.data.value" :files="files.data.value" :thread-no="item.thread_no" @pick="(v) => (version = v)" />
        <el-button tag="a" size="small" :href="external" target="_blank" rel="noreferrer noopener" class="!ml-0">{{ $t("新窗口打开") }} <ExternalLink /></el-button>
        <el-button type="primary" size="small" class="!ml-0" :disabled="!thread || approve.isPending.value" @click="approve.mutate()">{{ $t("通过，按这个做") }}</el-button>
      </span>
    </header>
    <div data-viewer-body class="flex min-h-0 flex-1 flex-col overflow-y-auto overflow-x-hidden overscroll-y-contain lg:flex-row lg:overflow-hidden">
      <section :aria-label="$t('内容')" class="flex min-w-0 shrink-0 p-4 sm:px-12 sm:py-10 lg:min-h-0 lg:flex-1 lg:overflow-auto lg:overscroll-contain">
        <HostedContent v-if="hosted" :title="item.title" :files="files.data.value" :loading="files.isLoading.value" :failed="files.isError.value" />
        <LinkFrame v-else :item="item" />
      </section>
      <Comments :item="item" :thread="thread" :author="author" :version="shown" />
    </div>
  </div>
</template>
