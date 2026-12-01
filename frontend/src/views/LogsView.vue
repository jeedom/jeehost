<script setup lang="ts">
import JournalRetention from '../components/JournalRetention.vue';
defineProps({active: String});
</script>

<template>
<div id="panel-logs" role="tabpanel" aria-labelledby="tab-logs" tabindex="0" :hidden="active !== 'logs'">
      <section class="activity logs-panel" aria-labelledby="logs-title">
        <div class="section-head"><div><h2 id="logs-title">Système et conteneurs</h2></div><div class="update-actions"><JournalRetention :active="active === 'logs'"/><button id="logs-download" data-icon="mdiDownload" type="button" title="ZIP incluant les logs internes de Jeedom · 5 Mo maximum par fichier · données sensibles masquées au mieux">Télécharger tous les logs</button><button id="logs-refresh" data-icon="mdiRefresh" class="secondary" type="button">Actualiser</button></div></div>
        <div class="logs-toolbar">
          <div><label for="logs-source">Source</label><select id="logs-source"></select></div>
          <div id="logs-level-control" hidden>
            <label for="logs-level">Niveau de journalisation</label>
            <select id="logs-level">
              <option value="critical">Critique</option>
              <option value="error">Erreur</option>
              <option value="warning">Avertissement</option>
              <option value="info">Information</option>
              <option value="debug">Débogage</option>
            </select>
          </div>
          <label class="logs-toggle" for="logs-live"><input id="logs-live" type="checkbox" checked>Suivi en direct</label>
          <button id="logs-resume" data-icon="mdiPlay" type="button" hidden>Revenir au direct</button>
          <button id="logs-older" class="secondary" type="button" hidden>Charger les lignes précédentes</button>
        </div>
        <div class="logs-status"><span id="logs-mode" class="muted" role="status"></span><span id="logs-updated" class="muted"></span></div>
        <p id="logs-truncated" class="notice" hidden>Dernières lignes disponibles.</p>
        <p id="logs-error" class="notice error" role="alert" hidden></p>
        <p id="logs-level-error" class="notice error" role="alert" hidden></p>
        <p id="logs-download-error" class="notice error" role="alert" hidden></p>
        <pre id="logs-output" class="logs-output" tabindex="0" aria-label="Contenu des journaux">Choisissez les journaux à consulter.</pre>
      </section>
    </div>
</template>
