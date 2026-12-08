<script setup lang="ts">
import SwitchServerButton from "@/components/app/shell/SwitchServerButton.vue";
import Logo from "@/components/common/Logo.vue";
import { $t } from "@/i18n";
import { privacyPolicyUrl } from "@/lib/clientShell";

defineProps<{ subtitle: string }>();
const privacyUrl = privacyPolicyUrl();
</script>

<template>
  <div class="flex h-full overflow-y-auto overflow-x-hidden overscroll-y-contain p-safe">
    <div class="m-auto flex w-full max-w-[412px] flex-col gap-7 px-4 py-8">
      <div class="text-center empty:hidden"><SwitchServerButton text /></div>
      <div class="flex flex-col items-center gap-3 text-center">
        <Logo class="size-10" />
        <h1 class="text-[26px] font-semibold tracking-tight">Agent Teams</h1>
        <p class="leading-[22px] text-muted-foreground">{{ subtitle }}</p>
      </div>
      <slot />
      <p class="text-center text-xs text-muted-foreground">
        <a :href="privacyUrl" target="_blank" rel="noopener noreferrer" class="hover:text-foreground hover:underline" data-privacy-link>{{ $t("隐私政策") }}</a>
      </p>
    </div>
  </div>
</template>
