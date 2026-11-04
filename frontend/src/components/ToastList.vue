<script setup lang="ts">
import {toasts, dismissToast} from '../composables/feedback';
</script>

<template>
  <div class="toasts" role="status" aria-live="polite" aria-atomic="true">
    <div v-for="toast in toasts" :key="toast.id" class="toast">
      <span>{{ toast.message }}</span>
      <button type="button" aria-label="Fermer la notification" @click="dismissToast(toast.id)">×</button>
    </div>
  </div>
</template>
