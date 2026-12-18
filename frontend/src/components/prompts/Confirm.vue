<template>
  <div class="card floating">
    <div class="card-title" v-if="promptProps.title">
      <h2>{{ promptProps.title }}</h2>
    </div>
    <div class="card-content">
      <p>{{ promptProps.message }}</p>
    </div>
    <div class="card-action">
      <button
        @click="closeHovers"
        class="button button--flat button--grey"
        :aria-label="$t('buttons.cancel')"
        :title="$t('buttons.cancel')"
        tabindex="2"
      >
        {{ $t("buttons.cancel") }}
      </button>
      <button
        id="focus-prompt"
        @click="submit"
        class="button button--flat"
        :class="{ 'button--red': promptProps.danger }"
        :aria-label="promptProps.confirmText || $t('buttons.ok')"
        :title="promptProps.confirmText || $t('buttons.ok')"
        tabindex="1"
      >
        {{ promptProps.confirmText || $t("buttons.ok") }}
      </button>
    </div>
  </div>
</template>

<script>
import { mapActions, mapState } from "pinia";
import { useLayoutStore } from "@/stores/layout";

export default {
  name: "confirm",
  computed: {
    ...mapState(useLayoutStore, ["currentPrompt"]),
    promptProps() {
      return this.currentPrompt?.props || {};
    },
  },
  methods: {
    ...mapActions(useLayoutStore, ["closeHovers"]),
    submit: function () {
      this.currentPrompt?.confirm?.();
    },
  },
};
</script>
