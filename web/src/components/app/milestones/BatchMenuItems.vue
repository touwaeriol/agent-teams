<script setup lang="ts">
// The menu of several picked tasks (right click on one of them, the bar's ⋯): each action with how many it applies to.
// 解决 and 归档 always show, greyed when they apply to none; the others only when they apply. No 删除: that is one by one.
import { $t } from "@/i18n";
import { Archive, ArchiveRestore, CircleCheck, Link, ListChecks, Pin, PinOff, RotateCcw } from "lucide-vue-next";
import { computed } from "vue";
import { keyLabel } from "@/lib/shortcuts";
import type { BatchAction } from "@/components/app/threadBatch";
import { useTaskList } from "./useTaskList";

const list = useTaskList();
const n = computed(() => {
  const of = (action: BatchAction) => list.plan(action, list.picked.value).apply.length;
  return { complete: of("complete"), archive: of("archive"), unarchive: of("unarchive"), reopen: of("reopen"), pin: of("pin"), unpin: of("unpin") };
});
</script>

<template>
  <li role="presentation" class="px-3 pb-1 pt-1.5 text-xs text-muted-foreground" data-batch-title>{{ $t("{n} 个任务", { n: list.picked.value.length }) }}</li>
  <el-dropdown-item command="complete" :disabled="!n.complete"><CircleCheck /> {{ $t("标记为已解决") }} {{ n.complete }}<kbd class="at-kbd">{{ keyLabel("Ctrl+Alt+Enter") }}</kbd></el-dropdown-item>
  <el-dropdown-item command="archive" :disabled="!n.archive"><Archive /> {{ $t("归档") }} {{ n.archive }}<kbd class="at-kbd">E</kbd></el-dropdown-item>
  <el-dropdown-item v-if="n.reopen" command="reopen" divided><RotateCcw /> {{ $t("重新打开") }} {{ n.reopen }}</el-dropdown-item>
  <el-dropdown-item v-if="n.unarchive" command="unarchive" :divided="!n.reopen"><ArchiveRestore /> {{ $t("取消归档") }} {{ n.unarchive }}</el-dropdown-item>
  <el-dropdown-item v-if="n.pin" command="pin" divided><Pin /> {{ $t("置顶") }} {{ n.pin }}</el-dropdown-item>
  <el-dropdown-item v-if="n.unpin" command="unpin" :divided="!n.pin"><PinOff /> {{ $t("取消置顶") }} {{ n.unpin }}</el-dropdown-item>
  <el-dropdown-item command="copy" divided><Link /> {{ $t("复制链接") }}</el-dropdown-item>
  <el-dropdown-item command="all"><ListChecks /> {{ $t("全选当前筛选") }}<kbd class="at-kbd">{{ keyLabel("Ctrl+A") }}</kbd></el-dropdown-item>
</template>
