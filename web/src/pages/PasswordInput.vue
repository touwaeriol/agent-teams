<script setup lang="ts">
// The auth pages' password box with a show / hide toggle.
import { $t } from "@/i18n";
import { Eye, EyeOff } from "lucide-vue-next";
import { ref } from "vue";
import { cn } from "@/lib/utils";
import { AUTH_INPUT } from "./auth";

defineOptions({ inheritAttrs: false });
const model = defineModel<string>({ required: true });
const visible = ref(false);
</script>

<template>
  <div class="relative">
    <input v-bind="$attrs" v-model="model" :type="visible ? 'text' : 'password'" :class="cn(AUTH_INPUT, 'w-full pr-10')" />
    <button
      type="button"
      :aria-label="visible ? $t('隐藏密码') : $t('显示密码')"
      :aria-pressed="visible"
      class="absolute inset-y-0 right-0 flex w-10 items-center justify-center text-muted-foreground hover:text-foreground [&_svg]:size-[18px]"
      @click="visible = !visible"
    >
      <EyeOff v-if="visible" />
      <Eye v-else />
    </button>
  </div>
</template>
