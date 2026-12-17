<script setup lang="ts">
import {session, login, openPassword} from '../composables/session';
</script>
<template>
<section id="login-panel" :hidden="session.authenticated || session.restricted" class="activity login-panel" aria-labelledby="login-title">
      <h1 id="login-title">Connexion à Jeehost</h1>
      <p class="muted">Utilisez root et son mot de passe, distinct de celui de votre utilisateur habituel.</p>
      <form id="login-form" @submit.prevent="login" class="network-form">
        <div><label for="login-username">Utilisateur</label><input id="login-username" name="username" value="root" autocomplete="username" readonly></div>
        <div><label for="login-password">Mot de passe</label><input id="login-password" v-model="session.password" :disabled="session.loggingIn" name="password" type="password" autocomplete="current-password" maxlength="1024" required></div>
        <p id="login-message" :hidden="!session.message" class="hint" role="status">{{ session.message }}</p>
        <p id="login-error" :hidden="!session.error" class="notice error" role="alert">{{ session.error }}</p>
        <button id="login-submit" :disabled="session.loggingIn" data-icon="mdiLogin" type="submit">Se connecter</button>
      </form>
      <button id="login-forgot" :hidden="!session.recoveryAvailable" data-icon="mdiKeyOutline" type="button" class="secondary">Mot de passe oublié</button>
      <p class="hint">Sur Debian, si root est verrouillé ou sans mot de passe, demandez à votre administrateur de le définir avec <code>sudo passwd root</code>.</p>
    </section>
<section id="factory-panel" :hidden="!session.restricted" class="activity login-panel">
      <h1>Choisissez votre mot de passe</h1>
      <p>Le mot de passe usine doit être remplacé pour accéder à cette box.</p>
      <button id="factory-password-open" @click="openPassword" data-icon="mdiKeyOutline" type="button">Remplacer le mot de passe</button>
    </section>
</template>
