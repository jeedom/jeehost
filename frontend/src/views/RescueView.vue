<script setup lang="ts">
import {computed, ref, shallowRef, watch} from 'vue';
import {rescueStatus as status, rescueTitles as titles} from '../controllers/operations';
import {post, request} from '../composables/api';
import {confirmAction} from '../composables/feedback';
import {date, memorySize} from '../composables/format';
import {errorMessage} from '../composables/http';
import {LatestRequest} from '../composables/latest';
import {session} from '../composables/session';
import type {Backups, Diagnosis, TasksTask} from '../types/api';

const props = defineProps<{active: string}>();
const endpoint = '/api/v1/jeedom/rescue';
const report = shallowRef<Diagnosis>();
const backups = shallowRef<Backups['backups']>([]);
const selected = ref(''), typed = ref(''), error = ref(''), sending = ref(false);
const submitted = shallowRef<TasksTask>();
const instance = computed(() => status.value?.installation);
const state = computed(() => instance.value?.state);
const pending = computed(() => state.value?.host_change?.repair);
const eligible = computed(() => session.authenticated && instance.value?.enabled && !status.value?.observation &&
  state.value?.phase==='ready' && state.value.container_id && !state.value.image_change && !state.value.pending_stop &&
  !state.value.reset && (!state.value.host_change || pending.value));
const active = computed(() => props.active==='depannage' && eligible.value);
const latest = computed(() => status.value?.tasks?.find(t => t.kind.startsWith('jeedom-rescue-')));
const task = computed(() => submitted.value || latest.value);
const taskBusy = computed(() => !!submitted.value || !!status.value?.power ||
  !!status.value?.tasks?.some(t => t.status==='running'));
const busy = computed(() => sending.value || taskBusy.value);
const archive = computed(() => backups.value.find(b => b.revision===selected.value));
const names: Record<string,string> = {
  container:'Conteneur Jeedom', disk:'Espace disque et inodes', image:'Correspondance avec l’image',
  core:'Fichiers essentiels du Core', vendor:'Dépendances PHP', permissions:'Droits des dossiers et de la configuration',
  database:'Connexion MariaDB', tables:'Tables principales', http:'Interface HTTP locale', cron:'Service cron', plugins:'Mode des plugins'
};
const checks = {ok:'OK', error:'À vérifier', unknown:'Non testé', safe:'Mode secours', different:'Différente', stopped:'Arrêté'};
const descriptions: Record<string,string> = {
  vendor:'Reconstruit les dépendances depuis l’image ou, si nécessaire, depuis Internet avec le fichier composer.lock.',
  core:'Remplace les fichiers distribués et les dépendances par ceux de la même version. Conserve la configuration, les plugins et les données.',
  permissions:'Rétablit les propriétaires et droits des dossiers principaux et du fichier de connexion à la base.',
  cache:'Écarte le cache local sauvegardé. Les valeurs temporaires seront perdues.',
  safe:'Désactive les plugins actuellement actifs et redémarre Jeedom. Les automatismes liés aux plugins seront interrompus.',
  normal:'Réactive les plugins mémorisés avant le dépannage et redémarre Jeedom.',
  rollback:'Annule la réparation interrompue et rétablit les fichiers et le mode de supervision précédents.',
  restore:'Réinitialise les fichiers et la base Jeedom puis restaure uniquement l’archive choisie. Toutes les autres sauvegardes locales seront effacées.'
};
const actions = computed(() => {
  const plugins=report.value?.checks.plugins;
  const mode=plugins==='safe'?['normal']:plugins==='ok'?['safe']:['safe','normal'];
  return ['vendor','core','permissions','cache',...mode];
});
const recommendation = computed(() => {
  const c=report.value?.checks;
  if (!c) return '';
  if (c.disk==='error') return 'Libérez de l’espace ou des inodes avant toute intervention.';
  if (c.permissions==='error') return titles.permissions;
  if (c.core==='error' && c.image==='ok') return titles.core;
  if (c.vendor==='error') return titles.vendor;
  if (c.database==='error' || c.tables==='error') return 'Vérifiez MariaDB dans les journaux avant de restaurer une sauvegarde.';
  if (c.plugins==='safe') return titles.normal;
  if (c.http==='error' && c.database==='ok') return titles.safe;
  return '';
});
function disabled(action:string) {
  return busy.value || !eligible.value || (action==='core' && report.value?.checks.image==='different') ||
    (['safe','normal'].includes(action) && (instance.value?.container_status!=='running' || state.value?.desired!=='running'));
}

watch(status, s => {
  if (submitted.value && s?.tasks?.some(t=>t.id===submitted.value?.id)) submitted.value=undefined;
});
watch([()=>session.generation,()=>state.value?.id,()=>state.value?.container_id],()=>{
  report.value=undefined; submitted.value=undefined; backups.value=[]; error.value=''; selected.value=''; typed.value='';
});
watch(selected,()=>{typed.value='';});
const refresh = ref(0);
const details = new LatestRequest();
watch([active,taskBusy,()=>state.value?.id,()=>state.value?.container_id,()=>latest.value?.id,()=>latest.value?.status,refresh],async (_,__,onCleanup)=>{
  if (!active.value || pending.value || taskBusy.value) return;
  const ticket=details.begin(8000);
  onCleanup(()=>details.cancel());
  const options={signal:ticket.signal};
  try {
    error.value='';
    const d=await request<Diagnosis|null>(endpoint, options);
    if (!ticket.current()) return;
    report.value=d && d.instance_id===state.value?.id && d.container_id===state.value?.container_id ? d : undefined;
    const list=await request<Backups>('/api/v1/backups',options);
    if (ticket.current()) {
      backups.value=list.backups || [];
      if (!archive.value) selected.value='';
    }
  } catch(e) {
    if (ticket.current()) {
      backups.value=[]; selected.value=''; error.value=errorMessage(e);
    }
  } finally { details.finish(ticket); }
},{immediate:true});

async function run(action:string) {
  const s=state.value, file=archive.value, generation=session.generation;
  if (!s || disabled(action) || (action==='restore' && (!file || typed.value!=='RESTAURER'))) return;
  const payload={action,instance_id:s.id,container_id:s.container_id,
    confirm:action==='diagnose'?'':action==='restore'?typed.value:action,
    ...(action==='restore'?{backup:file?.name,revision:file?.revision}:{})};
  if (action!=='diagnose') {
    const target=action==='restore'?' « '+file?.name+' »':'';
    if (!await confirmAction(titles[action]+target+' ? '+descriptions[action]+' Jeedom pourra être interrompu.')) return;
  }
  if (!active.value || generation!==session.generation || s.id!==state.value?.id || s.container_id!==state.value?.container_id || disabled(action)) return;
  if (action==='restore' && (typed.value!=='RESTAURER' || file?.revision!==archive.value?.revision)) return;
  details.cancel();
  sending.value=true; error.value='';
  try {
    const result=await post<TasksTask>(endpoint,payload);
    if (generation!==session.generation) return;
    submitted.value=result; typed.value=''; report.value=undefined;
  } catch(e) {if (generation===session.generation) error.value=errorMessage(e);}
  finally {sending.value=false;}
}
function download() {
  const d=report.value;
  if (!d) return;
  const lines=Object.entries(names).map(([key,title])=>title+' — '+(checks[d.checks[key]] || checks.unknown));
  const content=['Diagnostic Jeedom',date(d.checked_at),'Jeehost '+status.value?.version,'Core '+(instance.value?.core_version || 'indisponible'),...lines,'Espace libre '+d.free_mib+' Mio'].join('\n');
  const link=document.createElement('a');
  link.href=URL.createObjectURL(new Blob([content],{type:'text/plain;charset=utf-8'}));
  link.download='diagnostic-jeedom.txt';link.click();setTimeout(()=>URL.revokeObjectURL(link.href),1000);
}
</script>

<template>
  <div id="panel-depannage" role="tabpanel" aria-labelledby="tab-depannage" tabindex="0" :hidden="props.active!=='depannage'">
    <p v-if="error" class="notice error" role="alert">{{ error }}</p>
    <p v-if="task" class="notice" :class="{error:task.error,successful:task.status==='succeeded'}" role="status">{{ task.error || task.step }} <a href="#evenements">Voir le suivi</a></p>
    <section v-if="!eligible" class="activity">
      <h2>Dépannage indisponible</h2>
      <p>Vérifiez l’installation et les opérations en attente dans <a href="#accueil">Accueil</a>.</p>
    </section>
    <section v-else-if="pending" class="activity">
      <h2>{{ titles[pending.action] }}</h2>
      <p>{{ descriptions.rollback }}</p>
      <button :disabled="busy" data-icon="mdiUndo" @click="run('rollback')">{{ titles.rollback }}</button>
    </section>
    <template v-else>
      <div class="panel-grid">
        <section class="activity">
          <div class="section-head">
            <h2>Diagnostic Jeedom</h2>
            <button id="rescue-diagnose" :disabled="busy" data-icon="mdiMagnify" @click="run('diagnose')">Analyser</button>
          </div>
          <p v-if="!report" class="muted">Vérifiez les fichiers et les services avant d’intervenir. Conteneur arrêté, seuls les contrôles hors ligne sont disponibles.</p>
          <template v-else>
            <p class="hint">{{ date(report.checked_at) }} · {{ report.free_mib }} Mio libres</p>
            <p v-if="recommendation" class="notice" role="status"><strong>Conseil</strong> · {{ recommendation }}</p>
            <div v-for="(label,key) in names" :key="key" class="rescue-row">
              <span>{{ label }}</span>
              <span class="pill" :class="report.checks[key]==='ok'?'':report.checks[key]==='error'?'bad':'warn'">{{ checks[report.checks[key]] || checks.unknown }}</span>
            </div>
            <button class="secondary" data-icon="mdiDownload" @click="download">Télécharger le rapport</button>
          </template>
          <p class="hint"><a href="#logs">Consulter les journaux</a></p>
        </section>
        <section class="activity">
          <h2>Réparations</h2>
          <div v-for="action in actions" :key="action" class="rescue-action">
            <button :id="'rescue-'+action" :class="{secondary:recommendation!==titles[action]}" :disabled="disabled(action)" @click="run(action)">{{ titles[action] }}</button>
            <p class="hint">{{ descriptions[action] }}</p>
          </div>
        </section>
      </div>
      <section class="activity rescue-restore">
        <div class="section-head">
          <h2>Restaurer une sauvegarde locale</h2>
          <button class="secondary" :disabled="busy" data-icon="mdiRefresh" @click="error=''; refresh++">Actualiser</button>
        </div>
        <p>{{ descriptions.restore }} Téléchargez d’abord les archives à conserver depuis <a href="#accueil">Accueil</a>.</p>
        <label for="rescue-backup">Sauvegarde à restaurer</label>
        <select id="rescue-backup" v-model="selected" :disabled="busy || !backups.length">
          <option value="">{{ backups.length?'Choisir une archive':'Aucune archive disponible' }}</option>
          <option v-for="b in backups" :key="b.revision" :value="b.revision">{{ b.name }} · {{ memorySize(b.size) }}</option>
        </select>
        <template v-if="archive">
          <label for="rescue-confirm">Saisissez RESTAURER pour confirmer l’effacement</label>
          <input id="rescue-confirm" v-model="typed" :disabled="busy" autocomplete="off">
          <button id="rescue-restore" class="secondary danger" :disabled="busy || typed!=='RESTAURER'" @click="run('restore')">Restaurer Jeedom</button>
        </template>
      </section>
    </template>
  </div>
</template>
<style>
.rescue-row {display:flex;align-items:center;justify-content:space-between;gap:12px;padding:12px 0;border-top:1px solid var(--line)}
.rescue-action {margin-top:16px}
.rescue-action p {margin:6px 0 0}
.rescue-restore label,.rescue-restore select,.rescue-restore input {display:block;margin:10px 0;max-width:100%}
.rescue-restore select {width:min(100%,44rem)}
#panel-depannage a {color:inherit;text-underline-offset:3px;font-weight:600}
#panel-depannage .successful {color:var(--green);background:var(--soft);border-color:var(--line)}
#panel-depannage .activity .notice {margin-bottom:10px}
#panel-depannage button {white-space:normal;max-width:100%}
</style>
