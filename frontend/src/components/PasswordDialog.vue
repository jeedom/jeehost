<script setup lang="ts">
import {session, passwordState, clearPasswordForm, changePassword, closePassword} from '../composables/session';
</script>
<template>
<dialog id="root-password-dialog" @cancel="passwordState.busy && $event.preventDefault()" @close="clearPasswordForm" aria-labelledby="root-password-title">
    <form id="root-password-form" @submit.prevent="changePassword" class="network-form">
      <h2 id="root-password-title">{{ session.restricted ? 'Remplacer le mot de passe usine' : 'Modifier le mot de passe root' }}</h2>
      <p class="muted">Modifie le mot de passe Debian de la box et déconnecte toutes les sessions Jeehost.</p>
      <input name="username" value="root" autocomplete="username" hidden>
      <div><label for="root-password-current">Mot de passe actuel</label><input id="root-password-current" v-model="passwordState.current" :disabled="passwordState.busy" type="password" autocomplete="current-password" maxlength="1024" required></div>
      <div><label for="root-password-new">Nouveau mot de passe</label><input id="root-password-new" v-model="passwordState.password" :disabled="passwordState.busy" type="password" autocomplete="new-password" minlength="8" maxlength="1024" required></div>
      <div><label for="root-password-confirm">Confirmer le nouveau mot de passe</label><input id="root-password-confirm" v-model="passwordState.confirmation" :disabled="passwordState.busy" type="password" autocomplete="new-password" minlength="8" maxlength="1024" required></div>
      <p id="root-password-error" :hidden="!passwordState.error" class="notice error" role="alert">{{ passwordState.error }}</p>
      <div class="update-actions"><button id="root-password-cancel" :disabled="passwordState.busy" @click="closePassword" data-icon="mdiClose" class="secondary" type="button">Annuler</button><button id="root-password-submit" :disabled="passwordState.busy" data-icon="mdiCheck" type="submit">Modifier le mot de passe</button></div>
    </form>
  </dialog>
</template>
