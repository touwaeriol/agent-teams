<script setup lang="ts">
// 项目设置 → 浏览器: which one new tasks use, the sites signed in to in the project's browser, and a link to a browser of the
// user's own (written, tested, never shown again).
import { computed, ref } from "vue";
import { browsers } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys, useProjectBrowser } from "@/api/queries";
import type { ProjectBrowser, ProjectView } from "@/api/views";
import ConfirmAction from "@/components/common/ConfirmAction.vue";
import Loading from "@/components/common/Loading.vue";
import RadioCards from "@/components/common/RadioCards.vue";
import Spinner from "@/components/common/Spinner.vue";
import { $t } from "@/i18n";
import { timeAgo } from "@/lib/utils";
import Heading from "@/pages/projectSettings/Heading.vue";
import Row from "@/pages/projectSettings/Row.vue";

const props = defineProps<{ project: ProjectView }>();
const pid = () => props.project.id;
const { data } = useProjectBrowser(pid);
const sites = computed(() => data.value?.sites ?? []);
const saved = computed(() => data.value?.external_saved ?? false);
const invalidate = () => [keys.projectBrowser(pid())];

const KINDS = [
  { value: "project", label: $t("项目浏览器"), hint: $t("所有任务共用，登录一次都能用") },
  { value: "task", label: $t("独立浏览器"), hint: $t("每个任务一个，任务结束就清空") },
] as const;
const pick = useAction((kind: ProjectBrowser["default"]) => browsers.saveSettings(pid(), { default: kind }), { invalidate });
/** What was just clicked shows until the settings come back with it. */
const kind = computed(() => (pick.isPending.value ? pick.variables.value : data.value?.default));

const link = ref("");
const editing = ref(false);
const valid = computed(() => /^(wss?|https?):\/\/\S+$/i.test(link.value.trim()));
const test = useAction(() => browsers.test(pid(), link.value.trim()));
const result = computed(() => {
  const r = test.data.value;
  return r && { ok: r.ok, text: r.ok ? [$t("连上了"), r.browser].filter(Boolean).join(" · ") : r.error || $t("连不上") };
});
function edit(on: boolean) {
  link.value = "";
  test.reset();
  editing.value = on;
}
const save = useAction(() => browsers.saveSettings(pid(), { external_url: link.value.trim() }), {
  invalidate,
  success: $t("已保存，新开的浏览器用它"),
  onSuccess: () => edit(false),
});
const removing = ref(false);
const remove = useAction(() => browsers.saveSettings(pid(), { external_url: "" }), { invalidate, success: $t("已移除，改用平台的浏览器") });

const leaving = ref("");
const asking = ref(false);
const leavingAll = ref(false);
function ask(site: string) {
  leaving.value = site;
  asking.value = true;
}
const forget = useAction((site: string) => browsers.forgetSite(pid(), site), { invalidate });
const forgetAll = useAction(() => browsers.forgetSites(pid()), { invalidate });
const BUTTON = "inline-flex h-8 shrink-0 items-center gap-1.5 rounded-lg border border-input bg-panel px-3 text-[13px] hover:bg-raised disabled:opacity-40";
</script>

<template>
  <Loading v-if="!data" class="py-6" />
  <div v-else class="flex flex-col gap-6" data-browser-section>
    <div>
      <Heading>{{ $t("浏览器") }}</Heading>
      <p class="pb-2 text-[13px] text-muted-foreground">{{ $t("新任务默认用") }}</p>
      <RadioCards :options="KINDS" :value="kind" :label="$t('新任务默认用哪种浏览器')" class="sm:grid-cols-2" @change="pick.mutate" />
    </div>

    <div data-signed-in>
      <Heading>
        {{ $t("已登录的网站") }}
        <template v-if="sites.length" #action><button type="button" class="text-[13px] text-muted-foreground hover:text-destructive" data-forget-all @click="leavingAll = true">{{ $t("全部清除") }}</button></template>
      </Heading>
      <div v-if="sites.length" class="divide-y rounded-xl border">
        <div v-for="s in sites" :key="s.site" class="flex min-h-12 items-center gap-3 px-3.5" :data-site="s.site">
          <span class="min-w-0 flex-1 truncate text-sm">{{ s.site }}</span>
          <span class="shrink-0 text-xs text-muted-foreground">{{ $t("{when}登录", { when: timeAgo(s.signed_in_at) }) }}</span>
          <button type="button" class="tap-area shrink-0 text-[13px] text-muted-foreground hover:text-destructive" :aria-label="$t('清除 {site} 的登录', { site: s.site })" @click="ask(s.site)">{{ $t("清除") }}</button>
        </div>
      </div>
      <p v-else class="rounded-xl border border-dashed px-4 py-5 text-center text-[13px] text-muted-foreground">{{ $t("还没有登录过网站") }}</p>
      <p class="pt-2 text-xs leading-5 text-muted-foreground">{{ $t("用项目浏览器的员工都能操作这些账号，建议用专门的账号。") }}</p>
    </div>

    <div>
      <Row :title="$t('外部浏览器链接')" :desc="saved ? $t('正在使用 · {when}保存', { when: data.external_saved_at ? timeAgo(data.external_saved_at) : '' }) : $t('没有填写，用平台的浏览器')">
        <template v-if="!editing">
          <button type="button" :class="BUTTON" data-external-edit @click="edit(true)">{{ saved ? $t("更换") : $t("填写") }}</button>
          <button v-if="saved" type="button" :class="BUTTON" data-external-remove @click="removing = true">{{ $t("移除") }}</button>
        </template>
      </Row>
      <form v-if="editing" class="flex flex-col gap-2 rounded-xl border px-4 py-3.5" @submit.prevent="valid && save.mutate()">
        <el-input v-model="link" type="password" autocomplete="new-password" placeholder="wss://…" :aria-label="$t('外部浏览器链接')" data-external-input @input="test.reset()" />
        <p class="text-xs leading-5 text-muted-foreground">{{ $t("填 CDP 链接。加密保存，之后不再显示。") }}</p>
        <div class="flex flex-wrap items-center gap-2 pt-0.5">
          <button type="button" :class="BUTTON" :disabled="!valid || test.isPending.value" data-external-test @click="test.mutate()"><Spinner v-if="test.isPending.value" class="size-3.5" decorative />{{ $t("测试") }}</button>
          <span v-if="result" :class="['min-w-0 text-xs', result.ok ? 'text-ok' : 'text-destructive']" role="status" data-external-result>{{ result.text }}</span>
          <span class="ml-auto flex gap-2">
            <button type="button" :class="BUTTON" @click="edit(false)">{{ $t("取消") }}</button>
            <button type="submit" class="h-8 rounded-lg bg-primary px-3.5 text-[13px] text-primary-foreground disabled:opacity-40" :disabled="!valid || save.isPending.value" data-external-save>{{ $t("保存") }}</button>
          </span>
        </div>
      </form>
    </div>
    <ConfirmAction v-model:open="removing" :title="$t('移除外部浏览器链接？')" :description="$t('会改用平台的浏览器。')" :confirm-label="$t('移除')" @confirm="remove.mutate()" />
    <ConfirmAction v-model:open="asking" :title="$t('清除 {site} 的登录？', { site: leaving })" :description="$t('员工再用到时，会请你重新登录。')" :confirm-label="$t('清除')" @confirm="forget.mutate(leaving)" />
    <ConfirmAction v-model:open="leavingAll" :title="$t('清除全部登录？')" :description="$t('{n} 个网站都要重新登录。', { n: sites.length })" :confirm-label="$t('全部清除')" @confirm="forgetAll.mutate()" />
  </div>
</template>
