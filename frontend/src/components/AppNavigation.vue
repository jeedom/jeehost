<script setup lang="ts">
import {navigation} from '../composables/navigation';
</script>
<template>
    <nav class="tabs" role="tablist" :aria-orientation="navigation.vertical.value ? 'vertical' : 'horizontal'" @keydown="navigation.keydown" aria-label="Navigation principale">
      <button id="tab-accueil" role="tab" :aria-selected="navigation.active.value === 'accueil'" aria-controls="panel-accueil" data-tab="accueil" :tabindex="navigation.active.value === 'accueil' ? 0 : -1" @click="navigation.select('accueil')" data-icon="mdiHomeOutline">Accueil</button>
      <button id="tab-hote" role="tab" :aria-selected="navigation.active.value === 'hote'" aria-controls="panel-hote" data-tab="hote" :tabindex="navigation.active.value === 'hote' ? 0 : -1" @click="navigation.select('hote')" data-icon="mdiServer">Hôte</button>
      <button id="tab-services" role="tab" :aria-selected="navigation.active.value === 'services'" aria-controls="panel-services" data-tab="services" :tabindex="navigation.active.value === 'services' ? 0 : -1" @click="navigation.select('services')" data-icon="mdiViewGridPlusOutline">Services</button>
      <button id="tab-reseau" role="tab" :aria-selected="navigation.active.value === 'reseau'" aria-controls="panel-reseau" data-tab="reseau" :tabindex="navigation.active.value === 'reseau' ? 0 : -1" @click="navigation.select('reseau')" data-icon="mdiLan">Réseau</button>
      <button id="tab-logs" role="tab" :aria-selected="navigation.active.value === 'logs'" aria-controls="panel-logs" data-tab="logs" :tabindex="navigation.active.value === 'logs' ? 0 : -1" @click="navigation.select('logs')" data-icon="mdiTextBoxOutline">Journaux</button>
      <button id="tab-console" role="tab" :aria-selected="navigation.active.value === 'console'" aria-controls="panel-console" data-tab="console" :tabindex="navigation.active.value === 'console' ? 0 : -1" @click="navigation.select('console')" data-icon="mdiConsole">Console</button>
      <button id="tab-historique" role="tab" :aria-selected="navigation.active.value === 'historique'" aria-controls="panel-historique" data-tab="historique" :tabindex="navigation.active.value === 'historique' ? 0 : -1" @click="navigation.select('historique')" data-icon="mdiChartLine">Historique</button>
      <button id="tab-evenements" role="tab" :aria-selected="navigation.active.value === 'evenements'" aria-controls="panel-evenements" data-tab="evenements" :tabindex="navigation.active.value === 'evenements' ? 0 : -1" @click="navigation.select('evenements')" data-icon="mdiHistory">Événements</button>
    </nav>

</template>
