<script setup lang="ts">
defineProps({active: String});
</script>

<template>
<div id="panel-console" role="tabpanel" aria-labelledby="tab-console" tabindex="0" :hidden="active !== 'console'">
      <section id="console-panel" class="activity console-panel" aria-label="Terminal root de la box">
        <div class="section-head"><div><h2>Console root</h2><span id="console-status" class="hint" role="status">Déconnectée</span></div><div class="update-actions"><button id="console-fullscreen" data-icon="mdiFullscreen" class="secondary" type="button">Plein écran</button><button id="console-disconnect" data-icon="mdiLogout" class="secondary" type="button" disabled>Déconnecter</button><button id="console-connect" data-icon="mdiLogin" type="button">Connecter</button></div></div>
        <p id="console-error" class="notice error" role="alert" hidden></p>
        <div id="terminal" aria-label="Terminal interactif"></div>
      </section>
    </div>
</template>
