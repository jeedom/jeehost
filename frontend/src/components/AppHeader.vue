<script setup lang="ts">
import {session, openPassword, logout} from '../composables/session';
</script>
<template>
    <header>
      <a class="brand" href="#accueil" aria-label="Jeehost, accueil"><img class="brand-symbol" src="/jeedom-symbol.png" width="40" height="40" alt=""><span class="brand-name">jeehost</span><span class="version" id="version">…</span></a>
      <div id="session-actions" class="session-actions" :hidden="!session.authenticated && !session.restricted"><span class="pill">root</span><button id="root-password-open" @click="openPassword" data-icon="mdiKeyOutline" type="button" class="secondary">Mot de passe</button><button id="ssh-keys-open" :hidden="session.restricted || !session.sshKeysAvailable" data-icon="mdiKeyOutline" type="button" class="secondary">Clés SSH</button><button id="logout" @click="logout" :disabled="session.loggingOut" data-icon="mdiLogout" type="button" class="secondary">Déconnexion</button></div>
      <div class="header-meta"><span class="local">Réseau local</span></div>
    </header>

</template>
