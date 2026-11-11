<script setup lang="ts">
defineProps({active: String});
</script>

<template>
<div id="panel-historique" role="tabpanel" aria-labelledby="tab-historique" tabindex="0" :hidden="active !== 'historique'">
      <section class="activity metrics-panel" aria-labelledby="metrics-title">
        <div class="section-head"><h2 id="metrics-title">Dernières 24 heures</h2><button id="metrics-refresh" data-icon="mdiRefresh" class="secondary" type="button">Actualiser</button></div>
        <div class="metrics-toolbar"><div><label for="metrics-target">Machine ou service</label><select id="metrics-target"><option value="host">Hôte</option></select></div><p class="muted metrics-caption">Un relevé toutes les 5 min · conservation 24 h<span id="metrics-time">—</span></p></div>
        <p id="metrics-error" class="notice error" role="alert" hidden></p>
        <p id="metrics-empty" class="notice" role="status" hidden>L’historique se remplit au fil des relevés.</p>
        <div class="metrics-charts">
          <article class="metric-chart"><h3>CPU</h3><p id="metrics-cpu-value" class="big">—</p><div class="metric-plot" tabindex="0" id="metrics-cpu" role="img" aria-label="Utilisation CPU sur 24 heures"></div></article>
          <article class="metric-chart"><h3>RAM</h3><p id="metrics-memory-value" class="big">—</p><div class="metric-plot" tabindex="0" id="metrics-memory" role="img" aria-label="Mémoire utilisée sur 24 heures"></div></article>
          <article class="metric-chart"><h3>Disque</h3><p id="metrics-disk-value" class="big">—</p><div class="metric-plot" tabindex="0" id="metrics-disk" role="img" aria-label="Espace disque utilisé sur 24 heures"></div></article>
          <article id="metrics-battery-card" class="metric-chart" hidden><h3>Batterie</h3><p id="metrics-battery-value" class="big">—</p><div class="metric-plot" tabindex="0" id="metrics-battery" role="img" aria-label="Niveau de charge de la batterie sur 24 heures"></div></article>
        </div>
        <section id="metrics-network-section" class="metrics-network" aria-labelledby="metrics-network-title" hidden><h3 id="metrics-network-title">Débits réseau</h3><div id="metrics-network" class="metrics-charts"></div></section>
        <p id="metrics-detail" class="muted"></p>
      </section>
    </div>
</template>
