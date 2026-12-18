<template>
  <errors v-if="error" :errorCode="error.status" />
  <div class="row" v-else-if="!layoutStore.loading">
    <div class="column">
      <div class="card">
        <div class="card-title">
          <h2>{{ t("trash.title") }}</h2>
        </div>

        <div class="card-content full">
          <div class="trash-toolbar">
            <button
              class="button button--flat"
              :disabled="selected.length === 0 || !canRestore"
              @click="restoreItems(selected)"
              :title="t('trash.restoreSelected')"
            >
              <i class="material-icons">restore</i>
              {{ t("trash.restoreSelected") }}
            </button>
            <button
              class="button button--flat button--red"
              :disabled="selected.length === 0"
              @click="confirmPurgeSelected"
              :title="t('trash.purgeSelected')"
            >
              <i class="material-icons">delete_forever</i>
              {{ t("trash.purgeSelected") }}
            </button>
            <button
              class="button button--flat button--red"
              :disabled="items.length === 0"
              @click="confirmEmpty"
              :title="t('trash.empty')"
            >
              <i class="material-icons">delete_sweep</i>
              {{ t("trash.empty") }}
            </button>
            <button
              class="button button--flat"
              @click="fetchItems"
              :title="t('trash.refresh')"
              :aria-label="t('trash.refresh')"
            >
              <i class="material-icons">refresh</i>
            </button>
            <label v-if="authStore.user?.perm.admin" class="trash-all-users">
              <input type="checkbox" v-model="allUsers" @change="fetchItems" />
              {{ t("trash.showAllUsers") }}
            </label>
          </div>

          <p class="small" v-if="retentionDays > 0">
            {{ t("trash.retentionHint", { days: retentionDays }) }}
          </p>

          <table v-if="items.length > 0">
            <tr>
              <th class="trash-check">
                <input
                  type="checkbox"
                  :checked="allSelected"
                  @change="toggleSelectAll"
                  :aria-label="t('trash.selectAll')"
                />
              </th>
              <th>{{ t("trash.name") }}</th>
              <th>{{ t("trash.originalPath") }}</th>
              <th v-if="authStore.user?.perm.admin && allUsers">
                {{ t("trash.owner") }}
              </th>
              <th>{{ t("trash.size") }}</th>
              <th>{{ t("trash.deletedAt") }}</th>
              <th>{{ t("trash.expiresAt") }}</th>
              <th></th>
            </tr>

            <tr v-for="item in items" :key="item.id">
              <td class="trash-check">
                <input type="checkbox" :value="item.id" v-model="selected" />
              </td>
              <td>
                <i class="material-icons">{{
                  item.isDir ? "folder" : "insert_drive_file"
                }}</i>
                {{ item.name }}
              </td>
              <td>{{ item.originalPath }}</td>
              <td v-if="authStore.user?.perm.admin && allUsers">
                {{ item.username }}
              </td>
              <td>{{ humanSize(item.size) }}</td>
              <td :title="formatDate(item.deletedAt)">
                {{ fromNow(item.deletedAt) }}
              </td>
              <td :title="expiryTitle(item.expiresAt)">
                {{ expiry(item.expiresAt) }}
              </td>
              <td class="trash-actions">
                <button
                  class="action"
                  :disabled="!canRestore"
                  @click="restoreItems([item.id])"
                  :aria-label="t('trash.restore')"
                  :title="t('trash.restore')"
                >
                  <i class="material-icons">restore</i>
                </button>
                <button
                  class="action"
                  @click="confirmPurgeOne(item)"
                  :aria-label="t('trash.purge')"
                  :title="t('trash.purge')"
                >
                  <i class="material-icons">delete_forever</i>
                </button>
              </td>
            </tr>
          </table>

          <h2 class="message" v-else>
            <i class="material-icons">delete_outline</i>
            <span>{{ t("trash.emptyTrash") }}</span>
          </h2>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { trash as api } from "@/api";
import type { TrashItem, TrashResult } from "@/api/trash";
import { StatusError } from "@/api/utils";
import { useAuthStore } from "@/stores/auth";
import { useLayoutStore } from "@/stores/layout";
import Errors from "@/views/Errors.vue";
import dayjs from "dayjs";
import relativeTime from "dayjs/plugin/relativeTime";
import prettyBytes from "pretty-bytes";
import { computed, inject, onMounted, ref } from "vue";
import { useI18n } from "vue-i18n";

dayjs.extend(relativeTime);

const $showError = inject<IToastError>("$showError")!;
const $showSuccess = inject<IToastSuccess>("$showSuccess")!;
const { t } = useI18n();

const layoutStore = useLayoutStore();
const authStore = useAuthStore();

const error = ref<StatusError | null>(null);
const items = ref<TrashItem[]>([]);
const selected = ref<string[]>([]);
const allUsers = ref(false);
const retentionDays = ref(0);

const allSelected = computed(
  () => items.value.length > 0 && selected.value.length === items.value.length
);

const canRestore = computed(() =>
  Boolean(authStore.user?.perm.create || authStore.user?.perm.admin)
);

const fetchItems = async () => {
  layoutStore.loading = true;
  try {
    const res = await api.list(allUsers.value);
    items.value = res.items;
    retentionDays.value = res.retentionDays;
    const ids = new Set(res.items.map((item) => item.id));
    selected.value = selected.value.filter((id) => ids.has(id));
  } catch (err) {
    if (err instanceof Error) {
      error.value = err as StatusError;
    }
  } finally {
    layoutStore.loading = false;
  }
};

const toggleSelectAll = () => {
  selected.value = allSelected.value ? [] : items.value.map((item) => item.id);
};

const reportRestore = (results: TrashResult[]) => {
  const restored = results.filter((r) => r.status === "restored").length;
  const skipped = results.filter((r) => r.status === "skipped").length;
  const failed = results.filter(
    (r) => !["restored", "skipped"].includes(r.status)
  ).length;

  if (restored > 0) $showSuccess(t("trash.restoredCount", { count: restored }));
  if (skipped > 0) $showSuccess(t("trash.skippedCount", { count: skipped }));
  if (failed > 0) {
    $showError(new Error(t("trash.failedCount", { count: failed })));
  }
};

const restoreItems = async (ids: string[]) => {
  if (ids.length === 0) return;
  try {
    const { results } = await api.restore(ids, "rename");
    reportRestore(results);
    selected.value = [];
    await fetchItems();
  } catch (err) {
    if (err instanceof Error) $showError(err);
  }
};

const confirmPurge = (ids: string[], message: string) => {
  if (ids.length === 0) return;
  layoutStore.showHover({
    prompt: "confirm",
    props: {
      title: t("trash.confirmTitle"),
      message,
      confirmText: t("trash.purge"),
      danger: true,
    },
    confirm: async () => {
      layoutStore.closeHovers();
      try {
        const { results } = await api.purge(ids);
        const purged = results.filter((r) => r.status === "purged").length;
        if (purged > 0) {
          $showSuccess(t("trash.purgedCount", { count: purged }));
        }
        selected.value = [];
        await fetchItems();
      } catch (err) {
        if (err instanceof Error) $showError(err);
      }
    },
  });
};

const confirmPurgeOne = (item: TrashItem) => {
  confirmPurge([item.id], t("trash.confirmPurgeOne", { name: item.name }));
};

const confirmPurgeSelected = () => {
  confirmPurge(
    selected.value,
    t("trash.confirmPurgeSelected", { count: selected.value.length })
  );
};

const confirmEmpty = () => {
  if (items.value.length === 0) return;
  layoutStore.showHover({
    prompt: "confirm",
    props: {
      title: t("trash.confirmEmptyTitle"),
      message: allUsers.value
        ? t("trash.confirmEmptyAll")
        : t("trash.confirmEmpty"),
      confirmText: t("trash.empty"),
      danger: true,
    },
    confirm: async () => {
      layoutStore.closeHovers();
      try {
        await api.empty(allUsers.value);
        $showSuccess(t("trash.emptied"));
        selected.value = [];
        await fetchItems();
      } catch (err) {
        if (err instanceof Error) $showError(err);
      }
    },
  });
};

const humanSize = (size: number) => prettyBytes(size, { binary: true });
const formatDate = (date: string | number) =>
  dayjs(date).format("YYYY-MM-DD HH:mm");
const fromNow = (date: string) => dayjs(date).fromNow();
const expiry = (expiresAt: number) => {
  if (!expiresAt) return t("trash.neverExpires");
  return dayjs.unix(expiresAt).format("YYYY-MM-DD HH:mm");
};
const expiryTitle = (expiresAt: number) => {
  if (!expiresAt) return t("trash.neverExpires");
  return dayjs.unix(expiresAt).fromNow();
};

onMounted(fetchItems);
</script>

<style scoped>
.trash-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.5em;
  margin-bottom: 1em;
}

.trash-toolbar button {
  display: inline-flex;
  align-items: center;
  gap: 0.25em;
}

.trash-all-users {
  display: inline-flex;
  align-items: center;
  gap: 0.25em;
  margin-left: auto;
}

.trash-check {
  width: 2em;
}

.trash-actions {
  white-space: nowrap;
}
</style>
