<script setup lang="ts">
import Card from "@/components/app/Card.vue";
import { $t } from "@/i18n";
import { computed, ref } from "vue";
import { useAdminUsers, useMe } from "@/api/queries";
import CopyBlock from "@/components/common/CopyBlock.vue";
import InfoDialog from "@/components/common/InfoDialog.vue";
import Loading from "@/components/common/Loading.vue";
import { deletionRequests, USER_COLUMNS } from "./admin";
import UserRow from "./UserRow.vue";

const users = useAdminUsers();
const me = useMe();
const temp = ref<{ email: string; password: string } | null>(null);
const requests = computed(() => deletionRequests(users.data.value ?? []));
const onlyRequests = ref(false);
const rows = computed(() => (onlyRequests.value && requests.value.length ? requests.value : (users.data.value ?? [])));
const shown = computed({ get: () => Boolean(temp.value), set: (v: boolean) => !v && (temp.value = null) });
</script>

<template>
  <Card as="div" class="block overflow-x-auto p-0">
    <div v-if="requests.length" class="flex items-center gap-2 px-4 pt-3 text-[13px]" data-deletion-requests>
      <el-checkbox v-model="onlyRequests">{{ $t("只看申请删除的账号（{n}）", { n: requests.length }) }}</el-checkbox>
    </div>
    <table class="w-full min-w-[820px] border-collapse text-[13px]">
      <thead>
        <tr class="bg-background text-left text-muted-foreground">
          <th v-for="h in USER_COLUMNS" :key="h" class="px-4 py-3 font-medium">{{ h }}</th>
        </tr>
      </thead>
      <tbody>
        <UserRow v-for="u in rows" :key="u.id" :user="u" :self="u.id === me.data.value?.id" @temp="(password: string) => (temp = { email: u.email, password })" />
      </tbody>
    </table>
    <Loading v-if="users.isLoading.value" />
    <InfoDialog v-model:open="shown" :title="$t('临时密码')" :description="$t('把它交给 {email}，登录后必须修改。只显示这一次。', { email: temp?.email })">
      <CopyBlock v-if="temp" :text="temp.password" />
    </InfoDialog>
  </Card>
</template>
