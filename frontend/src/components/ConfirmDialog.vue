<script setup>
import {nextTick, ref, watch} from 'vue';
import {confirmation, finishConfirmation} from '../composables/feedback.js';

const dialog = ref(null);
watch(confirmation, async (current, previous) => {
  await nextTick();
  if (current && !dialog.value.open) dialog.value.showModal();
  if (!current) {
    dialog.value.close();
    if (previous?.trigger?.isConnected) previous.trigger.focus({preventScroll: true});
  }
});
</script>

<template>
  <dialog ref="dialog" id="action-confirm-dialog" aria-labelledby="action-confirm-title" aria-describedby="action-confirm-message"
    @cancel.prevent="finishConfirmation(false)" @close="finishConfirmation(false)">
    <form @submit.prevent="finishConfirmation(true)">
      <h2 id="action-confirm-title">Confirmer cette action</h2>
      <p id="action-confirm-message">{{ confirmation?.message }}</p>
      <div class="update-actions">
        <button id="action-confirm-cancel" type="button" class="secondary" autofocus @click="finishConfirmation(false)">Annuler</button>
        <button id="action-confirm-submit" type="submit" class="danger">Confirmer</button>
      </div>
    </form>
  </dialog>
</template>
