<script setup lang="ts">
import {onMounted, onUnmounted, ref, useTemplateRef, watch} from 'vue';
import {session, openPassword, logout} from '../composables/session';
import AppNavigation from './AppNavigation.vue';

const account = useTemplateRef<HTMLDivElement>('account');
const trigger = useTemplateRef<HTMLButtonElement>('trigger');
const expanded = ref(false);

function closeOutside(event: Event) {
  if (event.target instanceof Node && !account.value?.contains(event.target)) expanded.value = false;
}
function closeMenu() {
  expanded.value = false;
  trigger.value?.focus({preventScroll: true});
}
watch(() => session.generation, () => { expanded.value = false; });
onMounted(() => {
  document.addEventListener('pointerdown', closeOutside);
  document.addEventListener('focusin', closeOutside);
});
onUnmounted(() => {
  document.removeEventListener('pointerdown', closeOutside);
  document.removeEventListener('focusin', closeOutside);
});
</script>

<template>
  <header class="app-header" :class="{'with-nav': session.authenticated}">
    <a class="brand" href="#accueil" aria-label="Jeedom Jeehost, accueil">
      <img class="brand-symbol" src="/jeedom-symbol.svg" width="36" height="36" alt="">
      <span class="brand-text"><span class="brand-name">Jeedom</span><span class="brand-product">Jeehost</span></span>
    </a>
    <AppNavigation v-if="session.authenticated" />
    <div ref="account" id="session-actions" class="session-actions" :hidden="!session.authenticated && !session.restricted"
      @keydown.esc="closeMenu">
      <button ref="trigger" id="account-toggle" type="button" data-icon="mdiAccountCircleOutline"
        aria-controls="account-panel" :aria-expanded="expanded" @click="expanded = !expanded">root</button>
      <div id="account-panel" :hidden="!expanded" @click.capture="closeMenu">
        <button id="root-password-open" @click="openPassword" data-icon="mdiKeyOutline" type="button">Mot de passe</button>
        <button id="ssh-keys-open" :hidden="session.restricted || !session.sshKeysAvailable" data-icon="mdiKeyOutline" type="button">Clés SSH</button>
        <button id="logout" @click="logout" :disabled="session.loggingOut" data-icon="mdiLogout" type="button">Déconnexion</button>
        <div class="version" :hidden="!session.authenticated">Jeehost <span id="version">…</span></div>
      </div>
    </div>
  </header>
</template>
