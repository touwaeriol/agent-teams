<script setup lang="ts">
// 添加 / 编辑 MCP 服务器: the .mcp.json shape pasted or imported from a file (several servers at
// once when adding), plus an icon, a description and whether it only reads. Saved values come
// back as ••••••; leaving them keeps the stored ones.
import { $t } from "@/i18n";
import { computed, ref, watch } from "vue";
import { mcpServers as mcpActions } from "@/api/actions";
import { useAction } from "@/api/mutations";
import { keys } from "@/api/queries";
import type { McpDraft, McpServerView } from "@/api/views";
import Field from "@/components/common/Field.vue";
import FormDialog from "@/components/common/FormDialog.vue";
import IconPicker from "./IconPicker.vue";
import ItemIcon from "./ItemIcon.vue";
import { MCP_EXAMPLE, mcpJsonOf, parseMcpJson } from "./caps";

const props = defineProps<{ server: McpServerView | null }>();
const open = defineModel<boolean>("open", { required: true });
const json = ref("");
const description = ref("");
const icon = ref("");
const readOnly = ref(true);
const file = ref<HTMLInputElement | null>(null);

watch(open, (v) => {
  if (!v) return;
  const s = props.server;
  json.value = s ? mcpJsonOf(s) : "";
  description.value = s?.description ?? "";
  icon.value = s?.icon ?? "";
  readOnly.value = s?.read_only ?? true;
});

const parsed = computed<{ drafts: McpDraft[]; error: string }>(() => {
  if (!json.value.trim()) return { drafts: [], error: "" };
  try {
    return { drafts: parseMcpJson(json.value, { description: description.value.trim(), icon: icon.value, read_only: readOnly.value }), error: "" };
  } catch (e) {
    return { drafts: [], error: (e as Error).message };
  }
});
const tooMany = computed(() => !!props.server && parsed.value.drafts.length > 1);
const status = computed(() => {
  if (parsed.value.error) return parsed.value.error;
  if (tooMany.value) return $t("编辑时只能写一个服务器");
  const d = parsed.value.drafts;
  return d.length ? $t("识别到 {n} 个服务器：{names}", { n: d.length, names: d.map((x) => `${x.name}（${x.transport}）`).join("、") }) : "";
});

const save = useAction(
  async (drafts: McpDraft[]) => {
    if (props.server) return void (await mcpActions.update(props.server.id, drafts[0]!));
    for (const d of drafts) await mcpActions.create(d);
  },
  { invalidate: [keys.mcpServers], success: $t("已保存"), onSuccess: () => (open.value = false) },
);

async function imported(e: Event) {
  const el = e.target as HTMLInputElement;
  const f = el.files?.[0];
  el.value = "";
  if (f) json.value = await f.text();
}
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="server ? $t('编辑 MCP 服务器') : $t('添加 MCP 服务器')"
    :submit-label="$t('保存')"
    width="44rem"
    class="max-w-2xl"
    :busy="save.isPending.value"
    :disabled="!parsed.drafts.length || tooMany"
    @submit="save.mutate(parsed.drafts)"
  >
    <div class="flex items-end gap-4">
      <div class="flex flex-col items-center gap-1.5">
        <ItemIcon :name="parsed.drafts[0]?.name || server?.name || 'M'" :icon="icon" :size="48" />
        <IconPicker :has-icon="!!icon" @pick="(i: string) => (icon = i)" />
      </div>
      <Field v-slot="{ id }" :label="$t('说明')" class="flex-1">
        <el-input :id="id" v-model="description" maxlength="500" :placeholder="$t('列表里显示，也告诉员工这个服务器是干什么的')" />
      </Field>
    </div>
    <div class="flex flex-col gap-1.5">
      <div class="flex items-baseline justify-between text-[13px]">
        <span>{{ $t("配置（JSON）") }}</span>
        <span class="flex gap-3 text-xs">
          <button type="button" class="text-brand hover:underline" @click="file?.click()">{{ $t("从文件导入") }}</button>
          <button type="button" class="text-brand hover:underline" @click="json = MCP_EXAMPLE">{{ $t("填入示例") }}</button>
        </span>
      </div>
      <input ref="file" type="file" accept=".json,application/json" hidden @change="imported" />
      <el-input v-model="json" type="textarea" :rows="12" spellcheck="false" class="font-mono [&_textarea]:!font-mono [&_textarea]:!text-[12.5px]" :placeholder="MCP_EXAMPLE" :aria-label="$t('配置（JSON）')" />
      <span v-if="status" :class="['text-xs', parsed.error || tooMany ? 'text-destructive' : 'text-emerald-700 dark:text-emerald-300']">{{ status }}</span>
      <span class="text-xs leading-5 text-muted-foreground">{{
        $t("和 Claude Code 的 .mcp.json 一样的写法：command 在节点上运行，url 连 HTTP。env 和 headers 的值一律加密保存，保存后显示成 ••••••，原样留着就不变。")
      }}</span>
    </div>
    <div class="flex flex-col gap-2 text-[13px]">
      <span>{{ $t("谁能用") }}</span>
      <el-radio-group v-model="readOnly">
        <el-radio :value="true">{{ $t("只读：组长和成员都带上") }}</el-radio>
        <el-radio :value="false">{{ $t("可写：只给成员") }}</el-radio>
      </el-radio-group>
    </div>
  </FormDialog>
</template>
