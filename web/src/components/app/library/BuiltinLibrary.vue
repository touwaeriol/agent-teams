<script setup lang="ts">
// Admin page: built-in skills (shipped with the platform or published by an admin).
import { $t } from "@/i18n";
import BuiltinSkills from "./BuiltinSkills.vue";
import LibrarySection from "./LibrarySection.vue";

const HELP = $t("所有用户都能在岗位上勾选内置技能。删除管理员发布的技能后，所有岗位都会去掉它。");
</script>

<template>
  <LibrarySection :title="$t('内置技能')" :label="$t('内置技能')" :help="HELP">
    <BuiltinSkills />
  </LibrarySection>
</template>
