<script setup lang="ts">
import {computed, onBeforeUnmount, ref, useTemplateRef, watch} from 'vue';
import {post, request} from '../composables/api';
import {notify} from '../composables/feedback';
import {errorMessage} from '../composables/http';
import {LatestRequest} from '../composables/latest';
import {session} from '../composables/session';

interface Retention {
  level: string;
  verbose_until?: string;
  hours: number;
  max_mib: number;
  pending: boolean;
  editable: boolean;
}
const props = defineProps<{active: boolean}>();
const endpoint = '/api/v1/logs/retention';
const dialog = useTemplateRef<HTMLDialogElement>('dialog');
const latest = new LatestRequest();
const saved = ref<Retention>();
const duration = ref<number | ''>('');
const unit = ref<'hours' | 'days'>('days');
const maxMiB = ref<number | ''>('');
const levels = [
  {
    "value": "debug",
    "label": "Débogage",
    "help": "Conserve tous les messages reçus."
  },
  {
    "value": "info",
    "label": "Informations",
    "help": "Conserve les informations et les messages plus graves."
  },
  {
    "value": "notice",
    "label": "Notifications importantes",
    "help": "Les messages d’information et de débogage ne sont pas écrits dans le journal."
  },
  {
    "value": "warning",
    "label": "Avertissements",
    "help": "Conserve les avertissements et les erreurs."
  },
  {
    "value": "err",
    "label": "Erreurs",
    "help": "Conserve les erreurs et les messages plus graves."
  }
];
const level = ref("notice");
const levelHelp = computed(() => levels.find(item => item.value === level.value)?.help);
const openPanel = ref(false);
const switching = ref(false);
const busy = ref(false);
const error = ref('');
const hours = computed(() => Number(duration.value) * (unit.value === 'days' ? 24 : 1));
const valid = computed(() => Number.isInteger(duration.value) && hours.value >= 1 && hours.value <= 168 &&
  Number.isInteger(maxMiB.value) && Number(maxMiB.value) >= 8 && Number(maxMiB.value) <= 4096);
const canSave = computed(() => saved.value?.editable && !busy.value && !switching.value && valid.value &&
  (!!error.value || saved.value.pending || level.value !== saved.value.level || hours.value !== saved.value.hours || maxMiB.value !== saved.value.max_mib));

async function load() {
  const ticket = latest.begin(8000);
  saved.value = undefined;
  error.value = '';
  busy.value = true;
  try {
    const data = await request<Retention>(endpoint, {signal:ticket.signal});
    if (!ticket.current()) return;
    unit.value = data.hours % 24 === 0 ? 'days' : 'hours';
    duration.value = unit.value === 'days' ? data.hours / 24 : data.hours;
    maxMiB.value = data.max_mib;
    level.value = data.level;
    saved.value = data;
  } catch (cause) {
    if (ticket.current()) error.value = errorMessage(cause);
  } finally {
    if (ticket.current()) busy.value = false;
    latest.finish(ticket);
  }
}
function open() {
  openPanel.value = true;
  dialog.value?.showModal();
  void load();
}
function close() {
  openPanel.value = false;
  switching.value = false;
  latest.cancel();
  dialog.value?.close();
}
async function save() {
  if (!canSave.value) return;
  const ticket = latest.begin(30000);
  busy.value = true;
  error.value = '';
  try {
    await post<Retention>(endpoint, {hours:hours.value, max_mib:maxMiB.value, level:level.value}, {signal:ticket.signal});
    if (!ticket.current()) return;
    notify('Conservation des journaux enregistrée.');
    close();
  } catch (cause) {
    if (ticket.current()) error.value = errorMessage(cause);
  } finally {
    if (ticket.current()) busy.value = false;
    latest.finish(ticket);
  }
}
async function toggleVerbose() {
  if (busy.value || switching.value || !saved.value?.editable) return;
  const ticket = latest.begin(30000);
  switching.value = true;
  error.value = '';
  try {
    const data = await post<Retention>(endpoint + '/verbose', {enabled: !saved.value.verbose_until}, {signal:ticket.signal});
    if (ticket.current()) saved.value = data;
  } catch (cause) {
    if (ticket.current()) error.value = errorMessage(cause);
  } finally {
    if (ticket.current()) switching.value = false;
    latest.finish(ticket);
  }
}
const untilLabel = computed(() => saved.value?.verbose_until && new Date(saved.value.verbose_until).toLocaleTimeString('fr-FR',{hour:'2-digit',minute:'2-digit'}));
// Re-read the server's status at expiry without replacing unsaved form fields.
watch([saved, openPanel, busy, switching], ([state, open, saving, toggling], _, cleanup) => {
  if (!state?.verbose_until || !open || saving || toggling) return;
  const controller = new AbortController();
  let timer: ReturnType<typeof setTimeout>;
  const refresh = async () => {
    try {
      const data = await request<Retention>(endpoint, {signal:AbortSignal.any([controller.signal,AbortSignal.timeout(8000)])});
      if (!controller.signal.aborted) saved.value = data;
    } catch { if (!controller.signal.aborted) timer = setTimeout(refresh,10000); }
  };
  timer = setTimeout(refresh, Math.max(1000, Date.parse(state.verbose_until) - Date.now() + 250));
  cleanup(() => { clearTimeout(timer); controller.abort(); });
});
onBeforeUnmount(close);
watch([() => props.active, () => session.generation], close);
</script>

<template>
  <button type="button" class="secondary" data-icon="mdiCogOutline" aria-haspopup="dialog" @click="open">Conservation</button>
  <dialog ref="dialog" class="journal-drawer" aria-labelledby="journal-retention-title" @cancel.prevent="close">
    <form class="journal-form" @submit.prevent="save">
      <header class="journal-heading">
        <h2 id="journal-retention-title">Conservation des journaux</h2>
        <button type="button" class="secondary icon-button" data-icon="mdiClose" aria-label="Fermer" @click="close"></button>
      </header>
      <p class="muted">Ces réglages s’appliquent au journal système de la box, y compris aux messages de Jeehost.</p>
      <p v-if="busy && !saved" role="status">Lecture des réglages…</p>
      <fieldset v-if="saved" :disabled="busy || switching || !saved.editable">
        <label for="journal-duration">Durée maximale</label>
        <div class="journal-value">
          <input id="journal-duration" v-model.number="duration" type="number" min="1" :max="unit === 'days' ? 7 : 168" step="1" required aria-describedby="journal-duration-hint">
          <select v-model="unit" aria-label="Unité de durée"><option value="hours">heures</option><option value="days">jours</option></select>
        </div>
        <p id="journal-duration-hint" class="hint">De 1 heure à 7 jours.</p>
        <label for="journal-size">Espace disque maximal</label>
        <div class="journal-value">
          <input id="journal-size" v-model.number="maxMiB" type="number" min="8" max="4096" step="1" required aria-describedby="journal-size-hint">
          <span>Mio</span>
        </div>
        <p id="journal-size-hint" class="hint">De 8 à 4 096 Mio, par pas de 1 Mio.</p>
        <label for="journal-level">Niveau minimal enregistré</label>
        <select id="journal-level" v-model="level" aria-describedby="journal-level-hint">
          <option v-for="item in levels" :key="item.value" :value="item.value">{{ item.label }}</option>
        </select>
        <p id="journal-level-hint" class="hint">{{ levelHelp }}</p>
        <p class="muted">La rotation supprime les archives les plus anciennes lorsque la durée ou la taille limite est atteinte.</p>
      </fieldset>
      <section v-if="saved" class="verbose-box">
        <h3>Journalisation détaillée temporaire</h3>
        <p v-if="untilLabel" role="status">Journalisation détaillée active jusqu’à {{ untilLabel }}.</p>
        <p v-else class="hint">Retour automatique au niveau enregistré après 1 heure.</p>
        <button type="button" class="secondary" :disabled="busy || switching || !saved.editable" @click="toggleVerbose">{{ saved.verbose_until ? 'Arrêter maintenant' : 'Activer pour 1 heure' }}</button>
      </section>
      <p v-if="saved && !saved.editable" class="hint">Les réglages sont actuellement en lecture seule.</p>
      <p v-else-if="saved?.pending" class="hint">Les réglages enregistrés sont en attente d’application.</p>
      <p v-if="error" class="notice error" role="alert">{{ error }}</p>
      <footer class="update-actions">
        <button type="button" class="secondary" @click="close">Annuler</button>
        <button v-if="!saved && error" type="button" @click="load">Réessayer</button>
        <button v-else type="submit" :disabled="!canSave">{{ busy && saved ? 'Enregistrement…' : 'Enregistrer' }}</button>
      </footer>
    </form>
  </dialog>
</template>

<style scoped>
dialog.journal-drawer {
  position: fixed; inset: 0 0 0 auto; margin: 0; width: min(440px, 100%);
  max-width: 100%; height: 100dvh; max-height: 100dvh; box-sizing: border-box;
  padding: clamp(16px, 4vw, 28px); border-radius: var(--radius-modal) 0 0 var(--radius-modal);
}
.journal-form { display: flex; flex-direction: column; min-height: 100%; gap: var(--space-4); text-align: start; }
.journal-heading { display: flex; align-items: center; justify-content: space-between; gap: 12px; padding: 0; }
.journal-form h2, .journal-form p { margin: 0; }
.journal-form fieldset { display: grid; min-width: 0; margin: 0; padding: 0; border: 0; gap: 8px; }
.journal-form label { margin-top: 12px; }
.journal-value { display: grid; grid-template-columns: minmax(0, 1fr) minmax(5em, auto); align-items: center; gap: 12px; }
.journal-value input, .journal-value select { width: 100%; min-width: 0; }
.journal-form fieldset > .muted { margin-top: 12px; }
.journal-form footer { margin-top: auto; padding-top: 18px; border-top: 1px solid var(--color-border); justify-content: flex-end; }
.verbose-box { display: grid; justify-items: start; gap: 8px; padding: 14px; border: 1px solid var(--color-border); border-radius: var(--radius-control); }
.verbose-box h3 { margin: 0; font-size: 1em; }
</style>
