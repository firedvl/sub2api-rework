<template>
  <div class="flex items-center gap-3 text-sm text-gray-500 dark:text-gray-400" role="status">
    <template v-if="failed">
      {{ t("admin.settings.failedToLoad") }}
      <button type="button" class="btn btn-secondary btn-sm" @click="emit('retry')">
        {{ t("admin.settingsUi.retry") }}
      </button>
    </template>
    <template v-else>
      <span
        class="h-4 w-4 animate-spin rounded-full border-b-2 border-primary-600"
        aria-hidden="true"
      ></span>
      {{ t("common.loading") }}
    </template>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from "vue-i18n";

defineProps<{ failed: boolean }>();
const emit = defineEmits<{ retry: [] }>();

const { t } = useI18n();
</script>
