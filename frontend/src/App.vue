<script setup lang="ts">
import {onMounted} from 'vue';
import AppHeader from './components/AppHeader.vue';
import BatteryInfo from './components/BatteryInfo.vue';
import LoginPanel from './components/LoginPanel.vue';
import PasswordDialog from './components/PasswordDialog.vue';
import OperationDialogs from './components/OperationDialogs.vue';
import ConfirmDialog from './components/ConfirmDialog.vue';
import ToastList from './components/ToastList.vue';
import {session, initializeSession} from './composables/session';
import {navigation} from './composables/navigation';
import {mountOperations} from './controllers/operations';
import {mountAccess} from './controllers/access';
import {mountConsole} from './controllers/console';
import OverviewView from './views/OverviewView.vue';
import HostView from './views/HostView.vue';
import ServicesView from './views/ServicesView.vue';
import NetworkView from './views/NetworkView.vue';
import RescueView from './views/RescueView.vue';
import LogsView from './views/LogsView.vue';
import ConsoleView from './views/ConsoleView.vue';
import MetricsView from './views/MetricsView.vue';
import EventsView from './views/EventsView.vue';

function focusTitle() {
  document.getElementById('view-title')?.focus();
}

onMounted(() => {
  // Forms, native dialogs, canvas and xterm nodes exist before workflows start.
  mountOperations();
  mountAccess();
  mountConsole();
  initializeSession();
});
</script>

<template>
  <a v-if="session.authenticated" class="skip-link" href="#view-title" @click.prevent="focusTitle">Aller au contenu</a>
  <AppHeader />
  <main>
    <LoginPanel />
    <div id="app-content" :hidden="!session.authenticated">
<div id="network-pending" class="activity notice" role="status" hidden><strong id="network-pending-title">Vérifiez le nouvel accès</strong><p id="network-countdown"></p><p id="network-confirm-error" class="notice error" role="alert" hidden></p><a id="network-link" data-icon="mdiOpenInNew" class="button-link" href="#" hidden>Ouvrir la nouvelle adresse</a><div class="update-actions"><button id="network-confirm" data-icon="mdiCheck" type="button">Confirmer cet accès</button><button id="network-cancel" data-icon="mdiUndo" type="button" class="secondary">Revenir aux anciens réglages</button></div></div>
    <section class="intro">
      <h1 id="view-title" tabindex="-1" :data-icon="navigation.current.value.icon">{{ navigation.title.value }}</h1>
      <div class="intro-actions"><BatteryInfo :active="navigation.active.value === 'accueil'" /><span class="pill" id="manager-state">Connexion…</span><button id="services-add-open" :hidden="navigation.active.value !== 'services'" data-icon="mdiPlus" class="button-link secondary" type="button" disabled>Ajouter un service</button></div></section>
    <div id="error" class="notice error" role="alert" hidden></div>
    <div id="warnings" class="notice" role="status" hidden></div>
    <div id="operation-banner" class="operation-banner" role="status" hidden><span class="spinner" aria-hidden="true"></span><div><strong id="operation-title"></strong><p id="operation-step"></p></div><a href="#evenements">Voir le suivi <span aria-hidden="true">↗</span></a></div>
      <OverviewView :active="navigation.active.value" />
      <HostView :active="navigation.active.value" />
      <ServicesView :active="navigation.active.value" />
      <NetworkView :active="navigation.active.value" />
      <RescueView :active="navigation.active.value" />
      <LogsView :active="navigation.active.value" />
      <ConsoleView :active="navigation.active.value" />
      <MetricsView :active="navigation.active.value" />
      <EventsView :active="navigation.active.value" />
      <footer><span id="updated">Actualisation automatique</span></footer>
    </div>
  </main>
  <OperationDialogs />
  <PasswordDialog />
  <ConfirmDialog />
  <ToastList />
</template>
