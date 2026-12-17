<script setup lang="ts">
import {onMounted} from 'vue';
import {navigation, views} from '../composables/navigation';

onMounted(() => {
  navigation.reveal();
  document.fonts.ready.then(navigation.reveal);
});
</script>

<template>
  <nav class="tabs" role="tablist" aria-label="Navigation principale"
    :aria-orientation="navigation.vertical.value ? 'vertical' : 'horizontal'" @keydown="navigation.keydown">
    <button v-for="(view, name) in views" :key="name" role="tab" type="button"
      :id="'tab-' + name" :aria-controls="'panel-' + name" :data-tab="name" :data-icon="view.icon"
      :aria-selected="navigation.active.value === name" :tabindex="navigation.active.value === name ? 0 : -1"
      @click="navigation.select(name)">{{ view.label }}</button>
  </nav>
</template>
