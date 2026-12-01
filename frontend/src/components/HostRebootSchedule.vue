<script setup lang="ts">
import {computed, ref, watch} from 'vue';
import {post, request} from '../composables/api';
import {notify} from '../composables/feedback';
import {errorMessage} from '../composables/http';
import {LatestRequest} from '../composables/latest';
import {session} from '../composables/session';
import type {HostRebootSchedule, HostRebootScheduleStatus} from '../types/api';

const props = defineProps<{active: boolean}>();
const endpoint = '/api/v1/host/reboot-schedule';
const frequencies: {id: HostRebootSchedule['frequency']; label: string}[] = [
  {id: 'daily', label: 'Tous les jours'},
  {id: 'weekly', label: 'Chaque semaine'},
  {id: 'monthly', label: 'Chaque mois'},
];
const weekdays = ['Lundi', 'Mardi', 'Mercredi', 'Jeudi', 'Vendredi', 'Samedi', 'Dimanche'];
const dateFormat = new Intl.DateTimeFormat('fr-FR', {dateStyle: 'full', timeStyle: 'short', timeZone: 'UTC'});
const initialSettings: HostRebootSchedule = {enabled: false, frequency: 'daily', day: 0, time: '03:00'};
const draft = ref({...initialSettings});
const status = ref<HostRebootScheduleStatus>();
const preview = ref<HostRebootScheduleStatus>();
const loadingError = ref('');
const previewError = ref('');
const saveError = ref('');
const saving = ref(false);
const reader = new LatestRequest();
const previewReader = new LatestRequest();

const dirty = computed(() => {
  const saved = status.value?.settings;
  return !!saved && (draft.value.enabled !== saved.enabled || draft.value.frequency !== saved.frequency ||
    draft.value.day !== saved.day || draft.value.time !== saved.time);
});
const editable = computed(() => !!status.value?.editable && !loadingError.value && !saving.value);
const validTime = computed(() => /^([01]\d|2[0-3]):[0-5]\d$/.test(draft.value.time));
const canSave = computed(() => editable.value && dirty.value && validTime.value &&
  (!draft.value.enabled || !status.value?.clock_error));
const displayedStatus = computed(() => dirty.value ? preview.value : status.value);
const nextReboot = computed(() => {
  const next = displayedStatus.value?.next_at;
  if (!draft.value.enabled) return 'Aucun redémarrage planifié';
  if (!validTime.value) return 'Renseignez une heure';
  if (next) {
    // The returned timestamp already contains the host's local date and time.
    return dateFormat.format(new Date(next.slice(0, 19) + 'Z'));
  }
  if (previewError.value || displayedStatus.value?.clock_error) return 'Échéance indisponible';
  return 'Calcul de l’échéance…';
});

function selectFrequency(frequency: HostRebootSchedule['frequency']) {
  draft.value.frequency = frequency;
  draft.value.day = frequency === 'weekly' ? 7 : frequency === 'monthly' ? 1 : 0;
}

function apply(data: HostRebootScheduleStatus, replaceDraft: boolean) {
  if (replaceDraft) draft.value = {...data.settings};
  status.value = data;
  loadingError.value = '';
}

async function refresh() {
  if (document.hidden || saving.value) return;
  const ticket = reader.begin(8000);
  try {
    const data = await request<HostRebootScheduleStatus>(endpoint, {signal: ticket.signal});
    if (ticket.current()) apply(data, !dirty.value);
  } catch (cause) {
    if (ticket.current()) loadingError.value = errorMessage(cause);
  } finally {
    reader.finish(ticket);
  }
}

async function save() {
  if (!canSave.value) return;
  const generation = session.generation;
  reader.cancel();
  saving.value = true;
  saveError.value = '';
  try {
    const data = await post<HostRebootScheduleStatus>(endpoint, {...draft.value});
    if (session.generation !== generation) return;
    apply(data, true);
    notify(data.settings.enabled ? 'Planification enregistrée.' : 'Planification désactivée.');
  } catch (cause) {
    if (session.generation === generation) saveError.value = errorMessage(cause);
  } finally {
    if (session.generation === generation) saving.value = false;
  }
}

watch(() => session.generation, () => {
  reader.cancel();
  previewReader.cancel();
  status.value = undefined;
  draft.value = {...initialSettings};
  loadingError.value = '';
  saveError.value = '';
  saving.value = false;
});

watch(() => draft.value.enabled, enabled => {
  if (!enabled && !validTime.value) draft.value.time = status.value?.settings.time ?? initialSettings.time;
});

watch([() => props.active, () => session.authenticated], ([active, authenticated], _previous, onCleanup) => {
  if (!active || !authenticated) return;
  void refresh();
  const timer = setInterval(refresh, 15000);
  document.addEventListener('visibilitychange', refresh);
  onCleanup(() => {
    reader.cancel();
    clearInterval(timer);
    document.removeEventListener('visibilitychange', refresh);
  });
}, {immediate: true});

watch([() => props.active, () => session.generation, () => ({...draft.value}), dirty, () => status.value?.timezone],
  ([active, _generation, settings, changed], _previous, onCleanup) => {
    preview.value = undefined;
    previewError.value = '';
    if (!active || !session.authenticated || !changed || !settings.enabled || !validTime.value) return;
    const timer = setTimeout(async () => {
      const ticket = previewReader.begin(8000);
      try {
        const data = await post<HostRebootScheduleStatus>(endpoint + '/preview', settings, {signal: ticket.signal});
        if (ticket.current()) preview.value = data;
      } catch (cause) {
        if (ticket.current()) previewError.value = errorMessage(cause);
      } finally {
        previewReader.finish(ticket);
      }
    }, 250);
    onCleanup(() => {
      clearTimeout(timer);
      previewReader.cancel();
    });
  });
</script>

<template>
  <form class="reboot-schedule" aria-labelledby="reboot-schedule-title" @submit.prevent="save">
    <div class="section-head reboot-schedule-head">
      <div>
        <h3 id="reboot-schedule-title">Redémarrage planifié</h3>
        <p class="hint">Jeedom sera indisponible pendant le redémarrage de la box.</p>
      </div>
      <label class="automatic-toggle reboot-schedule-toggle">
        <input v-model="draft.enabled" type="checkbox" role="switch" aria-label="Activer le redémarrage planifié" :disabled="!editable">
        <span aria-hidden="true">{{ draft.enabled ? 'Activé' : 'Désactivé' }}</span>
      </label>
    </div>

    <div v-if="status && draft.enabled" class="network-form">
      <fieldset class="reboot-schedule-frequency" :disabled="!editable">
        <legend>Fréquence</legend>
        <div class="reboot-schedule-options">
          <label v-for="frequency in frequencies" :key="frequency.id">
            <input type="radio" name="reboot-schedule-frequency" :value="frequency.id"
              :checked="draft.frequency === frequency.id" @change="selectFrequency(frequency.id)">
            <span>{{ frequency.label }}</span>
          </label>
        </div>
      </fieldset>
      <div class="reboot-schedule-fields">
        <div v-if="draft.frequency === 'weekly'">
          <label for="reboot-schedule-weekday">Jour de la semaine</label>
          <select id="reboot-schedule-weekday" v-model="draft.day" :disabled="!editable">
            <option v-for="(day, index) in weekdays" :key="index" :value="index + 1">{{ day }}</option>
          </select>
        </div>
        <div v-if="draft.frequency === 'monthly'">
          <label for="reboot-schedule-monthday">Jour du mois</label>
          <select id="reboot-schedule-monthday" v-model="draft.day" :disabled="!editable">
            <option v-for="day in 31" :key="day" :value="day">{{ day }}</option>
          </select>
        </div>
        <div>
          <label for="reboot-schedule-time">Heure</label>
          <input id="reboot-schedule-time" v-model="draft.time" type="time" required :disabled="!editable">
        </div>
      </div>
      <p v-if="draft.frequency === 'monthly' && draft.day > 28" class="hint">
        Si le jour choisi dépasse la durée du mois, la box redémarre le dernier jour du mois.
      </p>
      <p class="hint">Heure locale de la box<span v-if="status.timezone"> · {{ status.timezone }}</span></p>
    </div>
    <div class="reboot-schedule-footer">
      <div aria-live="polite">
        <p v-if="status && draft.enabled" class="hint">{{ dirty ? 'Après enregistrement' : 'Prochain redémarrage' }}</p>
        <strong v-if="status">{{ nextReboot }}</strong>
        <span v-else-if="!loadingError" class="hint">Lecture de la planification…</span>
      </div>
      <button type="submit" data-icon="mdiCheck" :disabled="!canSave">{{ saving ? 'Enregistrement…' : 'Enregistrer' }}</button>
    </div>
    <p v-if="loadingError || saveError || status?.clock_error || previewError" class="notice error" role="alert">
      {{ loadingError || saveError || status?.clock_error || previewError }}
    </p>
  </form>
</template>
