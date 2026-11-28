<script setup lang="ts">
import {computed, ref, useTemplateRef, watch} from 'vue';
import {request} from '../composables/api';
import {number} from '../composables/format';
import {errorMessage} from '../composables/http';
import {LatestRequest} from '../composables/latest';
import {session} from '../composables/session';
import type {HostBatteryDetails} from '../types/api';

const props = defineProps<{active: boolean}>();
const dialog = useTemplateRef<HTMLDialogElement>('dialog');
const details = ref<HostBatteryDetails>();
const error = ref('');
const loading = ref(false);
const latest = new LatestRequest();

async function refresh() {
  const ticket = latest.begin(8000);
  loading.value = true;
  error.value = '';
  details.value = undefined;
  try {
    const data = await request<HostBatteryDetails>('/api/v1/host/battery', {signal: ticket.signal});
    if (ticket.current()) details.value = data;
  } catch (cause) {
    if (ticket.current()) error.value = errorMessage(cause);
  } finally {
    if (ticket.current()) loading.value = false;
    latest.finish(ticket);
  }
}

function open() {
  dialog.value?.showModal();
  void refresh();
}
function clear() {
  latest.cancel();
  details.value = undefined;
  error.value = '';
  loading.value = false;
}
watch([() => props.active, () => session.generation], () => {
  if (dialog.value?.open) dialog.value.close();
});

type Format = (value: string) => string | undefined;
type Field = [string, string, Format?];
const labels: Record<string, string> = {
  Charging: 'En charge', Discharging: 'En décharge', 'Not charging': 'Charge à l’arrêt', Full: 'Charge complète',
  Unknown: 'Inconnu', Good: 'Bon', Cold: 'Température trop basse', Overheat: 'Surchauffe',
  Dead: 'Hors service', 'Over voltage': 'Surtension', 'Safety timer expire': 'Délai de charge dépassé',
  'Unspecified failure': 'Défaut non précisé', None: 'Aucune', Standard: 'Standard', Fast: 'Rapide',
};
const label: Format = value => labels[value] ?? value;
function measure(unit: string, divisor = 1, digits = 0, minimum = 0, maximum = Infinity): Format {
  return raw => {
    const value = Number(raw);
    if (!raw.trim() || !Number.isSafeInteger(value) || value < minimum || value > maximum) return;
    return number(value / divisor, digits) + (unit ? ' ' + unit : '');
  };
}
const volts = measure('V', 1e6, 2);
const milliamps = measure('mA', 1000, 1, -Infinity);
const capacity = measure('mAh', 1000, 1);
const duration: Format = raw => {
  const seconds = Number(raw);
  if (!raw.trim() || !Number.isSafeInteger(seconds) || seconds < 0) return;
  const minutes = Math.floor(seconds / 60);
  return minutes < 60 ? minutes + ' min' : Math.floor(minutes / 60) + ' h ' + String(minutes % 60).padStart(2, '0') + ' min';
};
const gauge: Field[] = [
  ['capacity', 'Niveau de charge', measure('%', 1, 0, 0, 100)], ['status', 'État de charge', label],
  ['time_to_empty_now', 'Autonomie estimée', duration],
  ['voltage_now', 'Tension', volts], ['current_now', 'Courant', milliamps],
  ['power_avg', 'Puissance moyenne', measure('W', 1e6, 2, -Infinity)],
  ['temp', 'Température', measure('°C', 10, 1, -Infinity)], ['health', 'État de santé', label],
  ['charge_now', 'Charge restante', capacity], ['charge_full', 'Capacité à pleine charge', capacity],
  ['charge_full_design', 'Capacité nominale', capacity], ['cycle_count', 'Cycles', measure('')],
  ['technology', 'Technologie'], ['present', 'Batterie présente', v => ({'0': 'Non', '1': 'Oui'})[v]],
];
const charger: Field[] = [
  ['online', 'Alimentation externe', v => ({'0': 'Déconnectée', '1': 'Connectée'})[v]],
  ['status', 'État de charge', label], ['charge_type', 'Type de charge', label], ['health', 'État du chargeur', label],
  ['current_now', 'Courant de charge mesuré', milliamps], ['voltage_now', 'Tension mesurée côté batterie', volts],
  ['temp', 'Température estimée par le chargeur', measure('°C', 10, 1, -Infinity)],
  ['input_current_limit', 'Limite de courant en entrée', milliamps],
  ['constant_charge_current', 'Consigne de courant', milliamps], ['constant_charge_voltage', 'Consigne de tension', volts],
  ['model_name', 'Modèle'],
];
function rows(values: Record<string, string>, fields: Field[]) {
  return fields.flatMap(([key, name, format]) => {
    const raw = values[key];
    if (!raw) return [];
    const value = format ? format(raw) : raw;
    return value === undefined ? [] : [{key, name, value}];
  });
}
const sections = computed(() => details.value ? [
  {title: 'Batterie', rows: rows(details.value.gauge, gauge)},
  {title: 'Chargeur', rows: rows(details.value.charger, charger)},
] : []);
</script>

<template>
  <button id="host-battery" v-show="active" hidden class="pill neutral" type="button" data-icon="mdiBatteryOutline"
    aria-haspopup="dialog" aria-controls="battery-dialog" title="Afficher les informations de la batterie" @click="open"></button>
  <Teleport to="body">
    <dialog ref="dialog" id="battery-dialog" aria-labelledby="battery-title" @close="clear">
      <div class="section-head">
        <h2 id="battery-title">Batterie de la Luna</h2>
        <button type="button" class="secondary" data-icon="mdiClose" autofocus @click="dialog?.close()">Fermer</button>
      </div>
      <p v-if="loading" class="muted" role="status">Lecture des mesures…</p>
      <p v-if="error" class="notice error" role="alert">{{ error }}</p>
      <section v-for="section in sections" :key="section.title" class="hardware-section">
        <h3>{{ section.title }}</h3>
        <dl v-if="section.rows.length">
          <div v-for="row in section.rows" :key="row.key"><dt>{{ row.name }}</dt><dd>{{ row.value }}</dd></div>
        </dl>
        <p v-else class="muted">Aucune mesure disponible.</p>
      </section>
      <div class="update-actions">
        <button type="button" class="secondary" data-icon="mdiRefresh" :disabled="loading" @click="refresh">Actualiser</button>
      </div>
    </dialog>
  </Teleport>
</template>
