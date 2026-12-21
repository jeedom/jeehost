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
  container:'Conteneur Jeedom', disk:'Disque et inodes', image:'Core de l’image Docker',
  core:'Fichiers du Core', vendor:'Dépendances PHP', permissions:'Droits d’accès',
  database:'Connexion MariaDB', tables:'Tables principales', http:'Interface HTTP locale', cron:'Service cron', plugins:'Mode des plugins'
};
const checks = {ok:'OK', error:'À vérifier', unknown:'Non testé', safe:'Mode secours', different:'À préciser', version:'Autre version', composer:'Composer différent', stopped:'Arrêté'};
const descriptions: Record<string,string> = {
  vendor:'Reconstruit les dépendances depuis l’image ou, si nécessaire, depuis Internet avec le fichier composer.lock.',
  core:'Jeehost utilise l’image locale si elle correspond. Sinon, il télécharge la même version sur GitHub et réinstalle ses fichiers Composer et ses dépendances. Les modifications locales du Core seront remplacées. La configuration, les plugins et les données sont conservés.',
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
const recommended = computed(() => {
  const c=report.value?.checks;
  if (!c || c.disk==='error') return '';
  if (c.permissions==='error') return 'permissions';
  if (c.core==='error') return blockedReason('core')?'':'core';
  if (c.vendor==='error') return 'vendor';
  if (c.database==='error' || c.tables==='error' || blockedReason('safe')) return '';
  if (c.plugins==='safe') return 'normal';
  if (c.http==='error' && c.database==='ok') return 'safe';
  return '';
});
const groups = [
  {title:'Système', keys:['container','disk','cron']},
  {title:'Installation', keys:['image','core','vendor','permissions']},
  {title:'Services', keys:['http','database','tables','plugins']}
];
const tools: Record<string,{icon:string;label:string;button:string;info:string}> = {
  vendor:{icon:'mdiPackageVariantClosed',label:'Dépendances PHP',button:'Réparer',info:'Reconstruit les bibliothèques depuis l’image ou avec composer.lock.'},
  core:{icon:'mdiLayersOutline',label:'Core Jeedom',button:'Réinstaller',info:'Réinstalle la même version en conservant la configuration et les données.'},
  permissions:{icon:'mdiShieldKeyOutline',label:'Droits d’accès',button:'Corriger',info:'Rétablit les droits des dossiers et du fichier de configuration.'},
  cache:{icon:'mdiBroom',label:'Cache local',button:'Vider',info:'Supprime le cache sauvegardé et les valeurs temporaires.'},
  safe:{icon:'mdiPowerPlugOffOutline',label:'Démarrage sans plugins',button:'Activer',info:'Mémorise les plugins actifs, puis redémarre Jeedom sans eux.'},
  normal:{icon:'mdiPowerPlugOutline',label:'Retour au mode normal',button:'Réactiver',info:'Réactive les plugins précédemment actifs et redémarre Jeedom.'}
};
const showAll = ref(false);
type Result = Diagnosis['checks'][string];
function outcome(key:string):Result { return report.value?.checks[key] || 'unknown'; }
function checkClass(value:Result) { return value==='version'?'image-version':value; }
const results = computed(()=>groups.flatMap(group=>group.keys.map(outcome)));
const passed = computed(()=>results.value.filter(result=>result==='ok' || result==='version').length);
const coreVersion = computed(()=>report.value?.core_version || instance.value?.core_version);
const imageVersion = computed(()=>report.value?.image_core_version);
const imageCheck = computed(()=>status.value?.image_update);
const differs = computed(()=>['version','different','composer'].includes(outcome('image')));
const imageNote = computed(()=>{
  if (outcome('image')==='version' && coreVersion.value && imageVersion.value) {
    const current=coreVersion.value, original=imageVersion.value;
    if (/^\d+\.\d+\.\d+$/.test(current) && /^\d+\.\d+\.\d+$/.test(original) && current.localeCompare(original,'fr',{numeric:true})>0)
      return 'Le Core installé est plus récent que celui de l’image Docker. C’est normal après une mise à jour de Jeedom.';
    return 'Le Core installé et celui de l’image Docker ont des versions différentes. Ils peuvent être mis à jour séparément.';
  }
  if (outcome('image')==='composer') return 'Les fichiers Composer diffèrent de ceux de l’image. Une mise à jour peut les régénérer.';
  return imageVersion.value ? 'La comparaison des fichiers est incomplète. Consultez le rapport.' : 'Relancez l’analyse pour préciser la différence avec l’image Docker.';
});
const showTask = computed(()=>task.value && task.value.status!=='running' &&
  !(task.value.status==='succeeded' && task.value.kind==='jeedom-rescue-diagnose'));
const summary = computed(()=>{
  const c=report.value?.checks;
  if (!c) return {title:'Diagnostic Jeedom',info:instance.value?.container_status==='running'
    ? 'Vérifiez les fichiers, le stockage et les services de Jeedom. L’analyse ne modifie aucun réglage.'
    : 'Le conteneur est arrêté. Seuls les contrôles hors ligne sont disponibles.'};
  const problems=Object.keys(names).filter(key=>c[key]==='error');
  if (problems.length) {
    const title=problems.length===1 ? names[problems[0]]+' à vérifier' : problems.length+' contrôles à vérifier';
    if (c.core==='error' && !recommended.value && blockedReason('core') && c.disk!=='error')
      return {title,info:blockedReason('core')};
    if (recommended.value) return {title:report.value?.core_issue==='composer' && recommended.value==='core'?'Fichiers Composer absents ou illisibles':title,info:'Action conseillée'};
    if (c.disk==='error') return {title,info:'Libérez de l’espace ou des inodes avant toute intervention.'};
    if (c.database==='error' || c.tables==='error') return {title,info:'Vérifiez MariaDB dans les journaux avant de restaurer une sauvegarde.'};
    return {title,info:'Consultez les journaux pour identifier l’origine du problème.'};
  }
  if (c.container==='stopped') return {title:'Conteneur arrêté',info:'Seuls les fichiers et le stockage ont été contrôlés. Démarrez Jeedom pour tester les services.'};
  if (c.plugins==='safe') return {title:'Mode secours actif',info:'Jeedom a démarré sans les plugins.'};
  if (results.value.includes('unknown')) return {title:'Diagnostic partiel',info:'Des contrôles sont restés sans résultat. Consultez les journaux ou relancez l’analyse.'};
  if (c.image==='version') return {title:'Jeedom fonctionne normalement',info:imageNote.value+' Aucune intervention nécessaire.'};
  if (c.image==='composer') return {title:'Dépendances PHP fonctionnelles',info:imageNote.value+' Aucune réparation nécessaire.'};
  if (c.image==='different') return {title:'Écart avec l’image Docker',info:imageNote.value};
  return {title:'Tous les contrôles sont réussis',info:'Aucune réparation recommandée.'};
});
function blockedReason(action:string) {
  if (action==='core') {
    if (report.value?.core_issue==='version') return 'Version du Core illisible. Contactez le support Jeedom avec le rapport avant toute réinstallation.';
    if (report.value?.core_issue==='config') return 'Fichier de connexion à la base absent ou illisible. Vérifiez ses droits ou contactez le support Jeedom.';
    if (report.value?.core_version && instance.value?.core_version && report.value.core_version!==instance.value.core_version)
      return 'La version du Core a changé. Relancez l’analyse.';
  }
  if (action==='vendor' && report.value?.core_issue==='composer') return 'Les fichiers Composer doivent être rétablis avec le Core.';
  if (['safe','normal'].includes(action) && (instance.value?.container_status!=='running' || state.value?.desired!=='running'))
    return 'Démarrez Jeedom pour modifier le mode des plugins.';
  return '';
}
function actionInfo(action:string) {
  if (action==='core' && differs.value) {
    const target=coreVersion.value?'le Core '+coreVersion.value:'la version installée';
    return 'Télécharge '+target+' depuis GitHub et vérifie sa version avant tout remplacement. Si elle est indisponible, Jeedom reste intact.';
  }
  return tools[action].info;
}
function disabled(action:string) {
  return busy.value || !eligible.value || !!blockedReason(action);
}

function focusRecommendation() {
  const button=document.getElementById('rescue-'+recommended.value);
  button?.focus({preventScroll:true});
  button?.scrollIntoView({block:'center'});
}
function clearClosedRestore(event:Event) {
  if (!(event.currentTarget as HTMLDetailsElement).open) { selected.value=''; typed.value=''; }
}
watch(status, s => {
  if (submitted.value && s?.tasks?.some(t=>t.id===submitted.value?.id)) submitted.value=undefined;
});
watch([()=>session.generation,()=>state.value?.id,()=>state.value?.container_id],()=>{
  showAll.value=false; report.value=undefined; submitted.value=undefined; backups.value=[]; error.value=''; selected.value=''; typed.value='';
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
    showAll.value=false;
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

async function checkImage() {
  if (!active.value || busy.value) return;
  const generation=session.generation;
  sending.value=true; error.value='';
  try {
    const check=await post<TasksTask>('/api/v1/image/check',{});
    if (generation===session.generation) submitted.value=check;
  } catch(e) {if (generation===session.generation) error.value=errorMessage(e);}
  finally {sending.value=false;}
}
async function run(action:string) {
  const s=state.value, file=archive.value, generation=session.generation;
  if (!s || disabled(action) || (action==='restore' && (!file || typed.value!=='RESTAURER'))) return;
  const payload={action,instance_id:s.id,container_id:s.container_id,
    confirm:action==='diagnose'?'':action==='restore'?typed.value:action,
    ...(action==='core' && coreVersion.value ? {core_version:coreVersion.value}:{}),
    ...(action==='restore'?{backup:file?.name,revision:file?.revision}:{})};
  if (action!=='diagnose') {
    const target=action==='restore'?' « '+file?.name+' »':action==='core' && coreVersion.value?' '+coreVersion.value:'';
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
  if (d.core_issue) lines.push(blockedReason('core') || 'Fichiers Composer absents ou illisibles');
  if (d.checks.image==='version' || d.checks.image==='composer') lines.push(imageNote.value);
  const content=['Diagnostic Jeedom',date(d.checked_at),'Jeehost '+status.value?.version,'Core installé '+(coreVersion.value || 'indisponible'),'Core de l’image Docker '+(imageVersion.value || 'indisponible'),...lines,'Espace libre '+d.free_mib+' Mio'].join('\n');
  const link=document.createElement('a');
  link.href=URL.createObjectURL(new Blob([content],{type:'text/plain;charset=utf-8'}));
  link.download='diagnostic-jeedom.txt';link.click();setTimeout(()=>URL.revokeObjectURL(link.href),1000);
}
</script>

<template>
  <div id="panel-depannage" role="tabpanel" aria-labelledby="tab-depannage" tabindex="0" :hidden="props.active!=='depannage'">
    <p v-if="error" class="notice error" role="alert">{{ error }}</p>
    <p v-if="showTask && task" class="notice" :class="{error:task.error,successful:task.status==='succeeded'}" role="status">
      {{ task.error || task.step }} <a href="#evenements">Voir le suivi</a>
    </p>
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
      <section class="activity rescue-summary" aria-label="Bilan du diagnostic">
        <div v-if="report" class="rescue-meter" role="img" :aria-label="'Contrôles réussis · '+passed+' sur '+results.length">
          <svg viewBox="0 0 84 84" aria-hidden="true">
            <circle v-for="(value,i) in results" :key="i" cx="42" cy="42" r="37" fill="none" stroke="currentColor"
              :class="checkClass(value)" stroke-width="5.5" stroke-linecap="round" :pathLength="results.length*10"
              :stroke-dasharray="'6.2 '+(results.length*10-6.2)" :transform="'rotate('+(-85+i*360/results.length)+' 42 42)'"/>
          </svg>
          <div>{{ passed }}<small>/{{ results.length }}</small></div>
        </div>
        <span v-else class="rescue-start symbol" data-icon="mdiPulse" aria-hidden="true"></span>
        <div class="rescue-overview" aria-live="polite">
          <h2>{{ summary.title }}</h2>
          <p v-if="recommended" class="rescue-advice">
            {{ summary.info }} · <a :href="'#rescue-'+recommended" @click.prevent="focusRecommendation">{{ titles[recommended] }}</a>
          </p>
          <p v-else>{{ summary.info }}</p>
          <div v-if="report" class="rescue-meta">
            <span v-if="coreVersion" data-icon="mdiLayersOutline">Core installé {{ coreVersion }}</span>
            <span v-if="imageVersion" data-icon="mdiCubeOutline">Core de l’image {{ imageVersion }}</span>
            <time :datetime="report.checked_at" data-icon="mdiClockOutline">{{ date(report.checked_at) }}</time>
            <span v-if="outcome('disk')!=='unknown'" data-icon="mdiHarddisk">{{ memorySize(report.free_mib*1024*1024) }} libres</span>
          </div>
          <div v-if="differs" class="rescue-image">
            <button id="rescue-image-check" class="secondary" :disabled="busy" data-icon="mdiMagnify" @click="checkImage">Vérifier les mises à jour de l’image</button>
            <span v-if="imageCheck?.error || imageCheck?.status==='unknown'" role="status">Vérification impossible. <a href="#accueil">Voir le détail</a></span>
            <span v-else-if="imageCheck?.status==='available'" role="status">Image disponible dans <a href="#accueil">Accueil</a></span>
            <span v-else-if="imageCheck?.status==='current'" role="status">Image à jour</span>
          </div>
        </div>
        <div class="update-actions">
          <a v-if="!report" href="#logs">Consulter les journaux</a>
          <button v-else class="secondary" data-icon="mdiDownload" @click="download">Télécharger le rapport</button>
          <button id="rescue-diagnose" :class="{secondary:recommended}" :disabled="busy" :data-icon="report?'mdiRefresh':'mdiMagnify'" @click="run('diagnose')">{{ report?'Relancer l’analyse':'Analyser' }}</button>
        </div>
      </section>
      <div class="rescue-panels" :class="{'has-report':report}">
        <section v-if="report" class="activity rescue-checks">
          <div class="rescue-head">
            <h2>Contrôles</h2>
            <a href="#logs" data-icon="mdiTextBoxOutline">Journaux</a>
          </div>
          <div id="rescue-results" :class="{compact:!showAll}">
            <div v-for="group in groups" :key="group.title" class="rescue-group" :class="{'all-ok':group.keys.every(key=>outcome(key)==='ok')}">
              <h3>{{ group.title }}</h3>
              <div v-for="key in group.keys" :key="key" class="rescue-row" :class="checkClass(outcome(key))">
                <span aria-hidden="true" :data-icon="outcome(key)==='ok'?'mdiCheckCircleOutline':outcome(key)==='version'?'mdiInformationOutline':outcome(key)==='unknown'?'mdiMinusCircleOutline':'mdiAlertCircleOutline'"></span>
                <span>{{ names[key] }}</span>
                <span v-if="outcome(key)==='ok'" class="rescue-sr">OK</span>
                <span v-else class="pill" :class="{bad:outcome(key)==='error', warn:!['error','version'].includes(outcome(key))}">{{ checks[outcome(key)] }}</span>
              </div>
            </div>
          </div>
          <button v-if="results.includes('ok')" class="secondary rescue-more" aria-controls="rescue-results" :aria-expanded="showAll" @click="showAll=!showAll">
            {{ showAll?'Masquer les contrôles réussis':'Voir les '+results.length+' contrôles' }}
          </button>
        </section>
        <section class="activity rescue-repairs">
          <div class="rescue-head">
            <h2>Réparations</h2>
            <a href="#evenements" data-icon="mdiHistory">Historique des actions</a>
          </div>
          <div v-for="action in actions" :key="action" class="rescue-action" :class="{suggested:recommended===action}">
            <span class="symbol" :data-icon="tools[action].icon" aria-hidden="true"></span>
            <div>
              <h3>{{ tools[action].label }} <span v-if="recommended===action" class="pill">Recommandé</span></h3>
              <p :id="'rescue-help-'+action" :class="{blocked:blockedReason(action)}">{{ blockedReason(action) || actionInfo(action) }}</p>
            </div>
            <button :id="'rescue-'+action" :aria-label="tools[action].button+' · '+tools[action].label" :aria-describedby="'rescue-help-'+action"
              :class="{secondary:recommended!==action}" :disabled="disabled(action)" :data-icon="blockedReason(action)?'mdiLockOutline':undefined" @click="run(action)">
              {{ tools[action].button }}
            </button>
          </div>
        </section>
      </div>
      <details class="activity rescue-restore" @toggle="clearClosedRestore">
        <summary>
          <span class="symbol" data-icon="mdiBackupRestore" aria-hidden="true"></span>
          <span>
            <strong>Restaurer une sauvegarde locale</strong>
            <span>Remplace les fichiers et la base Jeedom. Les autres sauvegardes locales seront effacées.</span>
          </span>
          <span class="rescue-count">{{ backups.length===1?'1 archive':backups.length+' archives' }}</span>
          <span data-icon="mdiChevronDown" aria-hidden="true"></span>
        </summary>
        <div class="rescue-form">
          <p>Téléchargez d’abord les archives à conserver depuis <a href="#accueil">Accueil</a>.</p>
          <label for="rescue-backup">Sauvegarde à restaurer</label>
          <div>
            <select id="rescue-backup" v-model="selected" :disabled="busy || !backups.length">
              <option value="">{{ backups.length?'Choisir une archive':'Aucune archive disponible' }}</option>
              <option v-for="b in backups" :key="b.revision" :value="b.revision">{{ b.name }} · {{ memorySize(b.size) }}</option>
            </select>
            <button class="secondary" :disabled="busy" data-icon="mdiRefresh" @click="error=''; refresh++">Actualiser</button>
          </div>
          <template v-if="archive">
            <label for="rescue-confirm">Saisissez RESTAURER pour confirmer l’effacement</label>
            <div>
              <input id="rescue-confirm" v-model="typed" :disabled="busy" autocomplete="off">
              <button id="rescue-restore" class="secondary danger" :disabled="busy || typed!=='RESTAURER'" @click="run('restore')">Restaurer Jeedom</button>
            </div>
          </template>
        </div>
      </details>
    </template>
  </div>
</template>
<style>
#panel-depannage {container:rescue / inline-size}
#panel-depannage .activity {margin-top:0;min-width:0}
#panel-depannage button {white-space:normal;max-width:100%}
#panel-depannage a {color:inherit;text-underline-offset:3px;font-weight:700}
#panel-depannage .successful {color:var(--green);background:var(--soft);border-color:var(--line)}
#panel-depannage .rescue-summary {display:flex;align-items:center;gap:var(--space-5);flex-wrap:wrap;padding:var(--space-5) var(--space-6)}
.rescue-overview {flex:1 1 320px}
.rescue-overview h2 {margin:0;font-size:1.28em}
.rescue-overview p,.rescue-action p,.rescue-restore summary strong+span {margin:4px 0 0;color:var(--muted);font-size:.94em;line-height:1.45}
#panel-depannage .rescue-advice a {color:var(--green)}
.rescue-meta {display:flex;flex-wrap:wrap;gap:4px 18px;font-size:.86em;color:var(--muted);margin-top:10px;font-variant-numeric:tabular-nums}
.rescue-meta>*,.rescue-head a,.rescue-row>[data-icon],.rescue-restore [data-icon] {display:inline-flex;align-items:center;gap:6px}
.rescue-meter {width:82px;position:relative;display:grid;place-items:center;flex-shrink:0}
.rescue-meter svg {display:block;width:100%;height:auto}
.rescue-meter>div {position:absolute;font-size:1.55em;line-height:1;font-weight:900;letter-spacing:-.03em}
.rescue-meter small {font-size:.63em;font-weight:700;color:var(--muted);margin-left:2px}
.rescue-meter circle,.rescue-row>[data-icon],.rescue-action .blocked {color:var(--warn)}
.rescue-meter .ok,.rescue-meter .image-version {color:var(--brand)}
.rescue-image {display:flex;align-items:center;gap:8px 12px;flex-wrap:wrap;margin-top:12px;font-size:.92em;color:var(--muted)}
.rescue-row.image-version>[data-icon] {color:var(--chart-blue)}
.rescue-row.image-version .pill {background:var(--surface);color:var(--ink)}
.rescue-row.ok>[data-icon] {color:var(--green)}
.rescue-meter .unknown,.rescue-row.unknown>[data-icon] {color:var(--muted)}
.rescue-meter .error,.rescue-row.error>[data-icon] {color:var(--bad)}
.rescue-summary .rescue-start {width:54px;height:54px}
.rescue-summary .rescue-start::before {width:30px;height:30px}
.rescue-panels {display:grid;gap:var(--section-gap);margin-block:var(--section-gap)}
.rescue-panels.has-report {grid-template-columns:minmax(0, .8fr) minmax(0,1.35fr)}
#panel-depannage .rescue-panels .activity {padding:0 var(--space-5) var(--space-4)}
.rescue-head {display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:var(--space-2);min-height:54px;padding-block:var(--space-3);border-bottom:1px solid var(--line)}
.rescue-head h2 {margin:0;font-size:1.1em}
#panel-depannage .rescue-head a {font-size:.9em;text-decoration:none;color:var(--muted)}
#panel-depannage .rescue-head a:hover {color:var(--green);text-decoration:underline}
.rescue-group h3 {color:var(--muted);font:700 .78em/1.35 var(--font);letter-spacing:.08em;text-transform:uppercase;margin:16px 0 5px}
.rescue-row {display:flex;align-items:center;gap:10px;padding-block:4px;min-height:28px;font-size:.96em}
.rescue-row>[data-icon]::before {width:17px;height:17px;flex-basis:17px}
.rescue-row .pill {margin-left:auto;padding-block:2px}
.rescue-sr {position:absolute;overflow:hidden;clip-path:inset(50%);white-space:nowrap;width:1px;height:1px}
#panel-depannage .rescue-more {display:none;margin-top:12px;width:100%}
.rescue-repairs {display:flex;flex-direction:column}
.rescue-panels .rescue-action {display:grid;align-items:center;grid-template-columns:38px minmax(0,1fr) 120px;gap:var(--space-4);padding:16px 0;flex:1}
.rescue-action+.rescue-action {border-top:1px solid var(--line)}
.rescue-action:last-child {padding-bottom:0}
.rescue-action h3 {margin:0;font-size:1.02em;display:flex;align-items:center;gap:4px 10px;flex-wrap:wrap}
.rescue-action .symbol,.rescue-restore .symbol {width:38px;height:38px;background:var(--surface);color:var(--ink);border:0}
.rescue-action.suggested .symbol {color:var(--green);background:var(--soft)}
.rescue-action h3 .pill {font-size:.76em;padding:2px 7px}
#panel-depannage .rescue-restore {padding:0;overflow-wrap:anywhere}
.rescue-restore summary {display:flex;align-items:center;gap:var(--space-4);cursor:pointer;padding:var(--space-5);list-style:none;border-radius:var(--radius-card)}
.rescue-restore summary::-webkit-details-marker {display:none}
.rescue-restore summary .symbol {color:var(--bad);background:var(--bad-soft);flex:none;justify-content:center}
.rescue-restore summary strong {font:800 1.04em/1.4 var(--font-heading)}
.rescue-restore summary strong+span {display:block}
.rescue-restore summary:hover {background:var(--hover)}
.rescue-count {margin-left:auto;white-space:nowrap;color:var(--muted);font-size:.92em}
.rescue-restore summary>[data-icon]:last-child::before {height:22px;width:22px;flex-basis:22px}
.rescue-restore[open] summary>[data-icon]:last-child {transform:rotate(180deg)}
.rescue-form {padding:0 var(--space-5) var(--space-5);border-top:1px solid var(--line)}
.rescue-form label {display:block;font-weight:700;margin:14px 0 6px}
.rescue-form div {display:flex;gap:10px;flex-wrap:wrap}
.rescue-form select,.rescue-form input {flex:1 1 240px;min-width:0;max-width:min(100%,44rem);padding:6px 10px}
@container rescue (max-width:900px) {
  #panel-depannage .rescue-summary {padding:var(--space-4);gap:var(--space-4)}
  .rescue-summary .update-actions {justify-content:flex-start}
  .rescue-panels.has-report {grid-template-columns:1fr}
  .rescue-checks .compact :is(.all-ok,.rescue-row.ok) {display:none}
  #panel-depannage .rescue-more {display:flex}
}
@container rescue (max-width:600px) {
  #panel-depannage .rescue-panels .activity {padding-inline:var(--space-4)}
  #panel-depannage .rescue-summary {display:grid;grid-template-columns:auto 1fr;gap:12px}
  .rescue-overview h2 {font-size:1.1em}
  .rescue-overview:has(.rescue-image) {display:contents}
  .rescue-summary:has(.rescue-image) .rescue-meter {grid-row:1/3}
  .rescue-summary:has(.rescue-image) :is(.rescue-meta,.rescue-image) {grid-column:1/-1;margin-top:0}
  .rescue-image button {width:100%}
  .rescue-meter {width:64px;font-size:.82em}
  .rescue-summary .update-actions {grid-column:1/-1}
  .rescue-summary .update-actions button {flex:1 1 auto;padding-inline:10px}
  .rescue-panels .rescue-action {grid-template-columns:32px minmax(0,1fr);gap:8px 10px;align-items:start}
  .rescue-action .symbol {width:32px;height:32px}
  .rescue-action>button {grid-column:2;justify-self:start;min-width:114px}
  .rescue-restore summary {align-items:start;gap:10px;padding:var(--space-4)}
  .rescue-count {display:none}
  .rescue-form {padding-inline:var(--space-4)}
  .rescue-form button {flex:auto}
}
</style>
