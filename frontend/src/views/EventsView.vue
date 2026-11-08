<script setup lang="ts">
defineProps({active: String});
</script>

<template>
<div id="panel-evenements" role="tabpanel" aria-labelledby="tab-evenements" tabindex="0" :hidden="active !== 'evenements'">
      <section class="activity history-panel" aria-labelledby="history-title"><div class="section-head"><div><h2 id="history-title">Opérations</h2></div><button id="history-refresh" data-icon="mdiRefresh" class="secondary">Actualiser</button></div><p id="history-summary" class="muted">Installations, mises à jour et démarrages.</p><div id="history-error" class="notice error" role="alert" hidden></div><div id="tasks" aria-live="polite"><p class="empty">Chargement des événements…</p></div></section>
    </div>
</template>
