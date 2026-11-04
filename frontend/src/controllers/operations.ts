import type * as API from '../types/api';
import {element as el} from './dom';
import {setText, setChildren, cancelContentUpdate} from './content';
import {date, logTimeFormatter, number, numberFormatters, memorySize, trafficRate} from '../composables/format';
import {session} from '../composables/session';
import {request, post} from '../composables/api';
import {navigation} from '../composables/navigation';
import {confirmAction, notify} from '../composables/feedback';

export function mountOperations() {
'use strict';
type Control = HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement;
type PortControls = Record<string, HTMLInputElement | HTMLSelectElement>;
type PortGroup = {container: API.DeployServiceContainer; list: HTMLDivElement; add: HTMLButtonElement; rows: Map<HTMLElement, PortControls>};
type ParameterFields = Map<string, HTMLInputElement | HTMLSelectElement>;
type ServiceCard = ReturnType<typeof serviceCardFrame> & {info?: HTMLButtonElement; imageCheck?: HTMLParagraphElement};
type ExternalCard = ServiceCard & {origin: HTMLParagraphElement; controls: HTMLDivElement; reason: HTMLParagraphElement};
type ExternalGroup = ServiceCard & {controls: HTMLDivElement; reason: HTMLParagraphElement; list: HTMLDivElement; toggle: HTMLButtonElement};
type MemberCard = ServiceCard & {row: HTMLElement; logs: HTMLButtonElement; history: HTMLUListElement; web: HTMLAnchorElement};
type CatalogCard = ServiceCard & {members: Map<string, MemberCard>; buttons: Map<string, HTMLButtonElement>; fields: ParameterFields; ports: ReturnType<typeof portFields>; versionInputs: Map<string, HTMLInputElement>; save: HTMLButtonElement; signature: string; loaded: boolean};
type ServicePresentation = {name: string; status: string; id?: string; container_id?: string; observation_busy?: boolean; pending_image?: string; image?: string; pinned_image?: string; ports?: string | Record<string, API.DeployServicePort[]>; resources?: Partial<API.DockerResources> | null; disk?: API.DeployDiskResources | null; error?: string};
type EnvironmentField = {input: HTMLTextAreaElement; button: HTMLButtonElement; error: HTMLParagraphElement; index: number; name: string; revealed?: boolean};
type PolicySummary = {node: HTMLDivElement; detail: HTMLParagraphElement; button: HTMLButtonElement; key: string; name: string; policy?: API.DeployImageUpdatePolicy};
type MetricPoint = {at: string} & Partial<API.MetricsValues & API.MetricsTrafficValues>;
type MetricKey = keyof API.MetricsValues | keyof API.MetricsTrafficValues;
type MetricSeries = {key: MetricKey; color: string; dashed?: boolean; format?: (value: number) => string};
// Number.isFinite alone does not narrow nullable samples in TypeScript.
const isFiniteNumber = (value: unknown): value is number => Number.isFinite(value);
let csrf = '';
let refreshing = false;
let loadedVersion = '';
let postingUpdate = false;
let postingCheck = false;
let postingInstall = false;
let postingAction = false;
let updateBusy = false;
let activeTab = navigation.active.value;
let hotspotEditing = false;
let hotspotPasswordRequest: AbortController | null = null, hotspotPasswordProfile = '', hotspotPasswordGeneration = 0;
let cellularReport: API.CellularReport | null = null, cellularBusy = false, cellularInitialized = false;
let logsTimer: ReturnType<typeof setTimeout> | null = null;
let logsRequest: AbortController | null = null;
let logsExportRequest: AbortController | null = null;
let logsGeneration = 0;
let logsFollow = true;
let logsLoaded = false;
let historyBusy = false;
let metricData: API.MetricsHistory | null = null, metricRequest: AbortController | null = null, metricCheckedAt = 0;
let metricIndex = -1;
let resetState: API.DeployState | null = null;
let passwordAccounts: API.Accounts | null = null;
let passwordLoading = false;
let passwordBusy = false;
let passwordAvailable = false;
let passwordBlocked = true;
let passwordRequest: AbortController | null = null;
let passwordGeneration = 0;
let storageReport: API.DeployStorageReport | null = null;
let storageLoading = false;
let storageLoaded = false;
let storageTask = '';
let storageStatus: API.WebStatus | null = null;
function pendingUpdate() { try { const p = JSON.parse((sessionStorage.getItem('jeego-update'))!); return p && Date.now() - p.time < 10 * 60 * 1000 ? p : null; } catch { return null; } }
function rememberUpdate(id: string) { try { sessionStorage.setItem('jeego-update', JSON.stringify({id, time:Date.now()})); } catch { /* Progress also comes from the server. */ } }
function forgetUpdate() { try { sessionStorage.removeItem('jeego-update'); } catch { /* Storage may be disabled. */ } }
const labels: Record<string, string> = { running: 'En cours', succeeded: 'Terminée', failed: 'Échec', interrupted: 'Interrompue' };
const kinds: Record<string, string> = { diagnostic: 'Diagnostic de la machine', 'install-service': 'Installation du service', 'install-full':'Installation de Jeedom', 'docker-install':'Installation de Docker', 'self-update': 'Mise à jour de Jeego', 'self-update-check': 'Contrôle automatique de Jeego' };
kinds['api-boot-rotate']='Renouvellement de l’accès Jeedom';
kinds['jeedom-password'] = 'Réinitialisation d’un mot de passe Jeedom';
Object.assign(kinds, {'images-clean':'Nettoyage des images inutilisées','image-revert':'Retour à une image Jeedom précédente','image-check':'Vérification de l’image','image-update':'Remplacement de l’image','host-check':'Vérification des paquets hôte','host-update':'Mise à jour des paquets hôte','jeedom-start':'Démarrage de Jeedom','jeedom-stop':'Arrêt de Jeedom','jeedom-restart':'Redémarrage de Jeedom','jeedom-mode':'Mode de supervision','jeedom-retry':'Nouvelle tentative','jeedom-recover':'Récupération de Jeedom','jeedom-reset':'Réinitialisation de Jeedom','network-change':'Configuration réseau','network-recovery':'Rétablissement du réseau','network-scan':'Recherche Wi-Fi','jeedom-boot':'Démarrage après reboot','jeedom-docker-start':'Démarrage de Docker'});
function pill(id: string, text: string | undefined, level = '') { setText(el(id), text); el(id).className = 'pill ' + level; }
function actionPending() { return postingAction || postingInstall || postingUpdate || updateBusy || passwordBusy || networkBusy || cellularBusy; }
function operationBusy(s: Partial<API.WebStatus>) { return !!s.power || actionPending() || (s.tasks || []).some(t => t.status === 'running'); }
async function runAction(path: string, body: object, errorID: string) {
  if (actionPending()) return;
  postingAction = true;
  for (const id of ['services-add-open','service-type','service-version','service-install','password-open','storage-refresh','storage-clean','image-version','image-select','hostname-input','hostname-save','host-reboot','host-poweroff','time-save','time-sync','time-setup','reset-open','images-check','image-check','image-update','image-force','host-check','host-update','eeprom-check','eeprom-update','docker-install','docker-start','instance-mode','mode-resume','instance-start','instance-stop','instance-restart','instance-retry','install-full','update-check','update-install','update-automatic']) el<Control>(id).disabled = true;
  for (const button of document.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('.service-actions button:not(.service-members-toggle), .image-history button, .image-auto-summary button, #image-policy-form input, #image-policy-save')) button.disabled = true;
  el(errorID).hidden = true;
  let failure;
  try { await post(path, body); notify('Demande prise en compte.'); }
  catch (caught) { const error = caught as Error & {status?: number; code?: string}; failure = error; }
  finally { postingAction = false; await refresh(); }
  if (failure) { setText(el(errorID), failure.message); delete el(errorID).dataset.observation; el(errorID).hidden = false; }
  return !failure;
}
function renderUpdate(s: API.WebStatus) {
  const u = s.self_update || {enabled:false, reason:'Mise à jour web indisponible sur cette version.'};
  const automatic = u.automatic;
  const worker = u.worker;
  updateBusy = !!worker && ['starting','running'].includes(worker.status);
  const busy = operationBusy(s);
  el('update-automatic').checked = !!automatic?.enabled;
  el('update-automatic').disabled = !automatic || !u.enabled || s.observation || busy || postingCheck || u.state === 'checking';
  let automaticText = automatic ? automatic.reason || (automatic.enabled ? 'Activées.' : 'Désactivées.') : 'Indisponibles.';
  if (automatic?.enabled && !automatic.reason && automatic.next_check_at) automaticText += ' Prochaine vérification : ' + date(automatic.next_check_at) + '.';
  if (automatic?.last_check_at) automaticText += ' Dernier contrôle : ' + date(automatic.last_check_at) + '.';
  if (automatic?.message) automaticText += ' ' + automatic.message;
  if (automatic?.blocked_versions?.length) automaticText += ' Versions bloquées : ' + automatic.blocked_versions.join(', ') + '. Installation manuelle possible.';
  setText(el('update-automatic-status'), automaticText);
  setText(el('update-automatic-error'), automatic?.error || ''); el('update-automatic-error').hidden = !automatic?.error;
  if (!postingCheck) el('update-channel').value = u.channel || 'stable';
  el('update-channel').disabled = !u.enabled || s.observation || busy || postingCheck || u.state === 'checking';
  el('update-check').disabled = !u.enabled || s.observation || busy || postingCheck || u.state === 'checking';
  setText(el('update-check'), u.state === 'checking' ? 'Recherche…' : 'Rechercher');
  el('update-install').hidden = u.state !== 'available' && !updateBusy && !postingUpdate;
  el('update-install').disabled = !u.enabled || s.observation || busy || postingCheck || u.state !== 'available';
  setText(el('update-install'), updateBusy || postingUpdate ? 'Mise à jour en cours…' : 'Mettre à jour Jeego');
  el('update-install').dataset.version = u.result?.latest || '';
  el('update-install').dataset.channel = u.channel || 'stable';
  let text = '';
  if (!u.enabled) text = u.reason || '';
  else if (u.state === 'checking') text = 'Recherche de la dernière version publiée…';
  else if (u.state === 'current') text = 'Jeego est à jour.';
  else if (worker?.status === 'succeeded') text = 'Opération terminée.';
  if (u.enabled && u.state === 'available') {
    const link = document.createElement('a');
    link.textContent = u.result.latest;
    link.href = 'https://github.com/jeedom/jeego/releases/tag/v' + encodeURIComponent(u.result.latest);
    link.target = '_blank'; link.rel = 'noopener noreferrer';
    link.title = 'Voir le changelog de cette version (nouvel onglet)';
    setChildren(el('update-message'), [document.createTextNode('Version '), link, document.createTextNode(' disponible.')]);
  } else setText(el('update-message'), text);
  el('update-message').hidden = !(u.enabled && u.state === 'available') && !text;
  const error = u.error || (worker?.status === 'failed' ? worker.error : '');
  setText(el('update-error'), error || ''); el('update-error').hidden = !error;
  el('update-progress').hidden = !updateBusy && !postingUpdate;
  if (updateBusy) {
    rememberUpdate(worker!.id);
    const task = (s.tasks || []).find(t => t.kind === 'self-update' && new Date(t.started_at) >= new Date(worker!.started_at));
    setText(el('update-step'), task?.step || 'Préparation de la mise à jour…');
  } else if (worker && ['succeeded','failed'].includes(worker.status)) forgetUpdate();
}
function renderInstallation(s: API.WebStatus) {
  const i = s.installation || {enabled:false,reason:'Installation indisponible sur cette version.'};
  el('core-version-row').hidden = !i.state;
  setText(el('core-version'), i.core_version || 'Indisponible');
  el('core-version').title = i.core_version_error || '';
  const running = (s.tasks || []).find(t => t.kind === 'install-full' && t.status === 'running');
  const busy = operationBusy(s);
  renderBackups(s, busy);
  const dockerReady = s.host.docker.state === 'available';
  el('install-docker-link').hidden = dockerReady;
  el('install-full').hidden = !dockerReady;
  el('install-full').disabled = !dockerReady || !i.enabled || s.observation || busy || !!i.state?.image_change || !!i.state?.host_change || !!i.state?.reset;
  const ready = i.state?.phase === 'ready';
  setText(el('install-full'), running || postingInstall ? 'Installation en cours…' : ready ? 'Vérifier l’installation' : i.state ? 'Reprendre l’installation' : 'Installer Jeedom');
  el('install-full').className = ready ? 'secondary' : '';
  const states: Record<string, string> = {'not-installed':'Non installé', running:'Conteneur actif', exited:'Arrêté', created:'Créé', missing:'Conteneur absent', unavailable:'Docker inaccessible', conflict:'À vérifier'};
  const healthy = i.container_status === 'running' && i.health === 'healthy';
  const instanceLabels: Record<string, string> = {absent:'Non installé',stopped:'Arrêté',starting:'Démarrage en cours',healthy:'Jeedom disponible',degraded:'Santé dégradée',error:'À vérifier'};
  pill('install-state', instanceLabels[i.instance_status] || (healthy ? 'Jeedom disponible' : states[i.container_status] || 'À vérifier'), healthy ? '' : 'warn');
  const dockerMessage = s.host.docker.state === 'absent' ? 'Installez d’abord Docker depuis Services.' : 'Docker est indisponible. Ouvrez Services pour le démarrer ou vérifier son installation.';
  setText(el('install-message'), running?.step || (postingInstall ? 'Préparation de l’installation…' : !i.enabled ? i.reason || i.error : !dockerReady ? dockerMessage : healthy ? 'Jeedom est disponible.' : i.state ? 'Jeedom est installé. Vous pouvez vérifier ou reprendre l’installation.' : 'Prêt à installer Jeedom sur cette machine.'));
  el('install-message').hidden = dockerReady && ready && i.enabled && !running && !postingInstall;
  setText(el('install-image'), i.state?.pinned_image || i.settings?.image || '');
  const error = i.error || '';
  setText(el('install-error'), error); el('install-error').hidden = !error;
  updateContainerInfoButton(el('jeedom-info'),['missing','not-installed'].includes(i.container_status) ? '' : i.state?.container_id,'Jeedom');
  el('jeedom-link').hidden = !healthy;
  if (healthy) { const target = new URL(window.location.href); target.protocol = 'http:'; target.port = '80'; target.pathname = '/'; target.search = ''; target.hash = ''; el('jeedom-link').href = target.href; }
  renderSupervision(s, i, busy);
  renderResources(i, ready);
}

function renderResources(i: API.DeployReport, ready: boolean) {
  const r = i.resources;
  const running = i.container_status === 'running';
  const cpu = running && typeof r?.cpu_percent === 'number' && isFiniteNumber(r.cpu_percent);
  const memory = running && typeof r?.memory_bytes === 'number' && isFiniteNumber(r.memory_bytes);
  el('instance-resources').hidden = !ready;
  setText(el('instance-cpu'), cpu ? number(r.cpu_percent!) + ' %' : '—');
  setText(el('instance-memory'), memory ? memorySize(r.memory_bytes!) : '—');
  const disk = diskAvailable(i.disk);
  setText(el('instance-disk'), disk ? memorySize(i.disk!.bytes) : '—');
  setText(el('disk-detail'), disk ? 'Fichiers et base de données' : 'Mesure indisponible');
  el('instance-disk').title = disk ? 'Mesuré le ' + date(i.disk!.sampled_at) + ' · Hors images et journaux Docker' : '';
  const unavailable = ['exited','created'].includes(i.container_status) ? 'Jeedom est arrêté' : 'Mesure indisponible';
  setText(el('cpu-detail'), cpu ? '' : unavailable); el('cpu-detail').hidden = cpu;
  const hasLimit = memory && r.memory_limit_bytes > 0;
  const hasPercent = memory && typeof r.memory_percent === 'number' && isFiniteNumber(r.memory_percent);
  setText(el('memory-percent'), hasPercent ? number(r.memory_percent!) + ' %' : '');
  setText(el('memory-detail'), memory ? hasLimit ? 'sur ' + memorySize(r.memory_limit_bytes) : 'Cache récupérable déduit' : unavailable);
  setText(el('resource-sampled-at'), r?.sampled_at && new Date(r.sampled_at).getFullYear() > 2000 ? date(r.sampled_at) : 'Non disponible');
  setText(el('resources-error'), i.resources_error || '');
  el('resources-error').hidden = !ready || !i.resources_error;
}
function renderSupervision(s: API.WebStatus, i: API.DeployReport, busy: boolean) {
  const state = i.state;
  const ready = state?.phase === 'ready';
  const recovery: Partial<API.DeployRecovery> = state?.recovery || {};
  el('instance-controls').hidden = !ready;
  el('instance-details').hidden = !i.state;
  el('install-hint').hidden = ready;
  const disabled = !ready || !i.enabled || s.observation || busy || !!state?.image_change || !!state?.host_change || !!state?.reset || ['conflict','missing'].includes(i.container_status);
  const engineUnavailable = i.container_status === 'unavailable';
  if (!postingAction) el('instance-mode').value = state?.mode || 'auto';
  el('instance-mode').disabled = disabled;
  setText(el('mode-description'), ({auto:'Jeego relance Jeedom en cas de panne.',manual:'Vous démarrez et relancez Jeedom.',maintenance:'Les relances automatiques sont suspendues.'} as Record<string, string>)[state?.mode!] || ''); el('mode-description').hidden = !ready;
  el('mode-resume').hidden = state?.mode !== 'maintenance' || !state?.previous_mode;
  el('mode-resume').disabled = disabled;
  for (const action of ['start','stop','restart','retry']) el<Control>('instance-'+action).disabled = disabled;
  el('instance-start').disabled = disabled || engineUnavailable;
  el('instance-restart').disabled = disabled || engineUnavailable;
  el('instance-retry').disabled = disabled || engineUnavailable || state?.mode !== 'auto' || state?.desired !== 'running';
  const stopped = ['exited','created'].includes(i.container_status);
  el('instance-start').hidden = i.container_status === 'running' && !recovery.suspended;
  el('instance-stop').hidden = stopped && !state?.pending_stop;
  el('instance-restart').disabled = disabled || engineUnavailable || stopped;
  el('instance-retry').hidden = !recovery.suspended && !(recovery.attempts! > 0) && !['degraded','error'].includes(i.instance_status);
  setText(el('desired-state'), state?.desired === 'running' ? 'démarré' : 'arrêté');
  const recoveryTask=(s.tasks || []).find(t=>['jeedom-recover','jeedom-boot','api-boot-rotate','jeedom-start','jeedom-restart','jeedom-retry'].includes(t.kind));
  const failure=['failed','interrupted'].includes(recoveryTask?.status!)&&i.instance_status!=='healthy'?recoveryTask!.error:'';
  const mismatch = state?.desired === 'running' && ['stopped','degraded','error'].includes(i.instance_status);
  setText(el('recovery-message'), i.supervision_error || failure || recovery.reason || (mismatch ? 'Jeedom doit être démarré. Vérification de la relance en cours…' : 'Surveillance de Jeedom en cours.'));
  el('recovery-message').className = recovery.suspended || i.supervision_error || failure ? 'notice error' : 'muted';
  el('recovery-message').hidden = !i.supervision_error && !mismatch && !recovery.suspended && !(recovery.attempts! > 0) && !['degraded','error'].includes(i.instance_status);
  setText(el('instance-health'), (i.container_status || 'inconnu') + ' / ' + (i.health || 'non disponible'));
  setText(el('recovery-attempts'), (recovery.attempts || 0) + ' / 3' + (recovery.suspended ? ' · suspendues' : ''));
  const next = new Date(recovery.next_attempt || 0);
  setText(el('recovery-next'), next.getTime() > Date.now() ? date(next) : 'Après vérification de la panne');
  setText(el('recovery-result'), recovery.last_result || 'Aucune tentative');
}

function renderDocker(s: API.WebStatus) {
  const docker = s.host.docker;
  const ready = docker.state === 'available';
  const task = (s.tasks || []).find(t => ['docker-install','jeedom-docker-start'].includes(t.kind));
  const running = task?.status === 'running';
  const awaiting = !ready && task?.status === 'succeeded' && new Date(task.finished_at!) > new Date(s.host.checked_at);
  const disabled = !s.installation?.enabled || s.observation || operationBusy(s) || awaiting;
  pill('docker-state', ({available:'Accessible',absent:'Non détecté',unavailable:'Indisponible',error:'À vérifier'} as Record<string, string>)[docker.state] || 'À vérifier', ready ? '' : 'warn');
  setText(el('docker-version'), docker.version ? 'Version ' + docker.version : 'Moteur local');
  setText(el('docker-detail'), running ? task.step : awaiting ? 'Docker est prêt. Actualisation de son état…' : docker.detail);
  el('docker-detail').hidden = ready && !running;
  el('docker-install').hidden = ready;
  el('docker-install').disabled = disabled || ready;
  setText(el('docker-install'), running && task.kind === 'docker-install' ? 'Installation en cours…' : docker.state === 'absent' ? 'Installer Docker' : 'Vérifier l’installation Docker');
  el('docker-start').hidden = ready || docker.state === 'absent';
  el('docker-start').disabled = disabled || ready || docker.state === 'absent';
  if (ready || running) el('docker-error').hidden = true;
  else if (['failed','interrupted'].includes(task?.status!)) {
    setText(el('docker-error'), task!.error || 'Installation Docker interrompue. Relancez sa vérification.');
    el('docker-error').hidden = false;
  }
}
function renderTasks(tasks: API.TasksTask[]) {
  const container = el('tasks');
  const opened = new Set([...container.querySelectorAll<HTMLElement>('details[open]')].map(item => item.dataset.id));
  const rows = [];
  if (!tasks.length) { const p = document.createElement('p'); p.className = 'empty'; p.textContent = 'Aucune opération pour le moment.'; rows.push(p); }
  for (const task of tasks) {
    const row = document.createElement('details'); row.className = 'task'; row.dataset.id = task.id; row.open = opened.has(task.id) || task.status === 'running';
    const summary = document.createElement('summary');
    const title = document.createElement('strong'); title.textContent = kinds[task.kind] || task.kind;
    const time = document.createElement('time'); time.dateTime = task.started_at; time.textContent = date(task.started_at);
    const badge = document.createElement('span'); badge.className = 'pill ' + (task.status === 'failed' || task.status === 'interrupted' ? 'bad' : ''); badge.textContent = labels[task.status] || task.status;
    summary.append(title, time, badge);
    const log = document.createElement('pre'); log.textContent = [...task.logs, task.error || ''].filter(Boolean).join('\n') || task.step;
    row.append(summary, log); rows.push(row);
  }
  setChildren(container, rows);
}
async function refresh() {
  if (refreshing || document.hidden || !session.authenticated) return;
  refreshing = true;
  try {
    const s = await request<API.WebStatus>('/api/v1/status');
    if (document.hidden || !session.authenticated) return;
    if (loadedVersion && loadedVersion !== s.version) { window.location.reload(); return; }
    loadedVersion = s.version;
    el('error').hidden = true;
    setText(el('version'), s.version);
    setText(el('machine-type'), s.host.machine_type || 'DIY');
    setText(el('hostname'), s.host.name || 'Machine locale');
    pill('manager-state', s.observation ? 'Observation seule' : 'En ligne', s.observation ? 'warn' : '');
    renderDocker(s);
    setText(el('distribution'), s.host.distribution || 'Distribution inconnue');
    setText(el('architecture'), (s.host.architecture === 'amd64' ? 'x64 / amd64' : s.host.architecture) + ' · ' + (s.host.systemd ? 'systemd actif' : 'systemd non détecté'));
    setText(el('reboot'), (s.host.reboot_required || s.eeprom?.reboot_required) ? 'Oui' : 'Non détecté');
    setText(el('warnings'), (s.warnings || []).join('\n')); el('warnings').hidden = !s.warnings?.length;
    renderOperation(s.tasks || []);
    renderUpdate(s);
    renderInstallation(s);
    renderMaintenance(s);
    renderReset(s);
    renderPasswords(s);
    renderHost(s.host);
    renderHostControls(s);
    networkOnline = true;
    renderNetwork(s);
    renderCellular(s);
    renderServices(s);
    renderContainerImageUpdates(s);
    renderStorage(s);
    if (activeTab === 'evenements') await refreshHistory(s);
    if (activeTab === 'historique') refreshMetrics();
    setText(el('updated'), 'Dernier relevé : ' + date(s.host.checked_at));
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    const restarting = updateBusy || postingUpdate || pendingUpdate();
    stopBackups();
    backupsBlocked = true;
    el('backups-refresh').disabled = true;
    el('backups-error').hidden = true;
    setChildren(el('backups-list'));
    setText(el('backups-message'), 'Sauvegardes indisponibles tant que la connexion au gestionnaire est interrompue.');
    backupsCheckedAt = 0;
    networkOnline = false;
    passwordAvailable = false; passwordBlocked = true;
    el('password-open').disabled = true; passwordControls();
    clockSample = null; setText(el('host-clock'), 'Connexion interrompue');
    if (hostPowerPending) { setText(el('power-message'), hostPowerPending === 'poweroff' ? 'Arrêt de l’hôte demandé. Rallumez la machine pour retrouver Jeego.' : 'Redémarrage de l’hôte demandé. Reconnexion automatique…'); }
    if (networkPending) { for (const input of document.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('#network-form input, #network-form select, #network-form button, #wifi-panel input, #wifi-panel select, #wifi-panel button')) input.disabled = true; el('network-confirm').disabled = true; }
    el('update-check').disabled = true; el('update-channel').disabled = true; el('update-install').disabled = true; el('install-full').disabled = true;
    for (const id of ['services-add-open','service-type','service-version','service-install','storage-refresh','storage-clean','image-version','image-select','hostname-input','hostname-save','host-reboot','host-poweroff','time-save','time-sync','time-setup','reset-open','images-check','image-check','image-update','image-force','host-check','host-update','eeprom-check','eeprom-update','docker-install','docker-start','instance-mode','mode-resume','instance-start','instance-stop','instance-restart','instance-retry']) el<Control>(id).disabled = true;
    for (const button of document.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('.image-history button, #docker-services button:not(.service-members-toggle), .image-auto-summary button, #image-policy-form input, #image-policy-save')) button.disabled = true;
    if (hostPowerPending) {
      el('error').hidden = true; pill('manager-state', hostPowerPending === 'poweroff' ? 'Arrêt de l’hôte…' : 'Redémarrage de l’hôte…', 'warn');
    } else if (restarting) {
      el('error').hidden = true; pill('manager-state','Reconnexion…','warn');
      el('update-progress').hidden = false; setText(el('update-step'), 'Jeego redémarre. Reconnexion automatique…');
    } else { setText(el('error'), 'Connexion à Jeego impossible : ' + error.message); el('error').hidden = false; pill('manager-state','Connexion perdue','bad'); }
  }
  finally { refreshing = false; }
}
el('install-full').addEventListener('click', async () => {
  if (postingInstall || postingUpdate || updateBusy) return;
  if (hostStatus?.host?.docker?.state !== 'available') { selectTab('services'); window.location.hash = 'services'; return; }
  postingInstall = true; el('install-full').disabled = true; el('update-check').disabled = true;
  el('install-error').hidden = true;
  try { await post('/api/v1/install/full', resetState ? {} : {version:el('image-version').value.trim()}); }
  catch (caught) { const error = caught as Error & {status?: number; code?: string}; setText(el('install-error'), error.message); el('install-error').hidden = false; }
  finally { postingInstall = false; await refresh(); }
});
function instanceAction(action: string, mode?: string) {
  return runAction('/api/v1/instance/'+action, mode ? {mode} : {}, 'instance-error');
}
for (const action of ['start','stop','restart','retry']) el('instance-'+action).addEventListener('click', () => instanceAction(action));
el('instance-mode').addEventListener('change', () => instanceAction('mode',el('instance-mode').value));
el('mode-resume').addEventListener('click', () => instanceAction('mode','resume'));
el('docker-install').addEventListener('click', () => runAction('/api/v1/docker/install', {}, 'docker-error'));
el('docker-start').addEventListener('click', () => runAction('/api/v1/instance/docker-start', {}, 'docker-error'));
async function checkUpdates() {
  if (postingCheck || postingUpdate || updateBusy) return;
  const channel = el('update-channel').value;
  postingCheck = true;
  el('update-check').disabled = true; el('update-channel').disabled = true; el('update-install').hidden = true; el('update-error').hidden = true;
  let failure;
  try { await post('/api/v1/update/check', {channel}); }
  catch (caught) { const error = caught as Error & {status?: number; code?: string}; failure = error; }
  finally { postingCheck = false; await refresh(); }
  if (failure) { setText(el('update-error'), failure.message); el('update-error').hidden = false; }
}
el('update-check').addEventListener('click', checkUpdates);
el('update-channel').addEventListener('change', checkUpdates);
el('update-automatic').addEventListener('change', async () => {
  await runAction('/api/v1/update/automatic', {enabled: el('update-automatic').checked}, 'update-automatic-error');
});
el('update-install').addEventListener('click', async () => {
  const version = el('update-install').dataset.version;
  const channel = el('update-install').dataset.channel;
  if (!version || postingUpdate || postingCheck || updateBusy) return;
  postingUpdate = true; el('update-install').disabled = true; el('update-check').disabled = true;
  el('update-progress').hidden = false; setText(el('update-step'), 'Préparation de la mise à jour…');
  try { const result = await post('/api/v1/update', {version, channel}); rememberUpdate(result.id); }
  catch (caught) { const error = caught as Error & {status?: number; code?: string}; setText(el('update-error'), error.message + ' Vérifiez l’état et les événements avant de réessayer.'); el('update-error').hidden = false; }
  finally { postingUpdate = false; await refresh(); }
});

function renderImageHistory(id: string, history: API.DeployPreviousImage[] | undefined, disabled: boolean) {
  const rows = (history || []).map(image => {
    const row = document.createElement('li');
    const identity = document.createElement('div');
    const reference = document.createElement('strong'); reference.textContent = image.reference.includes('@') ? 'Image par digest' : image.reference.slice(image.reference.lastIndexOf('/') + 1);
    const digest = document.createElement('span'); digest.className = 'image-reference hint'; digest.textContent = image.pinned_image;
    identity.append(reference, digest);
    const button = document.createElement('button'); button.type = 'button'; button.className = 'secondary';
    button.textContent = 'Revenir à cette image'; button.dataset.icon = 'undo'; button.dataset.image = image.pinned_image; button.disabled = disabled;
    button.setAttribute('aria-label', 'Revenir à ' + image.reference + ' · ' + image.pinned_image);
    row.append(identity, button); return row;
  });
  if (!rows.length) { const row = document.createElement('li'); row.className = 'hint'; row.textContent = 'Aucune image précédente.'; rows.push(row); }
  setChildren(el(id + '-history'), rows);
  for (const button of el(id + '-history').querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('button')) button.disabled = disabled;
}
for (const id of ['image']) el(id + '-history').addEventListener('click', async event => {
  const button = (event.target as Element).closest<HTMLButtonElement>('button[data-image]');
  if (!button || button.disabled || actionPending()) return;
  const target = button.dataset.image;
  openImageTransition('/api/v1/image/revert', {image:target});
});

let imageTransition: {path: string; body: Partial<API.DeployImageTransitionRequest> & {version?: string; image?: string; force?: boolean}} | null = null;
function describeImageTransition() {
  const strategy = el('image-transition-strategy').value;
  setText(el('image-transition-description'), {
    direct:'Le conteneur est remplacé en conservant les fichiers et la base de données actuels, sans créer de sauvegarde.',
    backup:'Une sauvegarde Jeedom est créée, puis le conteneur est remplacé en conservant les fichiers et la base de données actuels. Si la sauvegarde échoue, le changement est bloqué.',
    restore:'Une sauvegarde Jeedom est mise à l’abri, puis tous les fichiers Jeedom et la base de données sont effacés. La nouvelle image est installée et la sauvegarde est restaurée. Les anciennes sauvegardes locales seront supprimées. Les dépendances des plugins peuvent nécessiter une réinstallation.'
  }[strategy]);
}
function openImageTransition(path: string, body: Partial<API.DeployImageTransitionRequest> & {version?: string; image?: string; force?: boolean}) {
  if (actionPending() || el('image-transition-dialog').open) return;
  const state = hostStatus?.installation?.state;
  imageTransition = {path,body:{...body,instance_id:state?.id || ''}};
  el('image-transition-strategy').value = 'backup';
  setText(el('image-transition-target'), body.version || body.image || state?.settings?.image || 'Image configurée');
  describeImageTransition();
  el('image-transition-dialog').showModal();
}
el('image-transition-strategy').addEventListener('change', describeImageTransition);
el('image-transition-cancel').addEventListener('click', () => el('image-transition-dialog').close());
el('image-transition-dialog').addEventListener('close', () => { imageTransition = null; });
window.addEventListener('jeego-auth', () => { el('image-transition-dialog').close(); imageTransition = null; });
el('image-transition-form').addEventListener('submit', async event => {
  event.preventDefault();
  if (!imageTransition || actionPending()) return;
  const {path,body} = imageTransition;
  const strategy = el('image-transition-strategy').value;
  imageTransition = null;
  el('image-transition-dialog').close();
  if (await runAction(path,{...body,strategy,confirm:true},'image-error')) {
    if (body.version && el('image-version').value.trim() === body.version) el('image-version').value = '';
  }
});

function renderMaintenance(s: API.WebStatus) {
  renderEEPROM(s);
  const state = s.installation?.state;
  const image = s.image_update;
  const host = s.host_update;
  const pendingImage = state?.image_change;
  const pendingHost = state?.host_change;
  const pendingReset = state?.reset;
  const busy = operationBusy(s);
  const disabled = busy || s.observation || !s.installation?.enabled || !!pendingReset;
  const ready = state?.phase === 'ready';
  const reference = state?.settings?.image || s.installation?.settings?.image || '';
  setText(el('image-reference'), reference || 'Image par défaut');
  setText(el('image-repository'), reference.split('@')[0].replace(/:[^/:]+$/, '') || 'ghcr.io/jeedom/core');
  el('image-version').disabled = disabled || s.host.docker.state !== 'available' || !!pendingImage || !!pendingHost || (!!state && !ready);
  el('image-select').disabled = disabled || !ready || !!pendingImage || !!pendingHost || !el('image-version').value.trim();
  el('image-select').hidden = !ready;
  el('image-check').disabled = disabled || !ready || !!pendingImage || !!pendingHost;
  el('image-update').disabled = disabled || !ready || !!pendingHost || (!pendingImage && image?.status !== 'available');
  el('image-force').disabled = disabled || !ready || !!pendingImage || !!pendingHost;
  renderImageHistory('image', state?.image_history, disabled || !ready || !!pendingImage || !!pendingHost);
  setText(el('image-update'), pendingImage ? 'Reprendre le remplacement' : 'Mettre à jour l’image');
  el('host-check').disabled = disabled || !!pendingImage;
  el('host-update').disabled = disabled || !!pendingImage || !!s.eeprom?.plan || !!s.eeprom?.reboot_required || (!pendingHost && host?.status !== 'available');
  setText(el('host-update'), pendingHost ? 'Reprendre la maintenance' : 'Mettre à jour le système');
  const imageTask = (s.tasks || []).find(t => t.kind.startsWith('image-') && t.status === 'running');
  const hostTask = (s.tasks || []).find(t => ['host-check','host-update'].includes(t.kind) && t.status === 'running');
  setText(el('image-message'), imageTask?.step || (pendingImage ? 'Mise à jour interrompue. Reprenez-la pour réactiver les relances automatiques.' : ({current:'Image à jour.',available:'Mise à jour d’image disponible.',stale:'Vérification à actualiser.',unknown:'Vérification impossible.'} as Record<string, string>)[image?.status!] || 'Aucun contrôle effectué.'));
  setText(el('image-platform'), image?.platform || 'linux/' + (s.host.architecture || 'inconnu'));
  setText(el('image-active'), state?.pinned_image || 'Non installée');
  setText(el('image-available'), pendingImage?.target || image?.available || 'Non contrôlée');
  setText(el('image-checked'), image?.checked_at ? date(image.checked_at) : 'Non effectué');
  setText(el('image-error'), image?.error || ''); el('image-error').hidden = !image?.error;
  setText(el('host-message'), hostTask?.step || (pendingHost ? 'Mise à jour système interrompue. Consultez les événements avant de reprendre.' : ({current:'Système à jour.',available:(host?.packages?.length || 0) + ' paquet(s) à mettre à jour.',updated:'Maintenance terminée.',unknown:'Vérification impossible.'} as Record<string, string>)[host?.status!] || '') + (host?.reboot_required ? ' Redémarrage de la machine requis.' : ''));
  setText(el('host-error'), host?.error || ''); el('host-error').hidden = !host?.error; el('host-message').hidden = !host?.status && !hostTask && !pendingHost;
  setChildren(el('host-packages'), (host?.packages || []).map(pkg => { const li = document.createElement('li'); li.textContent = pkg.name + ' → ' + pkg.version; return li; }));
  el('host-packages-details').hidden = !host?.packages?.length;
}
async function maintenanceAction(scope: string, action: string, force = false) {
  if (actionPending()) return;
  if (scope === 'image' && action === 'update') {
    if (!hostStatus?.installation?.state?.image_change) return openImageTransition('/api/v1/image/update',{force});
    if (!await confirmAction('Reprendre le changement d’image avec le mode et la sauvegarde déjà enregistrés ?')) return;
  } else if (action === 'update' && !await confirmAction('Mettre à jour les paquets de la machine ? Docker et Jeedom peuvent être interrompus. Aucun redémarrage automatique de la machine.')) return;
  return runAction('/api/v1/' + scope + '/' + action, action === 'update' ? {confirm:true,force} : {}, scope+'-error');
}
for (const scope of ['image','host']) for (const action of ['check','update']) el(scope+'-'+action).addEventListener('click', () => maintenanceAction(scope,action));
el('image-version').addEventListener('input', () => { if (hostStatus) renderMaintenance(hostStatus); });
el('image-version-form').addEventListener('submit', async event => {
  event.preventDefault();
  const version = el('image-version').value.trim();
  if (!version || actionPending() || el('image-select').disabled) return;
  openImageTransition('/api/v1/image/update',{version});
});
el('image-force').addEventListener('click', () => maintenanceAction('image','update',true));

function renderOperation(tasks: API.TasksTask[]) {
  const task = tasks.find(item => item.status === 'running');
  el('operation-banner').hidden = !task;
  setText(el('operation-title'), task ? kinds[task.kind] || task.kind : '');
  setText(el('operation-step'), task?.step || '');
}
function meter(id: string, value: number) {
  setMeter(el(id), value);
}
function setMeter(node: HTMLProgressElement, value: number | null | undefined) {
  const visible = typeof value === 'number' && isFiniteNumber(value);
  node.hidden = !visible;
  if (visible) node.value = Math.max(0, Math.min(100, value));
}
function renderHost(h: API.HostInfo) {
  setText(el('docker-api'), h.docker.api_version || 'Non disponible');
  const disk = h.total_bytes > 0;
  const diskPercent = disk ? h.used_bytes / h.total_bytes * 100 : null;
  setText(el('disk'), disk ? memorySize(h.free_bytes) : 'Non disponible');
  setText(el('disk-total'), disk ? memorySize(h.total_bytes) : '—');
  setText(el('disk-used'), disk ? memorySize(h.used_bytes) : '—');
  setText(el('disk-path'), h.storage_path || 'Non disponible');
  pill('disk-percent', disk ? number(diskPercent!, 0) + ' % utilisés' : 'Indisponible', disk && diskPercent! > 90 ? 'warn' : '');
  meter('disk-meter', diskPercent!);
  const r = h.resources;
  const cpu = typeof r?.cpu_percent === 'number' && isFiniteNumber(r.cpu_percent);
  const memory = typeof r?.memory_bytes === 'number' && isFiniteNumber(r.memory_bytes);
  setText(el('host-cpu'), cpu ? number(r.cpu_percent!) + ' %' : '—');
  setText(el('host-cpu-detail'), cpu ? '' : 'Mesure indisponible'); el('host-cpu-detail').hidden = cpu;
  setText(el('host-memory'), memory ? memorySize(r.memory_bytes!) : '—');
  const memoryPercent = typeof r?.memory_percent === 'number' && isFiniteNumber(r.memory_percent);
  setText(el('host-memory-percent'), memoryPercent ? number(r.memory_percent!) + ' %' : '');
  setText(el('host-memory-detail'), memory ? 'sur ' + memorySize(r.memory_total_bytes) : 'Mesure indisponible');
  meter('host-cpu-meter', (cpu ? r.cpu_percent : null)!);
  meter('host-memory-meter', (memoryPercent ? r.memory_percent : null)!);
  setText(el('host-sampled-at'), r?.sampled_at ? 'Dernière mesure : ' + date(r.sampled_at) : 'Mesure en cours…');
}
function renderHistory(tasks: API.TasksTask[]) {
  renderTasks(tasks);
  setText(el('history-summary'), tasks.length ? number(tasks.length, 0) + (tasks.length > 1 ? ' opérations' : ' opération') : 'Aucune opération enregistrée');
  el('history-error').hidden = true;
}
async function refreshHistory(status?: API.WebStatus) {
  if (historyBusy || !session.authenticated) return;
  if (status?.tasks_truncated === false) { renderHistory(status.tasks || []); return; }
  historyBusy = true;
  el('history-refresh').disabled = true;
  try {
    const tasks = await request<API.TasksTask[]>('/api/v1/tasks');
    renderHistory(tasks);
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    setText(el('history-error'), 'Chargement des événements impossible : ' + error.message);
    el('history-error').hidden = false;
  } finally { historyBusy = false; el('history-refresh').disabled = false; }
}
// Only one bounded snapshot is retained. Freeze the DOM AND polling while
// reading older lines, so even pruning cannot move the user's reading position.
function stopLogs() {
  cancelContentUpdate(el('logs-output'));
  clearTimeout(logsTimer ?? undefined);
  logsTimer = null;
  logsGeneration++;
  if (logsRequest) logsRequest.abort();
  logsRequest = null;
}
function logsAtBottom() {
  const view = el('logs-output');
  return view.scrollHeight - view.clientHeight - view.scrollTop <= 4;
}
function renderLogsMode() {
  const live = el('logs-live').checked;
  el('logs-resume').hidden = logsFollow;
  setText(el('logs-mode'), !logsFollow ? 'Lecture figée' : live ? '' : 'Suivi en pause');
  el('logs-mode').hidden = !el('logs-mode').textContent;
}
function logsTabChanged() {
  stopLogs();
  el('logs-refresh').disabled = false;
  if (activeTab === 'logs' && !document.hidden && (!logsLoaded || (logsFollow && el('logs-live').checked))) refreshLogs();
}
async function refreshLogs() {
  if (activeTab !== 'logs' || document.hidden || logsRequest || !session.authenticated) return;
  const generation = logsGeneration;
  const source = el('logs-source').value;
  const controller = new AbortController();
  logsRequest = controller;
  const timeout = setTimeout(() => controller.abort(), 8000);
  el('logs-refresh').disabled = true;
  try {
    const parts = source.split(':');
    const path = source.startsWith('service:') ? '/api/v1/services/' + encodeURIComponent(parts[1]) + '/logs?container=' + encodeURIComponent(parts[2]) : source.startsWith('container:') ? '/api/v1/docker-services/' + encodeURIComponent(source.slice(10)) + '/logs' : '/api/v1/logs?source=' + encodeURIComponent(source);
    const data = await request<API.LogsSnapshot>(path, {signal:controller.signal});
    if (generation !== logsGeneration || !logsFollow || source !== el('logs-source').value) return;
    const text = String(data.logs || '').slice(-256 * 1024);
    const view = el('logs-output');
    // textContent treats journal messages as text, including HTML and escapes.
    const display = text || 'Aucune entrée disponible pour cette source.';
    setText(view, display);
    view.scrollTop = view.scrollHeight;
    logsLoaded = true;
    el('logs-truncated').hidden = !data.truncated;
    el('logs-error').hidden = true;
    setText(el('logs-updated'), 'Dernière lecture : ' + logTimeFormatter.format(new Date()));
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    if (generation !== logsGeneration) return;
    setText(el('logs-error'), controller.signal.aborted ? 'Lecture interrompue ou trop longue. Nouvelle tentative en mode direct.' : error.message);
    el('logs-error').hidden = false;
  } finally {
    clearTimeout(timeout);
    if (logsRequest === controller) logsRequest = null;
    if (generation === logsGeneration) {
      el('logs-refresh').disabled = false;
      if (activeTab === 'logs' && !document.hidden && logsFollow && el('logs-live').checked) logsTimer = setTimeout(refreshLogs, 2000);
    }
  }
}
function resumeLogs() {
  stopLogs();
  logsFollow = true;
  el('logs-output').scrollTop = el('logs-output').scrollHeight;
  el('logs-refresh').disabled = false;
  renderLogsMode();
  refreshLogs();
}
function resetLogsSource() {
  stopLogs();
  logsLoaded = false;
  logsFollow = true;
  setText(el('logs-output'), 'Chargement…');
  el('logs-truncated').hidden = true;
  el('logs-error').hidden = true;
  setText(el('logs-updated'), '');
  renderLogsMode();
}
function openServiceLogs(source: string) {
  el('logs-source').value = source;
  el('logs-live').checked = true;
  resetLogsSource();
  window.location.hash = 'logs';
}
function renderLogSources(containers: API.DeployExternalContainer[]) {
  const select = el('logs-source'), group = el('logs-containers');
  const selected = select.value;
  const previous = [...group.querySelectorAll('option')].find(option => option.value === selected);
  const options = containers.map(c => {
    const option = document.createElement('option');
    option.value = 'container:' + c.id;
    option.textContent = c.project ? c.project + ' / ' + c.name : c.name;
    option.disabled = c.status === 'interrupted';
    return option;
  });
  // Keep a removed container selected until the user chooses another source.
  // Never silently switch a live journal to another container or to the host.
  if (previous && !options.some(option => option.value === selected)) {
    const absent = previous.cloneNode(true) as HTMLOptionElement;
    absent.textContent = previous.textContent.replace(/ · absent$/, '') + ' · absent';
    absent.disabled = true;
    options.push(absent);
  }
  setChildren(group, options);
  group.hidden = !options.length;
  select.value = selected;
}
el('logs-source').addEventListener('change', () => {
  resetLogsSource();
  resumeLogs();
});
el('logs-refresh').addEventListener('click', resumeLogs);
el('logs-download').addEventListener('click', async () => {
  if (logsExportRequest || !session.authenticated) return;
  const controller = new AbortController(), generation = session.generation;
  logsExportRequest = controller;
  const timeout = setTimeout(() => controller.abort(), 90000);
  const button = el('logs-download');
  button.disabled = true;
  button.textContent = 'Préparation du ZIP…';
  el('logs-download-error').hidden = true;
  try {
    const response = await fetch('/api/v1/logs/download', {cache:'no-store', signal:controller.signal});
    if (response.status === 401) session.lock('Session expirée. Reconnectez-vous.');
    if (!response.ok) {
      const body = await response.json();
      throw new Error(body.error || 'Téléchargement impossible');
    }
    const blob = await response.blob();
    if (controller.signal.aborted || !session.authenticated || generation !== session.generation) return;
    const url = URL.createObjectURL(blob), link = document.createElement('a');
    link.href = url;
    link.download = /filename="(jeego-logs-[0-9-]+\.zip)"/.exec(response.headers.get('Content-Disposition') || '')?.[1] || 'jeego-logs.zip';
    document.body.append(link); link.click(); link.remove();
    setTimeout(() => URL.revokeObjectURL(url), 60000);
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    if (generation === session.generation && session.authenticated) {
      setText(el('logs-download-error'), controller.signal.aborted ? 'Export interrompu ou trop long. Réessayez.' : error.message);
      el('logs-download-error').hidden = false;
    }
  } finally {
    clearTimeout(timeout);
    if (logsExportRequest === controller) logsExportRequest = null;
    button.disabled = false; button.textContent = 'Télécharger tous les logs';
  }
});
el('logs-resume').addEventListener('click', async () => { el('logs-live').checked = true; resumeLogs(); });
el('logs-live').addEventListener('change', () => {
  stopLogs();
  el('logs-refresh').disabled = false;
  renderLogsMode();
  if (el('logs-live').checked && logsFollow) refreshLogs();
});
el('logs-output').addEventListener('scroll', () => {
  if (activeTab !== 'logs' || document.hidden) return;
  const follow = logsAtBottom();
  if (follow === logsFollow) return;
  logsFollow = follow;
  stopLogs();
  el('logs-refresh').disabled = false;
  renderLogsMode();
  if (follow && el('logs-live').checked) refreshLogs();
});
document.addEventListener('visibilitychange', logsTabChanged);
renderLogsMode();
function selectTab(name: string, focus = false) { navigation.select(name, focus); }
function tabChanged(name: import('../composables/navigation').ViewName, previousTab: string) {
  if (name !== 'reseau') {clearCellularSecrets();clearHotspotPasswords();hotspotEditing=false;el('hotspot-clients-dialog').close();}
  activeTab = name;
  if (activeTab === 'evenements') refreshHistory();
  logsTabChanged();
  metricsTabChanged();
  window.JeegoConsole?.activate(activeTab, previousTab !== activeTab);
}
navigation.subscribe(tabChanged);
el('history-refresh').addEventListener('click', () => refreshHistory());
let backupsBusy = false;
let backupsCheckedAt = 0;
let backupsRetryAt = 0;
let backupsBlocked = false;
let backupsController: AbortController | null = null;
let backupsGeneration = 0;
function stopBackups() {
  backupsGeneration++;
  backupsController?.abort();
  backupsController = null;
  backupsBusy = false;
  backupsCheckedAt = 0;
  backupsRetryAt = 0;
}
function renderBackups(s: API.WebStatus, busy: boolean) {
  const state = s.installation?.state;
  const blocked = busy || !!state?.image_change || !!state?.host_change || !!state?.reset;
  if (blocked) {
    if (!backupsBlocked) stopBackups();
    backupsBlocked = true;
    el('backups-refresh').disabled = true;
    el('backups-error').hidden = true;
    setChildren(el('backups-list'));
    setText(el('backups-message'), 'Lecture des sauvegardes après l’opération en cours…');
    return;
  }
  if (backupsBlocked) { backupsBlocked = false; backupsCheckedAt = 0; }
  el('backups-refresh').disabled = backupsBusy;
  if (activeTab === 'accueil' && Date.now() >= backupsRetryAt && Date.now() - backupsCheckedAt > 30000) refreshBackups();
}
async function refreshBackups() {
  if (backupsBusy || backupsBlocked) return;
  const generation = ++backupsGeneration;
  const controller = new AbortController();
  backupsController = controller;
  backupsBusy = true;
  backupsCheckedAt = Date.now();
  el('backups-refresh').disabled = true;
  el('backups-error').hidden = true;
  try {
    const report = await request<API.Backups>('/api/v1/backups', {signal:AbortSignal.any([controller.signal, AbortSignal.timeout(8000)])});
    if (generation !== backupsGeneration) return;
    const rows = [];
    for (const item of report.backups || []) {
      const row = document.createElement('li');
      const details = document.createElement('div');
      const name = document.createElement('strong'); name.textContent = item.name;
      const meta = document.createElement('p'); meta.className = 'hint'; meta.textContent = date(item.modified_at) + ' · ' + memorySize(item.size);
      const link = document.createElement('a'); link.className = 'button-link secondary';
      link.href = '/api/v1/backups/' + encodeURIComponent(item.name) + '?revision=' + encodeURIComponent(item.revision);
      link.download = item.name; link.dataset.icon = 'download'; link.textContent = 'Télécharger'; link.setAttribute('aria-label', 'Télécharger ' + item.name);
      details.append(name, meta); row.append(details, link); rows.push(row);
    }
    setChildren(el('backups-list'), rows);
    const count = report.backups?.length || 0;
    setText(el('backups-message'), count ? count + (count > 1 ? ' sauvegardes disponibles.' : ' sauvegarde disponible.') : 'Aucune sauvegarde locale disponible.');
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    if (generation !== backupsGeneration) return;
    setChildren(el('backups-list'));
    if (error.status === 409) {
      backupsCheckedAt = 0;
      backupsRetryAt = Date.now() + 2000;
      setText(el('backups-message'), 'Lecture des sauvegardes après l’opération en cours…');
    } else {
      setText(el('backups-message'), 'Sauvegardes indisponibles.');
      setText(el('backups-error'), error.message); el('backups-error').hidden = false;
    }
  } finally {
    if (generation === backupsGeneration) {
      backupsBusy = false; backupsController = null;
      el('backups-refresh').disabled = backupsBlocked;
    }
  }
}
el('backups-refresh').addEventListener('click', refreshBackups);

function passwordControls() {
  el('password-user').disabled = passwordBlocked || passwordLoading || passwordBusy;
  el('password-confirm').disabled = passwordBlocked || passwordLoading || passwordBusy;
  el('password-submit').disabled = passwordBlocked || passwordLoading || passwordBusy || !passwordAccounts?.users?.includes(el('password-user').value) || !el('password-confirm').checked;
  el('password-close').disabled = passwordBusy;
}
function renderPasswords(s: API.WebStatus) {
  const i = s.installation;
  const state = i?.state;
  passwordAvailable = !!i?.enabled && !s.observation && state?.phase === 'ready' && !state.reset && !state.image_change && !state.host_change && !state.pending_stop && i.container_status === 'running';
  passwordBlocked = !passwordAvailable || operationBusy(s);
  el('password-panel').hidden = !state;
  el('password-hint').hidden = i?.container_status === 'running';
  el('password-open').disabled = passwordBlocked || passwordLoading;
  if (passwordAccounts && state?.id !== passwordAccounts.instance_id && !passwordBusy) el('password-dialog').close();
  passwordControls();
}
el('password-open').addEventListener('click', async () => {
  if (el('password-open').disabled) return;
  const generation = ++passwordGeneration;
  passwordAccounts = null;
  passwordLoading = true;
  passwordRequest = new AbortController();
  el('password-form').hidden = true;
  el('password-result').hidden = true;
  el('password-value').value = '';
  el('password-user').replaceChildren();
  el('password-confirm').checked = false;
  el('password-error').hidden = true;
  setText(el('password-message'), 'Chargement des comptes Jeedom…');
  el('password-open').disabled = true;
  passwordControls();
  el('password-dialog').showModal();
  try {
    const report = await request<API.Accounts>('/api/v1/jeedom/accounts', {signal:AbortSignal.any([passwordRequest.signal, AbortSignal.timeout(40000)])});
    if (generation !== passwordGeneration) return;
    passwordAccounts = report;
    for (const login of report.users) {
      const option = document.createElement('option'); option.value = login; option.textContent = login;
      el('password-user').append(option);
    }
    el('password-form').hidden = report.users.length === 0;
    setText(el('password-message'), report.users.length ? 'Choisissez le compte dont vous souhaitez remplacer le mot de passe.' : 'Aucun compte Jeedom disponible.');
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    if (generation !== passwordGeneration) return;
    setText(el('password-message'), 'Fermez puis rouvrez cette fenêtre pour réessayer.');
    setText(el('password-error'), error.message); el('password-error').hidden = false;
  } finally {
    if (generation === passwordGeneration) {
      passwordLoading = false; passwordRequest = null;
      el('password-open').disabled = passwordBlocked;
      passwordControls();
    }
  }
});
el('password-confirm').addEventListener('change', passwordControls);
el('password-user').addEventListener('change', () => { el('password-confirm').checked = false; passwordControls(); });
el('password-form').addEventListener('submit', async event => {
  event.preventDefault();
  if (el('password-submit').disabled || !passwordAvailable || !passwordAccounts) return;
  const login = el('password-user').value;
  passwordBusy = true;
  passwordControls();
  el('password-open').disabled = true;
  el('password-error').hidden = true;
  setText(el('password-message'), 'Réinitialisation du mot de passe en cours…');
  try {
    const result = await post<{password: string}>('/api/v1/jeedom/password', {instance_id:passwordAccounts.instance_id, login, confirm:true}, {signal:AbortSignal.timeout(70000)});
    setText(el('password-login'), login);
    el('password-value').value = result.password;
    el('password-form').hidden = true;
    el('password-result').hidden = false;
    setText(el('password-message'), 'Mot de passe remplacé.');
    setText(el('password-copy'), 'Copier');
    el('password-value').focus(); el('password-value').select();
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    // A lost response may follow a successful reset. Do not retry it silently.
    el('password-form').hidden = true;
    setText(el('password-message'), 'Résultat non confirmé. Fermez puis rouvrez cette fenêtre avant de réessayer.');
    setText(el('password-error'), error.message); el('password-error').hidden = false;
  } finally {
    passwordBusy = false;
    passwordControls();
    await refresh();
  }
});
el('password-close').addEventListener('click', async () => { if (!passwordBusy) el('password-dialog').close(); });
el('password-dialog').addEventListener('cancel', event => { if (passwordBusy) event.preventDefault(); });
el('password-dialog').addEventListener('close', () => {
  ++passwordGeneration;
  passwordRequest?.abort(); passwordRequest = null;
  passwordLoading = false; passwordAccounts = null;
  el('password-value').value = '';
  setText(el('password-login'), '');
  el('password-user').replaceChildren();
  el('password-confirm').checked = false;
  el('password-form').hidden = true;
  el('password-result').hidden = true;
  el('password-open').disabled = passwordBlocked;
});
el('password-value').addEventListener('click', () => el('password-value').select());
el('password-copy').addEventListener('click', () => session.copySecret(el('password-value'),el('password-copy')));

let statusTimer: ReturnType<typeof setTimeout> | undefined, viewTimer: ReturnType<typeof setTimeout> | undefined;
function updatePolling() {
  clearInterval(statusTimer); clearInterval(viewTimer);
  metricsTabChanged();
  if (document.hidden || !session.authenticated) return;
  refresh();
  statusTimer = setInterval(refresh, 2500);
  viewTimer = setInterval(() => {
    if (activeTab === 'hote') tickHostClock();
    if (networkPending) renderNetworkPending();
  }, 1000);
}
document.addEventListener('visibilitychange', updatePolling);
window.addEventListener('jeego-auth', async event => {
 if (event.detail) { csrf=session.csrf;updatePolling();logsTabChanged(); }
 else { for (const input of document.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('input[data-secret]')) input.value = '';csrf='';clearMetrics();updatePolling();stopLogs();logsExportRequest?.abort();stopBackups();el('password-value').value='';passwordGeneration++;passwordRequest?.abort();passwordAccounts=null; }
});
session.ready.then(authenticated => { if (authenticated) {csrf=session.csrf;updatePolling();logsTabChanged();} });

function renderReset(s: API.WebStatus) {
  resetState = s.installation?.state || null;
  const pending = resetState?.reset;
  const busy = operationBusy(s);
  const disabled = !csrf || busy || s.observation || !s.installation?.enabled || resetState?.phase !== 'ready' || !!resetState?.image_change || !!resetState?.host_change || !!resetState?.pending_stop || ['unavailable','conflict'].includes(s.installation?.container_status) || (!pending && s.installation?.container_status === 'missing');
  el('reset-panel').hidden = !resetState;
  el('reset-open').disabled = disabled;
  setText(el('reset-open'), pending ? 'Reprendre la réinitialisation' : 'Réinitialiser Jeedom');
  setText(el('reset-message'), pending ? 'Réinitialisation interrompue. Reprenez-la pour terminer.' : 'Efface toutes les données Jeedom.');
  if (el('reset-dialog').open && (disabled || resetState?.id !== el('reset-form').dataset.instance)) el('reset-dialog').close();
}
function submitReset(body: object) {
  return runAction('/api/v1/reset', body, 'reset-error');
}
el('reset-open').addEventListener('click', async () => {
  if (!resetState || el('reset-open').disabled) return;
  if (resetState.reset) { submitReset({resume:true,instance_id:resetState.id}); return; }
  el('reset-form').dataset.instance = resetState.id;
  el('reset-confirm').value = '';
  el('reset-submit').disabled = true;
  el('reset-dialog').showModal();
});
el('reset-cancel').addEventListener('click', () => el('reset-dialog').close());
el('reset-confirm').addEventListener('input', () => { el('reset-submit').disabled = el('reset-confirm').value !== 'RESET'; });
el('reset-form').addEventListener('submit', async event => {
  event.preventDefault();
  if (el('reset-confirm').value !== 'RESET' || el('reset-open').disabled) return;
  const instance = el('reset-form').dataset.instance;
  el('reset-dialog').close();
  submitReset({confirm:'RESET',instance_id:instance});
});

let networkOnline = true;
let networkReport: API.NetworkReport | null = null;
let networkPending: API.NetworkChange | null = null;
let networkBusy = false;
let networkSelection = '';
let networkPageStatus: Partial<API.WebStatus> = {};
let hotspotInitialized = false;
let networkTaskState = '', networkPendingState = '';
let networkRead: AbortController | null = null, networkReadAt = 0, networkActionError = '', cellularActionError = '';
const userNetworkTask = (task: API.TasksTask) => task.kind.startsWith('network-') && !['network-priority','network-hotspot-firewall','network-hotspot-radio'].includes(task.kind);
function taskNotice(tasks: API.TasksTask[], predicate: (task: API.TasksTask) => boolean, id: string, submitting: boolean) {
  const task = (tasks || []).find(predicate);
  const message = submitting ? 'Envoi de la demande…' : task?.status === 'running' ? task.step || 'Opération en cours…' : task?.status === 'succeeded' ? task.step || 'Opération terminée.' : '';
  setText(el(id), message); el(id).hidden = !message;
  return task;
}
function networkObservationReady() {
  const p = networkPending;
  if (!p || !p.applied_at) return true;
  if (!(Date.parse(networkReport?.checked_at!) >= Date.parse(p.applied_at))) return false;
  if (['disconnect','wifi-disable','hotspot','hotspot-stop'].includes(p.action!)) return true;
  const nic = networkReport?.interfaces?.find(i => i.name === p.interface);
  return Date.parse(networkReport?.checked_at!) >= Date.parse(p.applied_at) && nic?.connected === true && (nic.addresses || []).some(a => a.split('/')[0] === p.expected_ip);
}
async function refreshNetworkReport(manual = false) {
  if (networkRead || document.hidden || !session.authenticated || (!manual && Date.now() - networkReadAt < 2000)) return;
  const controller = new AbortController(), generation = session.generation;
  networkRead = controller; networkReadAt = Date.now(); el('network-refresh').disabled = true;
  try {
    const report = await request<API.NetworkReport>('/api/v1/network/status', {signal:controller.signal});
    if (!controller.signal.aborted && generation === session.generation && session.authenticated) renderNetwork({network:report});
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    if (manual && !controller.signal.aborted && generation === session.generation) {networkActionError=error.message;renderNetwork({});}
  } finally {
    if (networkRead === controller) {networkRead=null;el('network-refresh').disabled=false;}
  }
}
function cancelNetworkRead() {networkRead?.abort();networkRead=null;networkReadAt=0;}
window.addEventListener('jeego-auth',event=>{if(!event.detail){cancelNetworkRead();networkReport=null;networkPending=null;networkPageStatus={};networkBusy=false;cellularBusy=false;networkActionError='';cellularActionError='';cellularReport=null;cellularPageStatus={};cellularInitialized=false;networkSelection='';networkTaskState='';networkPendingState='';el('network-pending').hidden=true;}});
document.addEventListener('visibilitychange',()=>{if(document.hidden)cancelNetworkRead();});
function networkURL(ip: string) { const url = new URL(window.location.href); url.hostname = ip; url.hash = 'reseau'; return url.href; }
function selectedNetwork() { return networkReport?.interfaces?.find(i => i.name === el('network-interface').value); }
function configurableNetworkInterfaces(report: API.NetworkReport | null | undefined) {
  const interfaces=report!.interfaces || [], hotspot=report!.hotspot;
  const radio=hotspot?.enabled ? interfaces.find(i=>i.name===hotspot.interface)?.radio : '';
  return interfaces.filter(i=>!i.hotspot&&!i.mobile&&!(hotspot?.enabled&&(i.name===hotspot.interface||(radio&&i.wireless&&i.radio===radio))));
}
function updateNetworkFields() {
  const i = selectedNetwork();
  if (!i) {networkSelection='';return;}
  el('network-mode').value = i.mode === 'static' ? 'static' : 'dhcp';
  el('network-address').value = (i.addresses || []).find(a => !a.includes(':')) || '';
  el('network-gateway').value = i.gateway || '';
  const configured = i.dns_configured || [];
  el('network-dns-mode').value = configured.length || i.mode === 'static' ? 'manual' : 'auto';
  el('network-dns').value = (configured.length ? configured : i.dns || []).filter(v => !v.includes(':')).join(', ');
  networkSelection = i.name;
  networkPreview();
}
function networkPreview() {
  const fixed = el('network-mode').value === 'static';
  el('network-static').hidden = !fixed;
  for (const id of ['network-address','network-gateway']) el<HTMLInputElement>(id).required = fixed;
  (el('network-dns-mode').querySelector<HTMLOptionElement>('[value="auto"]'))!.disabled = fixed;
  if (fixed) el('network-dns-mode').value = 'manual';
  const manual = el('network-dns-mode').value === 'manual';
  el('network-dns-fields').hidden = !manual;
  el('network-dns').required = manual;
  setText(el('network-dns-hint'), '');
  el('network-dns-hint').hidden = !el('network-dns-hint').textContent;
  const ip = el('network-address').value.trim().split('/')[0];
  setText(el('network-preview'), fixed && /^\d+\.\d+\.\d+\.\d+$/.test(ip) ? 'Nouvel accès prévu : ' + networkURL(ip) : '');
  el('network-preview').hidden = !el('network-preview').textContent;
}
function renderNetwork(s: Partial<API.WebStatus>) {
  s={...networkPageStatus,...s};networkPageStatus=s;
  const incoming: API.NetworkReport = s.network || {interfaces:[], checked_at:'', scans:{}};
  // A manual/task-completion read can be newer than the observation snapshot.
  // Pending is always read live by the server and must never be cached here.
  networkPending = incoming.pending || null;
  networkReport = networkReport && Date.parse(incoming.checked_at) < Date.parse(networkReport.checked_at)
    ? {...networkReport,pending:networkPending,priority:incoming.priority,scans:incoming.scans}
    : incoming;
  renderConnections(networkReport);
  const priority=networkReport.priority;
  setText(el('network-priority'),priority?.error || (priority?.checked_at ? (priority.online ? 'Accès Internet disponible' + (priority.selected ? ' · '+priority.selected : '') : 'Aucun accès Ethernet/Wi-Fi à Internet confirmé') : ''));
  renderHotspot(s);
  const interfaces = configurableNetworkInterfaces(networkReport);
  const select = el('network-interface');
  if (Array.from(select.options).map(o => o.value).join(',') !== interfaces.map(i => i.name).join(',')) {
    const previous = select.value; select.replaceChildren();
    for (const i of interfaces) { const option = document.createElement('option'); option.value = i.name; option.textContent = i.name + (i.wireless ? ' · Wi-Fi' + (i.radio ? ' (' + i.radio + ')' : '') : ' · Ethernet'); select.append(option); }
    if (interfaces.some(i => i.name === previous)) select.value = previous;
  }
  if (networkSelection !== select.value) updateNetworkFields();
  const i = selectedNetwork();
  const busy = networkBusy || postingAction || postingUpdate || postingInstall || updateBusy || (s.tasks || []).some(t => t.status === 'running');
  const setup = networkReport.setup;
  el('network-manager-panel').hidden = !setup || setup.ready;
  setText(el('network-manager-reason'), setup?.reason || '');
  setText(el('network-manager-reboot'), setup?.pending_reboot ? 'Redémarrez la machine pour terminer. En cas d’échec, les anciens réglages seront restaurés.' : setup?.reboot_required ? 'Un redémarrage sera nécessaire. La connexion actuelle reste active pendant la préparation.' : setup?.can_install ? 'Aucun redémarrage nécessaire.' : '');
  el('network-manager-install').hidden = !setup?.can_install;
  el('network-manager-install').disabled = busy || !!networkPending || !!s.observation;
  setText(el('network-manager-install'), setup?.phase === 'preparing' ? 'Reprendre la préparation' : !setup?.installed ? 'Installer NetworkManager' : !setup?.active ? 'Activer NetworkManager' : 'Désactiver les gestionnaires concurrents');
  el('network-manager-cancel').hidden = !['preparing','awaiting-reboot'].includes(setup?.phase!);
  el('network-manager-cancel').disabled = busy;
  el('network-manager-host').hidden = !setup?.pending_reboot;
  const disabled = busy || !!networkPending || s.observation || (setup && !setup.ready) || !i || !!i.reason || !!networkReport.error;
  select.disabled = busy || !!networkPending || !interfaces.length;
  el('network-ip-settings').hidden=!i;
  el('network-hotspot-note').hidden=!networkReport.hotspot?.enabled;
  for (const input of el('network-form').querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('input, select, button')) input.disabled = disabled;
  setText(el('network-summary'), i ? '' : networkReport.hotspot?.enabled ? 'Désactivez le hotspot pour configurer sa connexion Wi-Fi.' : 'Aucune interface réseau prise en charge disponible.');
  setText(el('network-reason'), networkReport.error || i?.reason || '');
  if (i?.wireless && i.radio) { const shared = interfaces.filter(nic => nic.name !== i.name && nic.radio === i.radio).map(nic => nic.name); if (shared.length) setText(el('network-summary'), 'Radio ' + i.radio + ' partagée avec ' + shared.join(', ') + '.'); }
  el('network-summary').hidden = !el('network-summary').textContent;
  el('wifi-panel').hidden = !i?.wireless || !!i?.hotspot;
  setText(el('wifi-state'), i?.manager !== 'NetworkManager' ? 'Activez le gestionnaire réseau pour configurer le Wi-Fi.' : i?.ssid ? 'Connecté à « ' + i.ssid + ' »' + (networkSignal(i) ? ' · Signal ' + networkSignal(i) : '') : 'Wi-Fi déconnecté');
  for (const input of el('wifi-panel').querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('input, select, button')) input.disabled = disabled || i?.manager !== 'NetworkManager' || !!networkReport.hotspot?.enabled;
  const wifiButtons = [];
  for (const ap of networkReport.scans?.[i?.name!] || []) {
    const b = document.createElement('button'); b.type = 'button'; b.className = 'secondary'; b.dataset.icon = 'wifi'; b.textContent = ap.ssid + ' · ' + ap.signal + ' % · ' + (ap.security || 'Ouvert');
    b.disabled = disabled || !!networkReport.hotspot?.enabled || /802\.1X|EAP/.test(ap.security);
    b.addEventListener('click', async () => { el('wifi-ssid').value = ap.ssid; el('wifi-security').value = !ap.security || ap.security === '--' ? 'open' : /WPA3/.test(ap.security) && !/WPA2/.test(ap.security) ? 'sae' : 'wpa-psk'; wifiSecurity(); el('wifi-password').focus(); });
    wifiButtons.push(b);
  }
  setChildren(el('wifi-networks'), wifiButtons);
  const latestNetworkTask = taskNotice(s.tasks!,userNetworkTask,'network-message',networkBusy);
  const taskState = latestNetworkTask ? latestNetworkTask.id + ':' + latestNetworkTask.status : '';
  const pendingState = networkPending ? networkPending.id + ':' + networkPending.phase : '';
  const changed = taskState !== networkTaskState || pendingState !== networkPendingState;
  networkTaskState=taskState;networkPendingState=pendingState;
  if ((changed && (networkPending?.phase === 'waiting' || latestNetworkTask && latestNetworkTask.status !== 'running')) || networkPending?.phase === 'waiting' && !networkObservationReady()) refreshNetworkReport();
  const error = networkActionError || (!networkBusy && ['failed','interrupted'].includes(latestNetworkTask?.status!) ? latestNetworkTask!.error || 'Configuration réseau en échec. Consultez les événements.' : '');
  setText(el('network-error'),error);el('network-error').hidden=!error || !!networkPending;
  setText(el('network-confirm-error'),networkActionError);el('network-confirm-error').hidden=!networkActionError || !networkPending;
  renderNetworkPending();
}
function renderNetworkPending() {
  const p = networkPending;
  el('network-pending').hidden = !p || !!p.no_confirmation;
  if (!p) return;
  setText(el('network-pending-title'), ({applying:'Connexion en cours',rollback:'Retour aux anciens réglages',confirmed:'Accès confirmé'} as Record<string, string>)[p.phase] || (!networkObservationReady() ? 'Actualisation de la connexion…' : 'Confirmez le nouvel accès'));
  const remaining = Math.max(0, Math.ceil((new Date(p.deadline).getTime() - Date.now()) / 1000));
  const countdown = p.phase === 'applying' ? 'Connexion sur ' + p.interface + '… Le délai commencera quand la connexion sera prête.' : p.phase === 'rollback' ? 'Rétablissement des anciens réglages…' : p.phase === 'confirmed' ? 'Accès confirmé. Enregistrement…' : 'Interface ' + p.interface + ' · retour automatique sans confirmation dans ' + remaining + ' s.';
  setText(el('network-countdown'), countdown + (['disconnect','wifi-disable','hotspot','hotspot-stop'].includes(p.action!) ? ' Confirmez depuis une connexion active ou la commande locale jeego network confirm.' : ''));
  const nic = networkReport?.interfaces?.find(i => i.name === p.interface);
  const ip = ['disconnect','wifi-disable','hotspot','hotspot-stop'].includes(p.action!) ? null : p.expected_ip || (nic?.addresses || []).find(a => !a.includes(':'))?.split('/')[0];
  el('network-link').hidden = !ip || p.phase === 'applying';
  if (ip) { el('network-link').href = networkURL(ip); setText(el('network-link'), 'Ouvrir ' + networkURL(ip) + ' ↗'); }
  else {el('network-link').removeAttribute('href');setText(el('network-link'),'');}
  el('network-confirm').disabled = p.phase !== 'waiting' || !networkObservationReady() || remaining === 0 || networkBusy || !networkOnline;
  el('network-cancel').disabled = p.phase !== 'waiting' || networkBusy;
}
async function networkPost(path: string, body: object) {
  if (networkBusy) return;
  cancelNetworkRead(); networkBusy=true;networkActionError='';renderNetwork({});
  const generation=session.generation;
  try {
    const task=await post(path,body);
    if (generation!==session.generation) return;
    if (task.id && task.kind) networkPageStatus.tasks=[task,...(networkPageStatus.tasks || []).filter(t=>t.id!==task.id)];
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};if(generation===session.generation)networkActionError=error.message;}
  finally {if(generation===session.generation){networkBusy=false;if(session.authenticated){renderNetwork({});await refresh();}}}

}
el('network-interface').addEventListener('change', () => { updateNetworkFields(); if (networkReport) renderNetwork({network:networkReport}); });
for (const id of ['network-mode','network-dns-mode','network-address']) el(id).addEventListener('input', networkPreview);
el('network-form').addEventListener('submit', async event => {
  event.preventDefault(); const mode = el('network-mode').value;
  const body: {interface: string; mode?: string; action?: string; ssid?: string; security?: string; password?: string; address?: string; gateway?: string; dns?: string[]} = {interface:el('network-interface').value,mode};
  if (mode === 'static') Object.assign(body,{address:el('network-address').value.trim(),gateway:el('network-gateway').value.trim()});
  if (el('network-dns-mode').value === 'manual') body.dns = el('network-dns').value.split(/[,;\s]+/).filter(Boolean);
  if (body.dns && (body.dns.length === 0 || body.dns.length > 4)) {networkActionError='Renseignez de 1 à 4 serveurs DNS IPv4.';renderNetwork({});return;}
  if (!await confirmAction('Appliquer cette configuration ? ' + el('network-preview').textContent + ' Confirmez ensuite le nouvel accès sous deux minutes.')) return;
  networkPost('/api/v1/network/apply',body);
});
el('network-manager-install').addEventListener('click', async () => {
  const reboot = networkReport?.setup?.reboot_required;
  if (await confirmAction('Confier le réseau à NetworkManager et bloquer les autres gestionnaires ? ' + (reboot ? 'Un redémarrage sera nécessaire ; la connexion actuelle sera conservée jusque-là.' : 'Aucun redémarrage nécessaire.'))) networkPost('/api/v1/network/setup',{});
});
el('network-manager-cancel').addEventListener('click', () => networkPost('/api/v1/network/setup/cancel',{}));
el('network-confirm').addEventListener('click', async () => { if (networkPending) networkPost('/api/v1/network/confirm',{id:networkPending.id}); });
el('network-cancel').addEventListener('click', async () => { if (networkPending) networkPost('/api/v1/network/cancel',{id:networkPending.id}); });
el('network-refresh').addEventListener('click', async () => {networkActionError='';refreshNetworkReport(true);});
function wifiSecurity() { const open = el('wifi-security').value === 'open'; el('wifi-password').required = !open; el('wifi-password').hidden = open; if (open) el('wifi-password').value = ''; }
el('wifi-security').addEventListener('change', wifiSecurity);
el('wifi-scan').addEventListener('click', () => networkPost('/api/v1/wifi/scan',{interface:el('network-interface').value}));
el('wifi-disconnect').addEventListener('click', async () => { if (await confirmAction('Déconnecter le Wi-Fi ? Confirmez ensuite depuis Ethernet ou la CLI locale.')) networkPost('/api/v1/network/apply',{interface:el('network-interface').value,action:'disconnect'}); });
el('wifi-form').addEventListener('submit', async event => {
  event.preventDefault();
  if (!await confirmAction('Changer de réseau Wi-Fi ? Confirmez ensuite l’accès depuis la nouvelle connexion sous deux minutes.')) return;
  const body: {interface: string; mode?: string; action?: string; ssid?: string; security?: string; password?: string; address?: string; gateway?: string; dns?: string[]} = {interface:el('network-interface').value,action:'connect',ssid:el('wifi-ssid').value,security:el('wifi-security').value,password:el('wifi-password').value};
  el('wifi-password').value = '';
  networkPost('/api/v1/network/apply',body);
});

function linkSpeed(value: number | undefined) {
  if (!isFiniteNumber(value) || value <= 0) return '';
  return value >= 1000 ? number(value / 1000) + ' Gbit/s' : number(value) + ' Mbit/s';
}
function networkSignal(i: API.NetworkInterface) {
  const values = [];
  if (isFiniteNumber(i.signal)) values.push(number(i.signal,0) + ' %');
  if (isFiniteNumber(i.signal_dbm)) values.push(number(i.signal_dbm,0) + ' dBm');
  return values.join(' · ');
}
function renderConnections(report: API.NetworkReport) {
  const list = el('connections-list');
  const cards = [];
  const connected = (report.interfaces || []).filter(i => i.connected === true);
  const uplinks = connected.filter(i => !i.hotspot);
  setText(el('connections-count'), uplinks.length + (uplinks.length === 1 ? ' connexion active' : ' connexions actives'));
  if (!connected.length) {
    const p = document.createElement('p'); p.className = 'empty'; p.textContent = report.error ? 'État des connexions indisponible : ' + report.error : 'Aucune connexion active détectée.'; setChildren(list, [p]); return;
  }
  for (const i of connected) {
    const card = document.createElement('article'); card.className = 'connection-card';
    const head = document.createElement('div'); head.className = 'connection-head';
    const icon = document.createElementNS('http://www.w3.org/2000/svg','svg'); icon.setAttribute('viewBox','0 0 24 24'); icon.setAttribute('aria-hidden','true');
    const path = document.createElementNS('http://www.w3.org/2000/svg','path'); path.setAttribute('d',i.wireless ? 'M3 9a14 14 0 0 1 18 0M6 13a9 9 0 0 1 12 0m-9 4a4 4 0 0 1 6 0m-3 3h.01' : 'M7 3h10v10H7zM10 3v4m4-4v4M12 13v7m-5 0h10'); icon.append(path);
    const title = document.createElement('h3'); title.textContent = i.hotspot ? 'Hotspot' + (i.ssid ? ' · ' + i.ssid : '') : i.mobile ? 'Réseau mobile' : i.wireless ? i.ssid || 'Wi-Fi' : 'Ethernet';
    const badge = document.createElement('span'); badge.className = 'pill'; badge.textContent = i.hotspot ? 'Actif' : 'Connecté'; head.append(icon,title,badge);
    const name = document.createElement('p'); name.className = 'connection-interface'; name.textContent = i.name + (i.wireless && i.radio ? ' · ' + i.radio : '');
    const details = document.createElement('dl');
    function row(label: string,value: string,css='',title='') { const div=document.createElement('div'); const dt=document.createElement('dt'); dt.textContent=label; const dd=document.createElement('dd'); dd.textContent=value; dd.className=css; if (title) dd.title=title; div.append(dt,dd); details.append(div); }
    const addresses = i.addresses || [];
    const ipv4 = addresses.filter(a => !a.includes(':')).map(a => a.split('/')[0]);
    const ipv6 = addresses.filter(a => a.includes(':')).map(a => a.split('/')[0]);
    if (ipv4.length) row('IPv4',ipv4.join(' · '),'connection-address');
    if (ipv6.length) row('IPv6',ipv6.join(' · '),'connection-address');
    if (!addresses.length) row('Adresse IP','En attente d’adresse');
    if (!i.hotspot) row('DNS actifs',i.dns?.length ? i.dns.join(' · ') : 'Indisponibles','connection-address');
    const trafficTitle = i.traffic ? 'Moyenne sur ' + number(i.traffic.interval_seconds,0) + ' s · ' + date(i.traffic.sampled_at) : 'Disponible après deux relevés des compteurs réseau';
    row('↓ Réception',trafficRate(i.traffic?.receive_bytes_per_second),'',trafficTitle);
    row('↑ Envoi',trafficRate(i.traffic?.transmit_bytes_per_second),'',trafficTitle);
    if (i.wireless && !i.hotspot) row('Signal',networkSignal(i) || 'Indisponible');
    const speed = linkSpeed(i.speed_mbps); const rx = linkSpeed(i.rx_bitrate_mbps);
    if (!i.hotspot && speed) row(i.wireless ? 'Lien Wi-Fi ↑' : 'Vitesse du lien',speed);
    if (i.wireless && !i.hotspot && rx) row('Lien Wi-Fi ↓',rx);
    if (i.hotspot && report.hotspot?.interface === i.name) {
      row('Clients connectés','');
      const button=document.createElement('button');button.type='button';button.className='secondary';button.dataset.icon='users';button.dataset.hotspotClients='';button.setAttribute('aria-haspopup','dialog');button.textContent=hotspotClientCount(report.hotspot);
      details.lastElementChild!.querySelector('dd')!.append(button);
    }
    card.append(head,name,details); cards.push(card);
  }
  setChildren(list, cards);
}

Object.assign(kinds, {'api-enable':'Activation de l’API Jeego', 'api-rotate':'Rotation de la clé API Jeego', 'api-boot-rotate':'Renouvellement de la clé API au démarrage de la box'});

function diskAvailable(disk: API.DeployDiskResources | null | undefined): disk is API.DeployDiskResources {
  return typeof disk?.bytes === 'number' && isFiniteNumber(disk.bytes) && disk.bytes >= 0;
}
function renderServiceMeters(cpu: HTMLProgressElement, memory: HTMLProgressElement, service: ServicePresentation) {
  const r = service?.resources;
  const running = service?.status === 'running';
  setMeter(cpu, running && isFiniteNumber(r?.cpu_percent) ? r.cpu_percent : null);
  setMeter(memory, running && isFiniteNumber(r?.memory_bytes) && isFiniteNumber(r?.memory_percent) ? r.memory_percent : null);
  memory.title = r?.memory_limit_bytes! > 0 ? 'Limite : ' + memorySize(r!.memory_limit_bytes!) : '';
}
const lastServiceObservations = new Map();
function retainServiceSnapshots(s: API.WebStatus) {
  const seen = new Set();
  const services = (s.services || []).map(service => {
    const id = service.id || s.service_catalog?.find(item => item.name === service.name)?.id || service.name;
    seen.add(id);
    if (service.status === 'busy') return {...(lastServiceObservations.get(id) || service),id,observation_busy:true,error:lastServiceObservations.get(id)?.error || ''};
    const current = {...service,id};lastServiceObservations.set(id,current);return current;
  });
  for (const id of lastServiceObservations.keys()) if (!seen.has(id)) lastServiceObservations.delete(id);
  return {...s,services};
}
function renderServices(s: API.WebStatus) { s = retainServiceSnapshots(s);renderExternalServices(s);renderCatalogServices(s); }
el('services-add-open').addEventListener('click', async () => {
  const option = [...el('service-type').options].find(option => !option.disabled);
  if (!option) return;
  el('service-type').value = option.value;el('service-version').value = '';fillServiceInstall();el('service-dialog').showModal();
});
el('service-type').addEventListener('change', fillServiceInstall);
el('service-close').addEventListener('click', () => el('service-dialog').close());
el('service-dialog').addEventListener('close', () => {for (const input of installFields.values()) if (input.dataset.secret) input.value = '';});
el('service-dialog').addEventListener('cancel', event => { if (actionPending()) event.preventDefault(); });
el('service-install').addEventListener('click', installCatalogService);

let externalReport: API.DeployExternalReport = {containers:[],projects:[]};
const externalCards = new Map<string, ExternalCard>();
const externalGroups = new Map<string, ExternalGroup>();
const externalLabels: Record<string, string> = {start:'Démarrer',stop:'Arrêter',restart:'Redémarrer',recreate:'Recréer',update:'Mettre à jour l’image',remove:'Supprimer'};
for (const [action,label] of Object.entries(externalLabels)) kinds['docker-'+action] = label + ' — Docker';
function dockerElement<K extends keyof HTMLElementTagNameMap>(tag: K, className?: string, text?: string, icon?: string): HTMLElementTagNameMap[K] {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  if (icon) node.dataset.icon = icon;
  return node;
}
function dockerControls(target: string, project = false, frame: ServiceCard | null = null) {
  const card = frame || serviceCardFrame(target);
  for (const action of ['start','stop','restart','recreate','update','remove']) {
    const label = project && ['start','stop','restart'].includes(action) ? ({start:'Tout démarrer',stop:'Tout arrêter',restart:'Tout redémarrer'} as Record<string, string>)[action] : externalLabels[action];
    const button = dockerElement('button',action === 'start' ? '' : action === 'remove' ? 'secondary danger' : 'secondary',label);
    button.dataset.target = target; button.dataset.action = action;
    if (project) button.title = 'Tous les conteneurs de ce projet';
    appendServiceAction(card,action,button);
  }
  return {controls:card.bottom,lifecycle:card.lifecycle};
}
function externalCard(id: string) {
  if (externalCards.has(id)) return externalCards.get(id)!;
  const card = serviceCardFrame(id,'h3');card.node.classList.add('external-container');card.node.dataset.container = id;
  const origin = dockerElement('p','hint external-origin');card.ports.before(origin);
  const {controls} = dockerControls(id,false,card);
  const logsButton = dockerElement('button','secondary','Lire les journaux');logsButton.dataset.logs = id;appendServiceAction(card,'logs',logsButton);
  const reason = dockerElement('p','hint external-reason');card.bottom.after(reason);
  const result = Object.assign(card,{origin,controls,reason});externalCards.set(id,result);return result;
}
function renderExternalServices(s: API.WebStatus) {
  externalReport = s.docker_services || {containers:[],projects:[]};
  const containers = externalReport.containers || [], projects = externalReport.projects || [];
  renderLogSources(containers);
  const blocked = s.observation || operationBusy(s) || !s.installation?.enabled || !!externalReport.error || !!externalReport.busy;
  setText(el('docker-services-error'),externalReport.error || ''); el('docker-services-error').hidden = !externalReport.error;
  for (const c of containers) {
    const card = externalCard(c.id);
    renderServiceFrame(card,{...c,observation_busy:externalReport.busy});
    setText(card.origin,c.project ? 'Compose · ' + c.project + (c.service ? ' / ' + c.service : '') : '');card.origin.hidden = !c.project;
    setText(card.reason,c.reason || ''); card.reason.hidden = !c.reason;
    for (const button of card.controls.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('button[data-action]')) {
      const action = button.dataset.action;
      button.disabled = blocked || !(c.actions || []).includes(action!);
      button.hidden = action === 'start' ? c.status === 'running' : ['stop','restart'].includes(action!) ? !['running','restarting'].includes(c.status) : false;
      button.title = ['recreate','update'].includes(action!) && button.disabled ? c.reason || '' : '';
    }
    (card.controls.querySelector<HTMLButtonElement>('[data-logs]'))!.disabled = !!externalReport.error || !!externalReport.busy || c.status === 'interrupted';
  }
  const nodes = [], grouped = new Set();
  for (const project of projects) {
    const members = containers.filter(c => c.project_id === project.id);
    if (members.length < 2) continue;
    let group = externalGroups.get(project.id);
    if (!group) {
      const frame = serviceCardFrame(project.id);frame.node.classList.add('compose-project');frame.node.dataset.project = project.id;
      frame.name.parentElement!.append(dockerElement('span','hint','Compose'));
      const {controls} = dockerControls(project.id,true,frame),reason = dockerElement('p','hint'),list = dockerElement('div','compose-containers');
      frame.bottom.after(reason);const toggle = serviceMembersDisclosure(frame,list);
      group = {...frame,controls,reason,list,toggle};externalGroups.set(project.id,group);
    }
    const groupRunning = members.every(c => c.status === 'running');
    renderServiceFrame(group,{name:project.name,status:groupRunning ? 'running' : 'partial',resources:memberResources(members),observation_busy:externalReport.busy});
    setText(group.toggle,'Conteneurs (' + members.length + ')');
    setText(group.reason,project.reason || '');group.reason.hidden = !project.reason;
    const anyRunning = members.some(c => ['running','restarting'].includes(c.status));
    const allRunning = members.every(c => c.status === 'running');
    for (const button of group.controls.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('button[data-action]')) {
      const action = button.dataset.action;
      button.disabled = blocked || !(project.actions || []).includes(action!);
      button.hidden = action === 'start' ? allRunning : ['stop','restart'].includes(action!) ? !anyRunning : false;
    }
    setChildren(group.list,members.map(c => externalCard(c.id).node));
    members.forEach(c => grouped.add(c.id)); nodes.push(group.node);
  }
  for (const c of containers) if (!grouped.has(c.id)) nodes.push(externalCard(c.id).node);
  setChildren(el('docker-services'),nodes);
  for (const id of externalCards.keys()) if (!containers.some(c => c.id === id)) externalCards.delete(id);
  for (const id of externalGroups.keys()) if (!projects.some(p => p.id === id)) externalGroups.delete(id);
}
el('docker-services').addEventListener('click',async event => {
  const button = (event.target as Element).closest<HTMLButtonElement>('button'); if (!button || button.disabled) return;
  if (button.dataset.logs) {
    openServiceLogs('container:' + button.dataset.logs);
    return;
  }
  if (actionPending()) return;
  const target = [...(externalReport.containers || []),...(externalReport.projects || [])].find(item => item.id === button.dataset.target);
  const action = button.dataset.action; if (!target || !(target.actions || []).includes(action!)) return;
  const project = target.id.startsWith('project-');
  const name = project ? 'le projet « ' + target.name + ' » et tous ses conteneurs' : 'le conteneur « ' + target.name + ' »';
  if (['remove','recreate','update'].includes(action!) && !await confirmAction(externalLabels[action!] + ' : ' + name + ' ?\nLes services concernés seront interrompus. Les volumes sont conservés.')) return;
  await runAction('/api/v1/docker-services/' + action,{target:target.id,revision:target.revision,confirm:['remove','recreate','update'].includes(action!)},'docker-services-error');
});

Object.assign(kinds, {'host-hostname-configure':'Configuration du nom d’hôte','host-reboot':'Redémarrage de l’hôte','host-poweroff':'Arrêt de l’hôte','host-time-setup':'Activation de Chrony','host-time-configure':'Configuration de l’heure','host-time-sync':'Synchronisation NTP'});
let hostHostnameDirty = false;
let clockSample: {time: number; received: number; zone: string} | null = null;
let hostTimeReport: API.HostTimeStatus | null = null;
let hostTimeChecked = -Infinity;
let hostTimeLoading = false;
let hostTimeDirty = false;
let hostTimeCompletedTask = '';
let hostStatus: API.WebStatus | null = null;
let hostPowerPending = '';
let hostPowerStarted = '';
let hostClockZone: string | undefined, hostClockFormatter: Intl.DateTimeFormat | undefined;
function tickHostClock() {
  if (!clockSample || document.hidden || activeTab !== 'hote') return;
  const current = new Date(clockSample.time + performance.now() - clockSample.received);
  try {
    if (hostClockZone !== clockSample.zone) {
      hostClockFormatter = new Intl.DateTimeFormat('fr-FR', {timeZone:clockSample.zone,day:'2-digit',month:'long',year:'numeric',hour:'2-digit',minute:'2-digit',second:'2-digit'});
      hostClockZone = clockSample.zone;
    }
    setText(el('host-clock'), hostClockFormatter!.format(current));
  }
  catch { setText(el('host-clock'), current.toISOString()); }
}
function renderHostControls(s: API.WebStatus) {
  hostStatus = s;
  if (hostPowerPending && hostPowerStarted && hostPowerStarted !== s.started_at) { hostPowerPending = ''; hostTimeChecked = -Infinity; }
  if (s.power) { hostPowerPending = s.power.action; hostPowerStarted = s.started_at; }
  const disabled = !csrf || s.observation || !s.host.systemd || operationBusy(s);
  if (el('hostname-input').value === s.host.name) hostHostnameDirty = false;
  if (!hostHostnameDirty) el('hostname-input').value = s.host.name || '';
  el('hostname-input').disabled = disabled;
  el('hostname-save').disabled = disabled || !hostHostnameDirty;
  const hostnameTask = (s.tasks || []).find(t => t.kind === 'host-hostname-configure');
  if (hostnameTask) {
    setText(el('hostname-message'), hostnameTask.status === 'failed' ? '' : hostnameTask.step);
    if (hostnameTask.status === 'failed') { setText(el('hostname-error'), hostnameTask.error); el('hostname-error').hidden = false; }
  }
  for (const id of ['host-reboot','host-poweroff']) el<Control>(id).disabled = disabled;
  el('power-message').hidden = !s.power && !hostPowerPending;
  const report = hostTimeReport;
  const needsSetup = !!report?.needs_setup;
  el('time-setup').hidden = !report || !needsSetup;
  el('time-setup').disabled = disabled || !report || !!report.error;
  setText(el('time-setup'), report?.chrony_installed ? 'Configurer Chrony' : 'Installer Chrony');
  el('time-setup').dataset.icon = report?.chrony_installed ? 'start' : 'download';
  el('time-setup-hint').hidden = !report || !needsSetup;
  setText(el('time-setup-hint'), report?.chrony_installed ? 'Active Chrony et désactive les autres services de synchronisation.' : 'Installe Chrony et remplace si nécessaire les anciens paquets de synchronisation.');
  el('time-form').hidden = needsSetup;
  for (const input of el('time-form').querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('input,select,button')) input.disabled = disabled || !report || needsSetup || !!report.error;
  el('time-sync').disabled ||= !report?.enabled;
  const task = (s.tasks || []).find(t => ['host-time-setup','host-time-configure','host-time-sync'].includes(t.kind));
  if (task) {
    const completed = ['succeeded','failed','interrupted'].includes(task.status);
    if (completed && hostTimeCompletedTask !== task.id) {
      hostTimeCompletedTask = task.id; hostTimeChecked = -Infinity;
      if (task.kind === 'host-time-configure' && task.status === 'succeeded') hostTimeDirty = false;
    }
    const failed = ['failed','interrupted'].includes(task.status);
    setText(el('time-message'), failed ? '' : task.status === 'succeeded' ? 'Dernière opération : ' + task.step : task.step);
    if (failed) { setText(el('time-error'), task.error || 'Opération interrompue. Relancez la configuration de Chrony.'); el('time-error').hidden = false; }
  } else setText(el('time-message'), '');
  if (activeTab === 'hote' && !hostTimeLoading && performance.now() - hostTimeChecked > 5000) refreshHostTime();
  if (s.power) setText(el('power-message'), s.power.action === 'poweroff' ? 'Arrêt de l’hôte programmé. Rallumez ensuite la machine pour retrouver Jeego.' : 'Redémarrage de l’hôte programmé. Reconnexion automatique…');
}
async function refreshHostTime() {
  hostTimeLoading = true; hostTimeChecked = performance.now();
  el('time-setup').disabled = true;
  try {
    const r = await request<API.HostTimeStatus>('/api/v1/host/time' + (el('time-zone').options.length <= 1 ? '?zones=1' : ''));
    hostTimeReport = r;
    clockSample = {time:Date.parse(r.current_time),received:performance.now(),zone:r.timezone || 'UTC'};
    tickHostClock();
    pill('time-state', !r.chrony_installed ? 'Chrony absent' : r.needs_setup ? 'À configurer' : r.synchronized ? 'Synchronisée' : 'En attente NTP', !r.needs_setup && r.synchronized ? '' : 'warn');
    setText(el('time-detail'), [r.timezone || 'Fuseau non identifié · affichage UTC', r.server ? 'Serveur actif : ' + r.server : ''].filter(Boolean).join(' · '));
    setText(el('time-error'), r.error || ''); el('time-error').hidden = !r.error;
    if (!hostTimeDirty) {
      const zones = [...new Set(['UTC',...(r.timezones || [...el('time-zone').options].map(o => o.value)),r.timezone].filter(Boolean))];
      const options = zones.map(z => { const o = document.createElement('option'); o.value = z; o.textContent = z; return o; });
      if (!r.timezone) { const o = document.createElement('option'); o.value = ''; o.textContent = 'Fuseau non identifié — choisir…'; o.disabled = true; options.unshift(o); }
      setChildren(el('time-zone'), options);
      el('time-zone').value = r.timezone || '';
      el('time-servers').value = (r.servers || []).join(', ');
      el('time-servers').placeholder = '0.fr.pool.ntp.org, 192.168.1.1';
    }
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    hostTimeReport = null; clockSample = null; setText(el('host-clock'), 'Heure indisponible');
    setText(el('time-error'), error.message); el('time-error').hidden = false;
  } finally { hostTimeLoading = false; if (hostStatus) renderHostControls(hostStatus); }
}
el('hostname-input').addEventListener('input', () => {
  hostHostnameDirty = true;
  if (hostStatus) renderHostControls(hostStatus);
});
el('hostname-form').addEventListener('submit', async event => {
  event.preventDefault();
  const hostname = el('hostname-input').value.trim().toLowerCase();
  el('hostname-input').value = hostname;
  await runAction('/api/v1/host/hostname', {hostname}, 'hostname-error');
});
for (const id of ['time-servers','time-zone']) el(id).addEventListener('input', () => { hostTimeDirty = true; });
el('time-form').addEventListener('submit', async event => {
  event.preventDefault();
  const servers = el('time-servers').value.split(/[,;\s]+/).filter(Boolean);
  await runAction('/api/v1/host/time', {timezone:el('time-zone').value,servers}, 'time-error');
  hostTimeChecked = -Infinity;
});
el('time-sync').addEventListener('click', async () => { hostTimeChecked = -Infinity; return runAction('/api/v1/host/time/sync', {}, 'time-error'); });
el('time-setup').addEventListener('click', () => runAction('/api/v1/host/time/setup', {}, 'time-error'));
for (const action of ['reboot','poweroff']) el('host-'+action).addEventListener('click', async () => {
  const message = action === 'reboot' ? 'Redémarrer la machine et interrompre tous ses services ?' : 'Arrêter la machine et tous ses services ? Il faudra la rallumer pour retrouver Jeego.';
  if (!await confirmAction(message)) return;
  await runAction('/api/v1/host/power', {action,confirm:true}, 'power-error');
});

function renderStorage(s: API.WebStatus) {
  storageStatus = s;
  const task = (s.tasks || []).find(t => t.kind === 'images-clean');
  if (task && task.status !== 'running' && task.id !== storageTask) {
    storageTask = task.id; storageLoaded = false; storageReport = null;
  }
  const blocked = s.observation || !s.installation?.enabled || operationBusy(s);
  el('storage-refresh').disabled = storageLoading || operationBusy(s);
  el('storage-clean').disabled = blocked || storageLoading || !storageReport?.candidates?.length;
  setText(el('storage-message'), storageLoading ? 'Analyse du stockage Docker…' : task?.step || '');
  el('storage-message').hidden = !el('storage-message').textContent;
  if (task?.error) { setText(el('storage-error'), task.error); el('storage-error').hidden = false; }
  if (activeTab === 'services' && !storageLoaded && !storageLoading && !operationBusy(s)) refreshStorage();
}
async function refreshStorage() {
  if (storageLoading) return;
  storageLoading = true; storageLoaded = true; storageReport = null;
  el('storage-error').hidden = true;
  if (storageStatus) renderStorage(storageStatus);
  try {
    const report = await request<API.DeployStorageReport>('/api/v1/storage', {signal:AbortSignal.timeout(65000)});
    storageReport = report;
    setText(el('storage-images'), report.images_bytes >= 0 ? memorySize(report.images_bytes) : 'Non disponible');
    setText(el('storage-volumes'), memorySize(report.volumes_bytes) + (report.volumes_complete ? '' : ' (mesure partielle)'));
    setText(el('storage-unused'), report.candidates.length + (report.candidates.length === 1 ? ' image' : ' images'));
    setText(el('storage-reclaimable'), !report.candidates.length ? memorySize(0) : report.reclaimable_bytes! > 0 ? 'Au moins ' + memorySize(report.reclaimable_bytes!) : 'À mesurer au nettoyage');
    const rows = [];
    for (const image of report.candidates) {
      const li = document.createElement('li');
      li.textContent = image.references.join(', ') + ' · ' + memorySize(image.size_bytes) + ' · ' + image.id;
      rows.push(li);
    }
    setChildren(el('storage-list'), rows);
    el('storage-candidates').hidden = !report.candidates.length;
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    for (const id of ['storage-images','storage-volumes','storage-unused','storage-reclaimable']) setText(el(id), 'Non disponible');
    setChildren(el('storage-list')); el('storage-candidates').hidden = true;
    setText(el('storage-error'), error.message); el('storage-error').hidden = false;
  } finally {
    storageLoading = false;
    if (storageStatus) renderStorage(storageStatus);
  }
}
el('storage-refresh').addEventListener('click', refreshStorage);
el('storage-clean').addEventListener('click', async () => {
  if (actionPending() || !storageReport?.candidates.length || el('storage-clean').disabled) return;
  const report = storageReport;
  const list = report.candidates.map(image => image.references.join(', ')).join('\n');
  if (!await confirmAction('Supprimer ces ' + report.candidates.length + ' anciennes images inutilisées ?\n\n' + list + '\n\nLes volumes et les images actives ou réservées sont conservés.')) return;
  await runAction('/api/v1/storage/clean-images', {confirm:true,revision:report.revision}, 'storage-error');
});


let serviceCatalog: API.DeployServiceDefinition[] = [];
let serviceUIState: API.WebStatus | null = null;
const catalogCards = new Map<string, CatalogCard>();
const serviceLabels: Record<string, string> = {start:'Démarrer',stop:'Arrêter',restart:'Redémarrer',recreate:'Recréer',update:'Mettre à jour les images',remove:'Retirer le service',configure:'Appliquer la configuration'};
function parameterFields(parent: HTMLElement, parameters: API.DeployServiceParameter[], values: Record<string, string> = {}, prefix = 'parameter') {
  const fields: ParameterFields = new Map();
  const nodes = parameters.map(parameter => {
    const row = dockerElement('div'), label = dockerElement('label','',parameter.label);
    let input;
    if (parameter.choices?.length || parameter.type === 'boolean') {
      input = document.createElement('select');
      for (const value of parameter.choices?.length ? parameter.choices : ['true','false']) {
        const option = dockerElement('option','',parameter.type === 'boolean' ? (value === 'true' ? 'Oui' : 'Non') : value);
        option.value = value; input.append(option);
      }
    } else {
      input = document.createElement('input');
      input.type = parameter.type === 'secret' ? 'password' : ['integer','port'].includes(parameter.type) ? 'number' : 'text';
      input.maxLength = 4096;
      if (parameter.pattern) input.pattern = parameter.pattern;
      if (parameter.type === 'secret') {input.dataset.secret = 'true';input.autocomplete = 'new-password';input.spellcheck = false;if (prefix !== 'install') input.placeholder = 'Laisser vide pour conserver';}
      if (input.type === 'number') { input.step = '1'; if (parameter.min != null || parameter.type === 'port') input.min = String(parameter.min ?? 1); if (parameter.max != null || parameter.type === 'port') input.max = String(parameter.max ?? 65535); }
    }
    input.id = prefix + '-' + parameter.id; input.name = parameter.id;
    input.value = values[parameter.id] ?? parameter.default;
    input.required = !!parameter.required && !(parameter.type === 'secret' && prefix !== 'install'); label.htmlFor = input.id;
    input.dataset.parameter = parameter.id;
    fields.set(parameter.id,input); row.append(label,input); return row;
  });
  // These controls own their live values. Rebuild only on an explicit service
  // selection and keep the returned references attached to the displayed form.
  cancelContentUpdate(parent);parent.replaceChildren(...nodes); return fields;
}
function collectParameters(fields: ParameterFields) {
  const values: Record<string, string> = {};
  for (const [key,input] of fields) { if (!input.reportValidity()) return null; if (input.dataset.secret && !input.value && !input.required) continue; values[key] = input.value; }
  return values;
}
function serviceParameters(d: API.DeployServiceManifest | null | undefined) {
  // A parameter used only as a published port is edited in the common port
  // table. Keep the parameter API compatible without showing two controls.
  return (d?.parameters || []).filter(p => !p.hidden && (p.type !== 'port' || !d!.containers.some(c => c.ports?.some(port => port.host === '{{' + p.id + '}}')) || d!.containers.some(c => JSON.stringify([c.user,c.command,c.environment]).includes('{{' + p.id + '}}'))));
}
function portFields(parent: HTMLElement, d: API.DeployServiceManifest | undefined, prefix: string) {
  const groups = new Map<string, PortGroup>();let disabled = false,dirty = false,serial = 0,signature = '';
  const node = dockerElement('div','service-port-editors');
  const migration = dockerElement('p','hint','Appliquer les ports fera passer ce conteneur du réseau hôte au réseau privé.');migration.hidden = true;node.append(migration);
  function addRow(group: PortGroup, port: Partial<Omit<API.DeployServicePort, 'container'>> & {container?: number | string} = {}) {
    if (group.rows.size >= 64) return;
    const row = dockerElement('div','service-port-row'),fields: PortControls = {};
    for (const [key,label] of [['host','Port box'],['container','Port conteneur'],['protocol','Protocole'],['address','Accès']]) {
      const cell = dockerElement('div'),caption = dockerElement('label','',label);
      let input;
      if (key === 'protocol' || key === 'address') {
        input = document.createElement('select');
        const options = key === 'protocol' ? [['tcp','TCP'],['udp','UDP']] : [['127.0.0.1','Local uniquement'],['0.0.0.0','Réseau local']];
        if (key === 'address' && port.address && !options.some(([value]) => value === port.address)) options.push([port.address,port.address]);
        for (const [value,text] of options) {const option = dockerElement('option','',text);option.value = value;input.append(option);}
      } else {input = document.createElement('input');input.type = 'number';input.min = '1';input.max = '65535';input.step = '1';input.required = true;}
      input.id = prefix + '-' + group.container.id + '-' + serial++ + '-' + key;caption.htmlFor = input.id;input.dataset.portField = key;
      input.value = String(port[key as keyof typeof port] ?? (key === 'address' ? '127.0.0.1' : key === 'protocol' ? 'tcp' : ''));input.disabled = disabled;
      input.addEventListener('input',() => {dirty = true;});input.addEventListener('change',() => {dirty = true;});
      fields[key] = input;cell.append(caption,input);row.append(cell);
    }
    const remove = dockerElement('button','secondary service-port-remove','Supprimer','remove');remove.type = 'button';remove.disabled = disabled;remove.setAttribute('aria-label','Supprimer cette correspondance');
    remove.addEventListener('click',() => {group.rows.delete(row);row.remove();dirty = true;group.add.disabled = disabled || group.rows.size >= 64;});row.append(remove);
    group.rows.set(row,fields);group.list.append(row);group.add.disabled = disabled || group.rows.size >= 64;
  }
  for (const c of d?.containers || []) {
    if (c.network === 'host') continue;
    const section = dockerElement('fieldset','service-port-editor');section.dataset.container = c.id;
    section.append(dockerElement('legend','',d!.containers.length > 1 ? c.id + ' · Ports' : 'Ports'));
    const list = dockerElement('div','service-port-list'),add = dockerElement('button','secondary service-port-add','Ajouter un port','plus');add.type = 'button';
    const group = {container:c,list,add,rows:new Map()};groups.set(c.id,group);
    add.addEventListener('click',() => {dirty = true;addRow(group);});section.append(list,add);
    if (c.local_ports?.length) section.append(dockerElement('p','hint','Accès locaux conservés : ' + c.local_ports.map(p => p.host + ' → ' + p.container).join(', ') + '.'));
    node.append(section);
  }
  parent.append(node);
  const editor = {
    groups,
    load(values: Record<string, string> = {}, overrides: Record<string, API.DeployServicePort[]> = {}, members: API.DeployServiceContainerStatus[] = []) {
      if (dirty) return;
      const next = JSON.stringify([values,overrides]);if (signature === next) return;signature = next;
      const defaults = Object.fromEntries((d?.parameters || []).map(p => [p.id,values[p.id] ?? p.default]));
      for (const [id,group] of groups) {
        group.list.replaceChildren();group.rows.clear();
        const ports = overrides?.[id] ?? group.container.ports ?? [];
        for (const port of ports) {let host = String(port.host);for (const [key,value] of Object.entries(defaults)) host = host.replaceAll('{{' + key + '}}',value);addRow(group,{...port,host});}
        group.add.disabled = disabled || group.rows.size >= 64;
      }
      migration.hidden = !members.some(c => c.network === 'host' && groups.has(c.id));
    },
    observe(members: API.DeployServiceContainerStatus[] = []) {migration.hidden = !members.some(c => c.network === 'host' && groups.has(c.id));},
    collect() {
      const ports: Record<string, API.DeployServicePort[]> = {};
      for (const [id,group] of groups) {
        ports[id] = [];
        for (const fields of group.rows.values()) {
          if (!Object.values(fields).every(input => input.reportValidity())) return null;
          ports[id].push({host:fields.host.value,container:Number(fields.container.value),protocol:fields.protocol.value,address:fields.address.value});
        }
      }
      return ports;
    },
    setDisabled(value: boolean) {disabled = value;for (const input of node.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('input,select,button')) input.disabled = value;for (const group of groups.values()) group.add.disabled = value || group.rows.size >= 64;}
  };
  editor.load();return editor;
}
let installFields: ParameterFields = new Map(), installVersions = new Map<string, HTMLInputElement>(),installPorts: ReturnType<typeof portFields> | null = null;
function selectedService() { return serviceCatalog.find(item => item.id === el('service-type').value); }
function fillServiceInstall() {
  const selected = selectedService(), d = selected?.definition;
  const status = serviceUIState?.services?.find(item => item.id === selected?.id);
  renderServiceSetup(selected,status);
  setText(el('service-error'),''); el('service-error').hidden = true;
  installFields = parameterFields(el('service-parameters'),serviceParameters(d),{},'install');
  el('service-ports').replaceChildren();installPorts = portFields(el('service-ports'),d!,'install-ports');
  installVersions = new Map();
  const multiple = d?.containers?.length! > 1;
  el('service-version').hidden = multiple;
  (document.querySelector<HTMLElement>('label[for="service-version"]'))!.hidden = multiple;
  const rows = [];
  if (multiple) for (const c of d!.containers) {
    const row = dockerElement('div'), label = dockerElement('label','',c.id + ' · version de l’image'), input = document.createElement('input');
    input.id = 'install-version-' + c.id; label.htmlFor = input.id; input.maxLength = 512; input.placeholder = c.image;
    installVersions.set(c.id,input); row.append(label,input); rows.push(row);
  }
  el('service-versions').replaceChildren(...rows);
  updateServiceInstallControls();
}
function renderServiceSetup(selected: API.DeployServiceDefinition | undefined, status: API.DeployServiceStatus | undefined) {
  const hint = (!status?.config_ready && selected?.setup_hint) || selected?.definition?.setup_hint || '';
  el('service-setup').hidden = !hint;setText(el('service-setup-text'),hint);
}
function updateServiceInstallControls() {
  const selected = selectedService();
  const status = serviceUIState?.services?.find(item => item.id === selected?.id);
  renderServiceSetup(selected,status);
  const busy = !serviceUIState || serviceUIState.observation || !serviceUIState.installation?.enabled || operationBusy(serviceUIState);
  const blocked = busy || !selected || !!status?.observation_busy || ['conflict','unavailable','busy'].includes(status?.status!) || (!!selected?.setup_hint && !status?.config_ready);
  el('service-type').disabled = busy;
  el('service-version').disabled = blocked;
  for (const input of [...installFields.values(),...installVersions.values()]) input.disabled = blocked;
  installPorts?.setDisabled(blocked);
  el('service-install').disabled = blocked;
}
async function installCatalogService() {
  const selected = selectedService(); if (!selected || actionPending()) return;
  const parameters = collectParameters(installFields); if (!parameters) return;
  const body: Partial<API.DeployServiceRequest> = {};if (Object.keys(parameters).length) body.parameters = parameters;
  const ports = installPorts?.collect();if (ports === null) return;if (ports && Object.keys(ports).length) body.ports = ports;
  if (installVersions.size) { body.versions = {}; for (const [key,input] of installVersions) if (input.value.trim()) body.versions[key] = input.value.trim(); }
  else if (el('service-version').value.trim()) body.version = el('service-version').value.trim();
  if (await runAction('/api/v1/services/' + encodeURIComponent(selected.id) + '/install',body,'service-error')) {for (const input of installFields.values()) if (input.dataset.secret) input.value = '';el('service-dialog').close();}
}
// One presentation for managed services, standalone containers and Compose members.
function serviceCardFrame(key: string, heading: 'h2' | 'h3' = 'h2') {
  const node = dockerElement('section','activity service-panel service-card');node.id = 'service-' + key;
  const head = dockerElement('div','section-head'),title = dockerElement('div','instance-title');
  const name = dockerElement(heading),state = dockerElement('span','pill'),links = dockerElement('div','service-web-links');name.id = key + '-title';state.id = key + '-state';const badge = dockerElement('div','service-state');badge.append(state,links);title.append(name,badge);head.append(title);
  const resource = dockerElement('dl','service-resources');resource.id = key + '-resources';resource.setAttribute('aria-label','Ressources du service');
  function metric(label: string, suffix: string, withBar: boolean) {
    const row = dockerElement('div'),detail = dockerElement('dd'),value = dockerElement('span','','—');value.id = key + '-' + suffix;detail.append(value);
    let bar: HTMLProgressElement | undefined;
    if (withBar) {bar = dockerElement('progress');bar.id = key + '-' + suffix + '-meter';bar.max = 100;bar.value = 0;bar.hidden = true;bar.setAttribute('aria-label','Utilisation ' + label);detail.append(bar);}
    row.append(dockerElement('dt','',label),detail);resource.append(row);return {value,bar};
  }
  const cpu = metric('CPU','cpu',true),memory = metric('RAM','memory',true),disk = metric('Disque','disk',false);head.append(resource);
  const ports = dockerElement('p','hint service-ports');ports.hidden = true;
  const bottom = dockerElement('div','service-bottom'),lifecycle = dockerElement('div','instance-actions service-actions service-lifecycle');
  const details = dockerElement('details','service-maintenance'),advanced = dockerElement('div','instance-actions service-actions');details.append(dockerElement('summary','','Images et configuration'),advanced);bottom.append(lifecycle,details);
  const error = dockerElement('p','notice error');error.id = 'service-error-' + key;error.setAttribute('role','alert');error.hidden = true;
  node.append(head,ports,bottom,error);
  return {node,head,name,state,links,resource,cpu,memory,disk,ports,bottom,lifecycle,details,advanced,error};
}
// Keep DOM, visual and keyboard order identical, regardless of creation order or member count.
const serviceActionOrder = ['web','info','start','stop','restart','logs','members','recreate','update','remove'];
const serviceActionIcons: Record<string, string> = {start:'start',stop:'stop',restart:'restart',logs:'logs',members:'members',recreate:'recreate',update:'download',remove:'remove'};
function appendServiceAction(card: ServiceCard, action: string, node: HTMLElement) {
  const target = ['web','info'].includes(action) ? card.links : ['recreate','update','remove'].includes(action) ? card.advanced : card.lifecycle;
  const rank = serviceActionOrder.indexOf(action);
  node.dataset.serviceAction = action;
  if (serviceActionIcons[action]) node.dataset.icon = serviceActionIcons[action];
  const next = [...target.children].find(child => serviceActionOrder.indexOf(((child as HTMLElement).dataset.serviceAction)!) > rank);
  target.insertBefore(node,next || null);
}
function serviceMembersDisclosure(card: ServiceCard, list: HTMLElement) {
  const button = dockerElement('button','secondary service-members-toggle');button.type = 'button';
  list.id = card.node.id + '-containers';list.hidden = true;
  button.setAttribute('aria-controls',list.id);button.setAttribute('aria-expanded','false');
  button.addEventListener('click',() => {list.hidden = !list.hidden;button.setAttribute('aria-expanded',String(!list.hidden));});
  appendServiceAction(card,'members',button);card.node.append(list);return button;
}
function renderServiceFrame(card: ServiceCard, service: ServicePresentation) {
  renderContainerInfoButton(card,service);
  const names: Record<string, string> = {'not-installed':'Non installé',running:'Actif',exited:'Arrêté',created:'Prêt à démarrer',paused:'En pause',missing:'Conteneur absent',partial:'Partiellement actif',pending:'Opération à reprendre',busy:'Actualisation en attente',unavailable:'Indisponible',conflict:'À vérifier',restarting:'Redémarrage',dead:'En erreur',interrupted:'À reprendre'};
  setText(card.name,service.name);setText(card.state,names[service.status] || service.status || 'Indisponible');
  card.state.className = 'pill' + (service.status === 'busy' ? ' neutral' : service.status === 'running' ? '' : ' warn');
  card.state.title = service.observation_busy ? 'Dernier relevé ; actualisation après l’opération en cours' : '';
  const image = service.pending_image || service.image || '';
  const tooltip = image ? [...new Set([image,service.pinned_image].filter(Boolean))].join('\n') : '';
  if (card.name.title !== tooltip) card.name.title = tooltip;
  setText(card.ports,service.ports || '');card.ports.hidden = !service.ports;
  const r = service.resources,running = service.status === 'running';
  setText(card.cpu.value,running && isFiniteNumber(r?.cpu_percent) ? number(r.cpu_percent) + ' %' : '—');
  setText(card.memory.value,running && isFiniteNumber(r?.memory_bytes) ? memorySize(r.memory_bytes) : '—');
  setText(card.disk.value,diskAvailable(service.disk) ? memorySize(service.disk.bytes) : '—');
  renderServiceMeters(card.cpu.bar!,card.memory.bar!,service);
  card.disk.value.title = diskAvailable(service.disk) ? 'Mesuré le ' + date(service.disk.sampled_at) : 'Mesure indisponible';
  if (service.error) {setText(card.error,service.error);card.error.hidden = false;card.error.dataset.observation = 'true';}
  else if (card.error.dataset.observation) {card.error.hidden = true;delete card.error.dataset.observation;}
}
function memberResources(members: {status: string; resources?: API.DockerResources | null}[]) {
  if (!members.length) return null;
  const available = (key: keyof API.DockerResources) => members.every(member => member.status === 'running' && isFiniteNumber(member.resources?.[key]));
  return {cpu_percent:available('cpu_percent') ? Math.min(100,members.reduce((sum,c)=>sum+c.resources!.cpu_percent!,0)) : null,memory_bytes:available('memory_bytes') ? members.reduce((sum,c)=>sum+c.resources!.memory_bytes!,0) : null};
}
function serviceWebURL(web: API.DeployServiceWeb | null | undefined, member: API.DeployServiceContainerStatus | undefined) {
  if (!web || !member || member.status !== 'running') return '';
  const url = new URL(window.location.href);
  url.protocol = web.scheme === 'https' ? 'https:' : 'http:';
  let port: string | number = web.port;
  if (member.network !== 'host') {
    const binding = (member.ports || []).find(p => p.container === web.port && (!p.protocol || p.protocol === 'tcp') && (['0.0.0.0','::'].includes(p.address!) || p.address === url.hostname.replace(/^\[|\]$/g,'') || ((!p.address || p.address === '127.0.0.1' || p.address === '::1') && ['localhost','127.0.0.1','[::1]'].includes(url.hostname))));
    if (!binding) return '';
    port = binding.host;
  }
  if (!/^\d+$/.test(String(port)) || Number(port) < 1 || Number(port) > 65535) return '';
  url.port = String(port);url.pathname = web.path || '/';url.search = '';url.hash = '';url.username = '';url.password = '';
  return url.href;
}
function catalogCard(definition: API.DeployServiceDefinition) {
  const d = definition.definition!;
  const signature = JSON.stringify(definition);
  if (catalogCards.get(d.id)?.signature === signature) return catalogCards.get(d.id)!;
  const card = serviceCardFrame(d.id);card.node.dataset.service = d.id;
  const members = new Map<string, MemberCard>(),multiple = d.containers.length > 1;
  const list = dockerElement('div','service-members');
  const versionInputs = new Map<string, HTMLInputElement>();
  for (const c of d.containers) {
    const member = multiple ? serviceCardFrame('member:' + d.id + ':' + c.id,'h3') : card;
    const row = multiple ? member.node : dockerElement('div','catalog-member');row.dataset.member = c.id;
    if (multiple) {row.classList.add('catalog-member');member.details.hidden = true;list.append(row);}
    else {card.ports.before(row);row.append(card.ports);}
    const logs = dockerElement('button','secondary','Lire les journaux');logs.id = d.id + '-logs-' + c.id;
    logs.addEventListener('click',() => openServiceLogs('service:' + d.id + ':' + c.id));appendServiceAction(member,'logs',logs);
    const config = dockerElement('div','network-form catalog-image');
    const label = dockerElement('label','',multiple ? c.id + ' · version de l’image' : 'Version de l’image'),input = document.createElement('input');input.maxLength = 512;input.placeholder = c.image;input.id = 'version-' + d.id + '-' + c.id;label.htmlFor = input.id;
    const history = dockerElement('ul','image-history');history.id = 'history-' + d.id + '-' + c.id;
    config.append(label,input,history);card.details.insertBefore(config,card.advanced);versionInputs.set(c.id,input);
    const web = dockerElement('a','service-web-link');web.id = d.id + '-web-' + c.id;web.target = '_blank';web.rel = 'noopener noreferrer';web.hidden = true;
    web.title = 'Ouvrir l’interface de ' + d.name + (multiple ? ' (' + c.id + ')' : '') + ' dans un nouvel onglet';web.setAttribute('aria-label',web.title);
    const icon = document.createElementNS('http://www.w3.org/2000/svg','svg');icon.setAttribute('viewBox','0 0 24 24');icon.setAttribute('aria-hidden','true');
    const path = document.createElementNS('http://www.w3.org/2000/svg','path');path.setAttribute('d','M10 13a5 5 0 0 0 7 .5l3-3a5 5 0 0 0-7-7l-2 2M14 11a5 5 0 0 0-7-.5l-3 3a5 5 0 0 0 7 7l2-2');icon.append(path);web.append(icon);appendServiceAction(card,'web',web);
    members.set(c.id,{...member,row,logs,history,web});
  }
  const form = dockerElement('form','network-form'),fields = parameterFields(form,serviceParameters(d),{},'config-' + d.id);
  const ports = portFields(form,d,'config-ports-' + d.id);
  const save = dockerElement('button','secondary','Appliquer la configuration','save');save.type = 'submit';form.append(save);form.hidden = (!fields.size && !ports.groups.size) || !(definition.actions || []).includes('configure');card.details.insertBefore(form,card.advanced);
  const buttons = new Map<string, HTMLButtonElement>();
  for (const action of ['start','stop','restart','recreate','update','remove']) {
    if (!(definition.actions || []).includes(action)) continue;
    const label = action === 'update' && !multiple ? 'Mettre à jour l’image' : serviceLabels[action];
    const button = dockerElement('button',action === 'start' ? '' : action === 'remove' ? 'secondary danger' : 'secondary',label);button.id = d.id + '-' + action;
    button.addEventListener('click',() => catalogServiceAction(d.id,action));buttons.set(action,button);
    appendServiceAction(card,action,button);
  }
  form.addEventListener('submit',event => {event.preventDefault();catalogServiceAction(d.id,'configure');});
  if (multiple) setText(serviceMembersDisclosure(card,list),'Conteneurs (' + d.containers.length + ')');
  const result = Object.assign(card,{members,buttons,fields,ports,versionInputs,save,signature,loaded:false});catalogCards.set(d.id,result);return result;
}
async function catalogServiceAction(id: string, action: string, extra: Partial<API.DeployServiceRequest> = {}) {
  if (actionPending()) return;
  const card = catalogCards.get(id), status = serviceUIState?.services?.find(item => item.id === id);
  const confirm = ['recreate','update','remove','configure','revert'].includes(action);
  if (confirm && !await confirmAction((serviceLabels[action] || 'Revenir à cette image') + ' · ' + (status?.name || id) + ' ?\nLe service sera interrompu. Les données actuelles et les volumes sont conservés.')) return;
  const body: Partial<API.DeployServiceRequest> = {...extra}; if (confirm) body.confirm = true;
  if (action === 'configure' && !status?.pending) {const parameters = collectParameters(card!.fields),ports = card!.ports.collect();if (!parameters || !ports) return;if (Object.keys(parameters).length) body.parameters = parameters;if (Object.keys(ports).length) body.ports = ports;}
  if (action === 'update' && !status?.pending) { body.versions = {};for (const [key,input] of card!.versionInputs) if (input.value.trim()) body.versions[key] = input.value.trim(); }
  if (status?.pending) { delete body.parameters;delete body.ports;delete body.versions;delete body.image;delete body.container; }
  if (await runAction('/api/v1/services/' + encodeURIComponent(id) + '/' + action,body,card!.error.id)) {for (const input of card!.versionInputs.values()) input.value = '';for (const input of card!.fields.values()) if (input.dataset.secret) input.value = '';}
}
function renderCatalogServices(s: API.WebStatus) {
  serviceUIState = s;
  serviceCatalog = s.service_catalog || [];
  const definitions = serviceCatalog.filter(item => item.definition);
  for (const item of definitions) for (const action of item.actions || []) kinds[item.id + '-' + action] = (({install:'Installation',start:'Démarrage',stop:'Arrêt',restart:'Redémarrage',recreate:'Recréation',update:'Mise à jour',remove:'Retrait',configure:'Configuration',revert:'Changement d’image'} as Record<string, string>)[action] || action) + ' · ' + item.name;
  const previous = el('service-type').value;
  const options = definitions.map(item => {const option = dockerElement('option','',item.name || item.definition!.name);option.value = item.id;option.disabled = !!s.services?.find(status => status.id === item.id)?.installed;return option;});
  setChildren(el('service-type'),options);
  if (options.some(option => option.value === previous)) el('service-type').value = previous;
  el('services-add-open').disabled = s.observation || operationBusy(s) || !s.installation?.enabled || (s.services || []).some(item => item.observation_busy) || !options.some(option => !option.disabled);
  const catalogError = serviceCatalog.find(item => item.error)?.error || '';
  setText(el('service-catalog-error'),catalogError);el('service-catalog-error').hidden = !catalogError;
  updateServiceInstallControls();
  const nodes = [],logOptions = [];
  for (const definition of definitions) {
    const status = s.services?.find(item => item.id === definition.id)!,existingCard = catalogCards.get(definition.id);
    if (!status?.installed && !status?.error && !(status?.observation_busy && existingCard)) continue;
    const d = definition.definition!,card = catalogCard(definition);nodes.push(card.node);
    const blocked = s.observation || operationBusy(s) || !s.installation?.enabled || !!status?.observation_busy || ['busy','unavailable','conflict'].includes(status?.status);
    const multiple = d!.containers.length > 1;
    const members = (status?.containers || (multiple ? [] : [{...status,id:d!.containers[0].id}])) as API.DeployServiceContainerStatus[];
    const pending = !!status?.pending || !!status?.pending_image;
    renderServiceFrame(card,{...status,name:d!.name,image:multiple ? '' : status?.image || members[0]?.image,pending_image:multiple ? '' : status?.pending_image,resources:multiple ? memberResources(members) : status?.resources || members[0]?.resources});
    if (!card.loaded && status && !status.observation_busy) {for (const [key,input] of card.fields) if (!input.dataset.secret) input.value = status.parameters?.[key] ?? input.value;card.ports.load(status.parameters,status.ports,members);card.loaded = true;}
    if (status && !status.observation_busy && !pending) card.ports.load(status.parameters,status.ports,members);
    card.ports.observe(members);
    for (const input of [...card.fields.values(),...card.versionInputs.values()]) input.disabled = blocked || pending;
    card.save.disabled = blocked || pending;
    card.ports.setDisabled(blocked || pending);
    for (const [action,button] of card.buttons) {button.disabled = blocked || (pending && !['recreate','update','remove'].includes(action)) || (!!definition.setup_hint && !status?.config_ready && !['stop','remove'].includes(action));button.hidden = action === 'start' ? status?.status === 'running' : action === 'stop' || action === 'restart' ? !['running','restarting'].includes(status?.status) : false;}
    for (const c of d!.containers) {
      const member = members.find(item => item.id === c.id),row = card.members.get(c.id);
      const ports = member?.network === 'host' ? 'Réseau hôte' : (member?.ports || status?.ports?.[c.id] || c.ports || []).map(port => {let host = String(port.host);for (const [key,value] of Object.entries(status?.parameters || {})) host = host.replaceAll('{{' + key + '}}',value);return (port.address || '127.0.0.1') + ':' + host + ' → ' + port.container + '/' + (port.protocol || 'tcp');}).join(' · ');
      renderServiceFrame(row!,{...member,name:multiple ? c.id : d!.name,status:multiple ? member?.status || 'missing' : status?.status,image:multiple ? member?.image || c.image : status?.image || member?.image || c.image,pending_image:status?.pending_image,pinned_image:member?.pinned_image || status?.pinned_image,resources:member?.resources || (!multiple ? status?.resources : null),disk:multiple ? null : status?.disk,ports,observation_busy:status?.observation_busy,error:multiple ? '' : status?.error});
      const webURL = serviceWebURL(c.web,member);row!.web.hidden = !webURL;if (webURL) row!.web.href = webURL;else row!.web.removeAttribute('href');
      row!.logs.disabled = blocked || !member || member.status === 'missing';
      const option = dockerElement('option','',d!.name + (multiple ? ' / ' + c.id : ''));option.value = 'service:' + d!.id + ':' + c.id;logOptions.push(option);
      const images = member?.image_history || (!multiple ? status?.image_history : []) || [];
      const signature = JSON.stringify(images);
      if (row!.history.dataset.signature !== signature) {
        const historyNodes = images.map(image => {const li = dockerElement('li'),identity = dockerElement('div'),reference = dockerElement('strong','',image.reference),digest = dockerElement('span','image-reference',image.pinned_image),button = dockerElement('button','secondary','Revenir à cette image','undo');identity.append(reference,digest);button.addEventListener('click',() => catalogServiceAction(d!.id,'revert',{container:c.id,image:image.pinned_image}));li.append(identity,button);return li;});
        if (!historyNodes.length) historyNodes.push(dockerElement('li','hint','Aucune image précédente.'));
        setChildren(row!.history,historyNodes);row!.history.dataset.signature = signature;
      }
      for (const button of row!.history.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('button')) button.disabled = blocked || pending || !(definition.actions || []).includes('revert');
    }
  }
  setChildren(el('catalog-services'),nodes);
  const select = el('logs-source'),current = select.value,group = el('logs-services');
  const prior = [...group.querySelectorAll('option')].find(option => option.value === current);
  if (prior && !logOptions.some(option => option.value === current)) {const option = prior.cloneNode(true) as HTMLOptionElement;option.disabled = true;logOptions.push(option);}
  setChildren(group,logOptions);group.hidden = !logOptions.length;select.value = current;
}

// Explicit reads only. Details are never polled or stored in browser storage.
let containerInfoRequest: AbortController | null = null, containerInfoID = '', containerInfoGeneration = 0;
const containerEnvironmentRequests = new Map<EnvironmentField, AbortController>(), containerEnvironmentFields = new Set<EnvironmentField>();
const containerInfoDialog = el('container-info-dialog');
function maskContainerEnvironment(field: EnvironmentField) {
  field.input.value = '';field.input.rows = 1;field.input.placeholder = '********';field.revealed = false;
  field.button.textContent = 'Afficher';field.button.setAttribute('aria-pressed','false');
  field.button.setAttribute('aria-label','Afficher la valeur de '+field.name);
}
function clearContainerEnvironment() {
  containerInfoGeneration++;
  for (const controller of containerEnvironmentRequests.values()) controller.abort();
  containerEnvironmentRequests.clear();
  for (const field of containerEnvironmentFields) maskContainerEnvironment(field);
  containerEnvironmentFields.clear();
}
async function toggleContainerEnvironment(field: EnvironmentField) {
  if (field.revealed) {maskContainerEnvironment(field);return;}
  if (containerEnvironmentRequests.has(field) || !containerInfoDialog.open || !session.authenticated || document.hidden) return;
  const controller = new AbortController(), id = containerInfoID, generation = containerInfoGeneration, authGeneration = session.generation;
  containerEnvironmentRequests.set(field,controller);field.button.disabled = true;field.button.textContent = 'Lecture…';field.error.hidden = true;
  try {
    const result = await post<API.EnvironmentValue>('/api/v1/containers/'+encodeURIComponent(id)+'/environment/reveal',{index:field.index,name:field.name},{signal:AbortSignal.any([controller.signal,AbortSignal.timeout(10000)])});
    if (controller.signal.aborted || generation !== containerInfoGeneration || authGeneration !== session.generation || !session.authenticated || !containerInfoDialog.open || document.hidden || containerInfoID !== id || !field.input.isConnected) return;
    if (result.index !== field.index || result.name !== field.name || typeof result.value !== 'string') throw new Error('Variable d’environnement indisponible ; actualisez la configuration.');
    field.input.value = result.value;field.input.rows = Math.min(4,Math.max(1,result.value.split('\n').length));field.input.placeholder = 'Valeur vide';field.revealed = true;
    field.button.textContent = 'Masquer';field.button.setAttribute('aria-pressed','true');
    field.button.setAttribute('aria-label','Masquer la valeur de '+field.name);
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    if (!controller.signal.aborted && generation === containerInfoGeneration && containerInfoDialog.open) {
      maskContainerEnvironment(field);field.error.textContent = error.message;field.error.hidden = false;
    }
  } finally {
    if (containerEnvironmentRequests.get(field) === controller) {containerEnvironmentRequests.delete(field);field.button.disabled = false;}
  }
}
function containerEnvironmentSection(environment: {index: number; name: string; empty: boolean}[] | undefined) {
  const section = hardwareSection('Variables d’environnement',environment?.length ? [] : [['Variables','Aucune']]);
  for (const entry of environment || []) {
    const row = dockerElement('div'), name = dockerElement('dt','',entry.name || '(nom vide)'), value = dockerElement('dd');
    if (entry.empty) value.textContent = 'Valeur vide';
    else {
      const wrapper = dockerElement('div','network-secret-field'), input = document.createElement('textarea');
      input.id = 'container-env-'+entry.index;input.readOnly = true;input.autocomplete = 'off';input.spellcheck = false;input.dataset.secret = 'true';
      input.setAttribute('aria-label','Valeur de '+entry.name);
      const button = dockerElement('button','secondary',undefined,'eye');button.type = 'button';button.setAttribute('aria-controls',input.id);
      const error = dockerElement('p','notice error');error.hidden = true;error.setAttribute('role','alert');
      const field: EnvironmentField = {input,button,error,index:entry.index,name:entry.name};maskContainerEnvironment(field);containerEnvironmentFields.add(field);
      button.addEventListener('click',()=>toggleContainerEnvironment(field));
      input.addEventListener('click',async()=>{if (!field.revealed) toggleContainerEnvironment(field);});
      wrapper.append(input,button);value.append(wrapper,error);
    }
    row.append(name,value);(section.querySelector<HTMLElement>('dl'))!.append(row);
  }
  return section;
}
function updateContainerInfoButton(button: HTMLButtonElement, id: string | undefined, name: string) {
  const valid = /^[a-f0-9]{64}$/.test(id || '');
  button.hidden = !valid;button.dataset.containerInfo = valid ? id : '';
  button.title = 'Configuration du conteneur ' + (name || '');button.setAttribute('aria-label',button.title);
  button.setAttribute('aria-haspopup','dialog');
}
function renderContainerInfoButton(card: ServiceCard, service: ServicePresentation) {
  const id = service.container_id || (card.node.dataset.container ? service.id : '');
  if (!card.info && /^[a-f0-9]{64}$/.test(id || '')) {
    card.info = dockerElement('button','container-info-button',undefined,'info');card.info.type = 'button';
    appendServiceAction(card,'info',card.info);
  }
  if (card.info) updateContainerInfoButton(card.info,id,service.name);
}
function renderContainerInfo(d: API.DockerContainerDetails) {
  const c = d.Config || {}, h = d.HostConfig || {}, state = d.State || {};
  const list = (values: string[] | null | undefined) => values?.length ? values.join(', ') : 'Aucun';
  const yes = (value: boolean | null | undefined) => value === true ? 'Oui' : value === false ? 'Non' : 'Non disponible';
  const size = (value: number | null | undefined) => (value ?? 0) > 0 ? memorySize(value!) : 'Aucune limite';
  const timestamp = (value: string | undefined) => value && !value.startsWith('0001-') ? date(value) : '—';
  const section = (title: string, pairs: (string | number)[][]) => hardwareSection(title,pairs as [string, string | number][]);
  const sections = [section('Conteneur',[
    ['Nom',(d.Name || '').replace(/^\//,'')],['ID Docker',d.Id],['Image',c.Image || 'Non disponible'],['ID de l’image',d.Image],
    ['État',state.Status || 'Non disponible'],['Santé',state.Health?.Status || 'Non définie'],
    ['Créé le',timestamp(d.Created)],['Dernier démarrage',timestamp(state.StartedAt)],
    ['Redémarrage automatique',h.RestartPolicy?.Name || 'no'],
    ...(h.RestartPolicy?.MaximumRetryCount > 0 ? [['Tentatives maximales',h.RestartPolicy.MaximumRetryCount]] : []),
    ['Redémarrages après échec',d.RestartCount ?? 'Non disponible']
  ])];
  const mounts = (d.Mounts || []).map(m => [m.Source || m.Name || 'Mémoire temporaire',m.Destination + '\n' + [m.Type,m.Name && m.Type === 'volume' ? m.Name : '',m.RW ? 'Lecture / écriture' : 'Lecture seule',m.Mode,m.Propagation].filter(Boolean).join(' · ')]);
  for (const [target,options] of Object.entries(h.Tmpfs || {})) if (!(d.Mounts || []).some(m=>m.Destination === target)) mounts.push(['Mémoire temporaire',target + (options ? '\n' + options : '')]);
  sections.push(section('Montages · hôte → conteneur',mounts.length ? mounts : [['Montages','Aucun']]));
  const ports = [];
  for (const port of [...new Set([...Object.keys(c.ExposedPorts || {}),...Object.keys(h.PortBindings || {})])].sort()) {
    const bindings = h.PortBindings?.[port] || [];
    ports.push([port,bindings.length ? bindings.map(b=> (b.HostIp?.includes(':') ? '['+b.HostIp+']' : b.HostIp || '0.0.0.0') + ':' + (b.HostPort || 'Automatique')).join('\n') : 'Non publié']);
  }
  const networks = [];
  for (const [name,n] of Object.entries(d.NetworkSettings?.Networks || {}).sort(([a],[b])=>a.localeCompare(b))) networks.push([name,[n.IPAddress,n.GlobalIPv6Address,n.Gateway ? 'Passerelle '+n.Gateway : '',n.IPv6Gateway ? 'Passerelle IPv6 '+n.IPv6Gateway : '',n.Aliases?.length ? 'Alias : '+n.Aliases.join(', ') : ''].filter(Boolean).join('\n') || 'Aucune adresse Docker']);
  sections.push(section('Réseau et ports',[
    ['Mode réseau',h.NetworkMode || 'Non disponible'],...networks,
    ['DNS personnalisés',list(h.Dns)],['Recherche DNS',list(h.DnsSearch)],['Hôtes supplémentaires',list(h.ExtraHosts)],
    ...ports,...(h.NetworkMode === 'host' ? [['Ports','Réseau partagé avec l’hôte ; aucune publication Docker nécessaire.']] : !ports.length ? [['Ports publiés','Aucun']] : [])
  ]));
  sections.push(section('Droits et sécurité',[
    ['Utilisateur',c.User || 'root (UID 0, par défaut)'],['Groupes supplémentaires',list(h.GroupAdd)],
    ['Mode privilégié (--privileged)',yes(h.Privileged)],['Racine en lecture seule (--read-only)',yes(h.ReadonlyRootfs)],
    ['Capacités ajoutées (--cap-add)',list(h.CapAdd)],['Capacités retirées (--cap-drop)',list(h.CapDrop)],
    ['Options de sécurité',list(h.SecurityOpt)],['Profil AppArmor',d.AppArmorProfile || 'Non défini'],
    ['Périphériques',h.Devices?.length ? h.Devices.map(x=>x.PathOnHost+' → '+x.PathInContainer+' ('+x.CgroupPermissions+')').join('\n') : 'Aucun accès explicite'],
    ['Règles périphériques',list(h.DeviceCgroupRules)]
  ]));
  sections.push(containerEnvironmentSection(c.Env));
  const limits = document.createElement('details');limits.className = 'container-info-advanced';
  limits.append(dockerElement('summary','','Limites et exécution'),section('Ressources',[
    ['Limite RAM',size(h.Memory)],['Réservation RAM',h.MemoryReservation > 0 ? memorySize(h.MemoryReservation) : 'Aucune'],
    ['RAM + swap',h.MemorySwap === -1 ? 'Illimité' : h.MemorySwap > 0 ? memorySize(h.MemorySwap) : 'Défaut Docker'],
    ['Limite CPU',h.NanoCpus > 0 ? number(h.NanoCpus / 1e9,2)+' CPU' : h.CpuQuota > 0 && h.CpuPeriod > 0 ? number(h.CpuQuota / h.CpuPeriod,2)+' CPU' : h.CpuQuota > 0 ? 'Quota '+h.CpuQuota+' µs' : 'Aucune limite'],
    ['Poids CPU',h.CpuShares || 'Défaut Docker'],['CPU autorisés',h.CpusetCpus || 'Tous'],
    ['Nœuds mémoire',h.CpusetMems || 'Tous'],['Processus maximum',h.PidsLimit! > 0 ? h.PidsLimit! : 'Défaut Docker / illimité'],
    ['Mémoire partagée (/dev/shm)',h.ShmSize > 0 ? memorySize(h.ShmSize) : 'Non disponible']
  ]),section('Exécution et isolation',[
    ['Nom d’hôte',c.Hostname || 'Défaut Docker'],['Répertoire de travail',c.WorkingDir || '/'],
    ['Runtime',h.Runtime || 'Défaut Docker'],['Processus init (--init)',yes(h.Init)],['Terminal TTY',yes(c.Tty)],
    ['Suppression à l’arrêt (--rm)',yes(h.AutoRemove)],['Délai d’arrêt',c.StopTimeout == null ? 'Défaut Docker' : c.StopTimeout+' s'],
    ['Pilote de journaux',h.LogConfig?.Type || 'Défaut Docker'],
    ...[['PID',h.PidMode],['IPC',h.IpcMode],['UTS',h.UTSMode],['Utilisateurs',h.UsernsMode],['Cgroup',h.CgroupnsMode]].map(([label,value])=>['Isolation '+label,value || 'Défaut Docker']),
    ['Dernier code de sortie',state.ExitCode ?? 'Non disponible'],['Arrêt par manque de mémoire',yes(state.OOMKilled)]
  ]));
  sections.push(limits);el('container-info-content').replaceChildren(...sections);
}
async function refreshContainerInfo() {
  if (!containerInfoDialog.open || !containerInfoID) return;
  clearContainerEnvironment();
  containerInfoRequest?.abort();const controller = new AbortController();containerInfoRequest = controller;
  const id = containerInfoID, generation = session.generation;
  el('container-info-refresh').disabled = true;el('container-info-error').hidden = true;
  el('container-info-content').replaceChildren();setText(el('container-info-message'),'Lecture de la configuration Docker…');
  try {
    const details = await request<API.DockerContainerDetails>('/api/v1/containers/'+encodeURIComponent(id)+'/info',{signal:AbortSignal.any([controller.signal,AbortSignal.timeout(10000)])});
    if (controller.signal.aborted || !containerInfoDialog.open || generation !== session.generation || containerInfoID !== id) return;
    renderContainerInfo(details);setText(el('container-info-message'),'Configuration relevée le '+date(new Date().toISOString()));
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    if (!controller.signal.aborted && containerInfoDialog.open && generation === session.generation) {
      setText(el('container-info-message'),'');setText(el('container-info-error'),error.message);el('container-info-error').hidden = false;
    }
  } finally {if (containerInfoRequest === controller) {containerInfoRequest = null;el('container-info-refresh').disabled = false;}}
}
document.addEventListener('click',event=>{
  const button = (event.target as Element).closest<HTMLButtonElement>('button[data-container-info]');
  if (!button || !session.authenticated || !/^[a-f0-9]{64}$/.test(button.dataset.containerInfo!)) return;
  containerInfoID = button.dataset.containerInfo!;setText(el('container-info-title'),button.title);
  containerInfoDialog.showModal();refreshContainerInfo();
});
el('container-info-refresh').addEventListener('click',refreshContainerInfo);
el('container-info-close').addEventListener('click',()=>containerInfoDialog.close());
containerInfoDialog.addEventListener('close',()=>{
  clearContainerEnvironment();
  containerInfoRequest?.abort();containerInfoRequest = null;containerInfoID = '';
  el('container-info-content').replaceChildren();setText(el('container-info-message'),'');setText(el('container-info-error'),'');
});
window.addEventListener('jeego-auth',()=>{
  clearContainerEnvironment();
  containerInfoDialog.close();
  for (const button of document.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('button[data-container-info]')) {button.hidden = true;button.dataset.containerInfo = '';}
});
document.addEventListener('visibilitychange',()=>{if (document.hidden) {clearContainerEnvironment();containerInfoDialog.close();}});

// Machine inventory is requested on demand, never by status polling.
let hardwareRequest: AbortController | null = null;
const hardwareDialog = el('hardware-dialog');
function hardwareSection(title: string, pairs: [string, string | number][]) {
  const section = document.createElement('section'); section.className = 'hardware-section';
  const heading = document.createElement('h3'); heading.textContent = title;
  const dl = document.createElement('dl');
  for (const [label,value] of pairs) {
    const row = document.createElement('div'), dt = document.createElement('dt'), dd = document.createElement('dd');
    dt.textContent = label; dd.textContent = String(value); row.append(dt,dd); dl.append(row);
  }
  section.append(heading,dl); return section;
}
function renderHardware(h: API.HostHardware) {
  const frequency = (n: number) => n > 0 ? number(n,n >= 1000 ? 0 : 1) + ' MHz' : 'Non disponible';
  const size = (n: number) => n > 0 ? memorySize(n) : 'Non disponible';
  const hours = Math.floor((h.uptime_seconds || 0) / 3600);
  const sections = [hardwareSection('Système', [
    ['Type de machine',h.machine_type || 'DIY'], ['Modèle',h.model || 'Non disponible'],
    ['Architecture',h.architecture || 'Non disponible'], ['Noyau Linux',h.kernel || 'Non disponible'],
    ['Depuis le démarrage',Math.floor(hours / 24) + ' j ' + hours % 24 + ' h ' + Math.floor((h.uptime_seconds || 0) / 60) % 60 + ' min']
  ]), hardwareSection('Processeur et mémoire', [
    ['Processeur',h.cpu || 'Non disponible'], ['Processeurs logiques',h.cpu_count || 'Non disponible'],
    ['Fréquence actuelle (moyenne)',frequency(h.frequency_mhz!)],
    ['Fréquence minimale',frequency(h.min_frequency_mhz!)], ['Fréquence maximale',frequency(h.max_frequency_mhz!)],
    ['Mémoire RAM utilisable',size(h.memory_bytes)], ['Swap',h.swap_bytes > 0 ? memorySize(h.swap_bytes) : 'Aucun']
  ])];
  const disks = hardwareSection('Disques',[]);
  for (const disk of h.disks || []) {
    const p = document.createElement('p'); p.className = 'hardware-device';
    const strong = document.createElement('strong'); strong.textContent = disk.name;
    const text = document.createElement('span'); text.textContent = [disk.model,size(disk.bytes),disk.removable ? 'Amovible' : ''].filter(Boolean).join(' · ');
    p.append(strong,text); disks.append(p);
  }
  if (!h.disks?.length) { const p = document.createElement('p'); p.className = 'hint'; p.textContent = 'Aucun disque détecté.'; disks.append(p); }
  sections.push(disks);
  const usb = hardwareSection('Périphériques USB',[]);
  for (const device of h.usb || []) {
    const p = document.createElement('p'); p.className = 'hardware-device';
    const strong = document.createElement('strong'); strong.textContent = device.name;
    const port = document.createElement('span'); port.textContent = ['Port '+device.port,device.bus ? 'bus '+device.bus : '',device.address ? 'adresse '+device.address : '',device.speed_mbps ? device.speed_mbps+' Mbit/s' : ''].filter(Boolean).join(' · ');
    const ids = document.createElement('span'); ids.className = 'hint'; ids.textContent = 'ID '+device.vendor_id+':'+device.product_id;
    p.append(strong,port,ids);
    if (device.devices?.length) { const nodes = document.createElement('code'); nodes.textContent = device.devices.join(' · '); p.append(nodes); }
    usb.append(p);
  }
  if (!h.usb?.length) { const p = document.createElement('p'); p.className = 'hint'; p.textContent = 'Aucun périphérique USB détecté.'; usb.append(p); }
  sections.push(usb);
  if (h.warnings?.length) { const p = document.createElement('p'); p.className = 'hint'; p.textContent = h.warnings.join(' '); sections.push(p); }
  el('hardware-content').replaceChildren(...sections);
  setText(el('hardware-message'), 'Relevé du ' + date(h.checked_at));
}
async function refreshHardware() {
  hardwareRequest?.abort();
  const controller = new AbortController(); hardwareRequest = controller;
  const generation = session.generation;
  el('hardware-refresh').disabled = true; el('hardware-error').hidden = true;
  el('hardware-content').replaceChildren(); setText(el('hardware-message'),'Lecture du matériel…');
  try {
    const report = await request<API.HostHardware>('/api/v1/host/hardware',{signal:AbortSignal.any([controller.signal,AbortSignal.timeout(15000)])});
    if (!hardwareDialog.open || generation !== session.generation || controller.signal.aborted) return;
    renderHardware(report);
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    if (!controller.signal.aborted && hardwareDialog.open && generation === session.generation) {
      setText(el('hardware-message'),''); setText(el('hardware-error'),error.message); el('hardware-error').hidden = false;
    }
  } finally { if (hardwareRequest === controller) { hardwareRequest = null; el('hardware-refresh').disabled = false; } }
}
el('hardware-open').addEventListener('click',() => { if (!session.authenticated) return; hardwareDialog.showModal(); refreshHardware(); });
el('hardware-refresh').addEventListener('click',refreshHardware);
el('hardware-close').addEventListener('click',() => hardwareDialog.close());
hardwareDialog.addEventListener('close',() => { hardwareRequest?.abort(); hardwareRequest = null; el('hardware-content').replaceChildren(); });


// History is fetched only in its visible tab, at most once a minute. Charts use
// native canvas: no CDN, chart dependency, streaming endpoint or browser archive.
const metricTimeFormat = new Intl.DateTimeFormat('fr-FR',{hour:'2-digit',minute:'2-digit'});
const metricSpecs: (MetricSeries & {key: keyof API.MetricsValues; id: string; format: (value: number) => string})[] = [
  {key:'cpu_percent',id:'cpu',color:'--chart-blue',format:v => numberFormatters[1].format(v)+' %'},
  {key:'memory_bytes',id:'memory',color:'--chart-purple',format:memorySize},
  {key:'disk_bytes',id:'disk',color:'--chart-green',format:memorySize}
];
const trafficSpecs: (MetricSeries & {key: keyof API.MetricsTrafficValues; label: string})[] = [
  {key:'receive_bytes_per_second',label:'↓ Entrant',color:'--chart-blue'},
  {key:'transmit_bytes_per_second',label:'↑ Sortant',color:'--chart-orange',dashed:true}
];
let networkMetricCharts: {canvas: HTMLCanvasElement; outputs: HTMLElement[]; points: API.MetricsTrafficPoint[]}[] = [];
function clearNetworkCharts() {
  networkMetricCharts=[];
  el('metrics-network').replaceChildren();el('metrics-network-section').hidden=true;
}
function buildNetworkCharts() {
  clearNetworkCharts();
  for (const iface of metricData!.network || []) {
    const card=document.createElement('article');card.className='metric-chart';
    const title=document.createElement('h3');title.textContent=iface.name;
    const legend=document.createElement('div');legend.className='metric-legend';
    const outputs=trafficSpecs.map(spec=>{
      const item=document.createElement('p');item.className=spec.dashed?'traffic-out':'traffic-in';
      const label=document.createElement('span');label.textContent=spec.label;
      const output=document.createElement('strong');output.textContent='—';
      item.append(label,output);legend.append(item);return output;
    });
    const canvas=document.createElement('canvas');canvas.tabIndex=0;canvas.setAttribute('role','img');
    canvas.setAttribute('aria-label','Débits entrant et sortant de '+iface.name+' sur 24 heures');
    canvas.textContent='Graphique des débits entrant et sortant';
    card.append(title,legend,canvas);el('metrics-network').append(card);
    networkMetricCharts.push({canvas,outputs,points:iface.points});
  }
  el('metrics-network-section').hidden=networkMetricCharts.length===0;
}
function cancelMetrics() {
  metricRequest?.abort(); metricRequest=null;
  el('metrics-refresh').disabled=false;
}
function clearMetrics() {
  cancelMetrics();metricData=null;metricCheckedAt=0;metricIndex=-1;
  clearNetworkCharts();
  for (const spec of metricSpecs) {
    const canvas=el<HTMLCanvasElement>('metrics-'+spec.id);canvas.getContext('2d')?.clearRect(0,0,canvas.width,canvas.height);
    setText(el('metrics-'+spec.id+'-value'),'—');
  }
  setText(el('metrics-time'),'—');setText(el('metrics-detail'),'');
  el('metrics-empty').hidden=true;el('metrics-error').hidden=true;
  el('metrics-target').replaceChildren(new Option('Hôte','host'));
}
function metricsTabChanged() {
  if (activeTab!=='historique' || document.hidden || !session.authenticated) {cancelMetrics();return;}
  refreshMetrics();
}
async function refreshMetrics(force=false) {
  if (activeTab!=='historique' || document.hidden || !session.authenticated || metricRequest) return;
  if (!force && Date.now()-metricCheckedAt<60000) return;
  const controller=new AbortController();metricRequest=controller;
  el('metrics-refresh').disabled=true;
  const target=el('metrics-target').value;
  try {
    const data=await request<API.MetricsHistory>('/api/v1/metrics?target='+encodeURIComponent(target),{signal:AbortSignal.any([controller.signal,AbortSignal.timeout(8000)])});
    if (metricRequest!==controller || controller.signal.aborted || activeTab!=='historique' || document.hidden || !session.authenticated) return;
    metricData=data;metricCheckedAt=Date.now();metricIndex=data.points.length-1;
    setChildren(el('metrics-target'),data.entities.map(e=>new Option(e.name,e.id)));
    if (data.entities.some(e=>e.id===target)) el('metrics-target').value=target;
    else {el('metrics-target').value='host';metricCheckedAt=0;metricData=null;queueMicrotask(()=>refreshMetrics(true));return;}
    el('metrics-error').hidden=true;
    buildNetworkCharts();
    el('metrics-empty').hidden=data.points.some(p=>metricSpecs.some(spec=>isFiniteNumber(p[spec.key]))) || (data.network || []).some(iface=>iface.points.some(p=>trafficSpecs.some(spec=>isFiniteNumber(p[spec.key]))));
    setText(el('metrics-detail'),target==='host'?'Disque : système de fichiers de Jeego. Réseau : débits moyens mesurés par interface.':target.startsWith('external:') || target.startsWith('compose:')?'Disque indisponible pour les déploiements externes.':'Disque : volumes persistants.');
    renderMetricCharts();
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    if (metricRequest===controller && !controller.signal.aborted) {
      clearMetrics();el('metrics-target').value='host';
      setText(el('metrics-error'),error.message);el('metrics-error').hidden=false;
      metricCheckedAt=Date.now()-45000;
    }
  } finally {
    if (metricRequest===controller) {metricRequest=null;el('metrics-refresh').disabled=false;}
  }
}
function selectMetricPoint(index: number) {
  if (!metricData?.points.length) return;
  metricIndex=Math.max(0,Math.min(metricData.points.length-1,index));
  renderMetricCharts();
}
function renderMetricCharts() {
  if (!metricData || activeTab!=='historique' || document.hidden) return;
  const points=metricData.points,selected=points[metricIndex];
  setText(el('metrics-time'),selected?date(selected.at):'—');
  for (const spec of metricSpecs) {
    const current=selected?.[spec.key];
    setText(el('metrics-'+spec.id+'-value'),isFiniteNumber(current)?spec.format(current):'—');
    drawMetricChart(el<HTMLCanvasElement>('metrics-'+spec.id),points,[spec],spec.id==='cpu'?'cpu':'bytes');
  }
  for (const chart of networkMetricCharts) {
    trafficSpecs.forEach((spec,i)=>setText(chart.outputs[i],trafficRate(chart.points[metricIndex]?.[spec.key])));
    drawMetricChart(chart.canvas,chart.points,trafficSpecs,'traffic');
  }
}
function drawMetricChart(canvas: HTMLCanvasElement, points: MetricPoint[], series: MetricSeries[], unit: 'cpu' | 'bytes' | 'traffic') {
  const width=canvas.clientWidth,height=220,dpr=window.devicePixelRatio||1;
  if (!width) return;
  canvas.width=Math.round(width*dpr);canvas.height=Math.round(height*dpr);
  const ctx=canvas.getContext('2d');if (!ctx || !metricData) return;ctx.scale(dpr,dpr);ctx.font='11px system-ui';
  const palette=getComputedStyle(document.documentElement);
  const color=(token: string)=>palette.getPropertyValue(token).trim();
  const from=Date.parse(metricData.from),to=Date.parse(metricData.to);
  const selected=points[metricIndex];
  const values=points.flatMap(p=>series.map(spec=>p[spec.key])).filter(isFiniteNumber);
  const max=unit==='cpu'?100:Math.max(1,...values)*1.15;
  const axisFormat=unit==='cpu'?series[0].format:unit==='traffic'?trafficRate:((value: number)=>numberFormatters[1].format(value/(max>=1024**3?1024**3:1024**2))+(max>=1024**3?' Gio':' Mio'));
  const ticks=Array.from({length:5},(_,n)=>axisFormat!(max*(1-n/4)));
  const left=Math.ceil(Math.max(44,...ticks.map(text=>ctx.measureText(text).width+10))),right=12,top=16,bottom=32,w=width-left-right,h=height-top-bottom;
  canvas.dataset.plotLeft=String(left);
  const x=(at: string)=>left+(Date.parse(at)-from)/(to-from)*w;
  const y=(value: number)=>top+h-Math.min(max,Math.max(0,value))/max*h;
  ctx.lineWidth=1;
  for (let n=0;n<=4;n++) {
    const yy=top+h*n/4;ctx.strokeStyle=color('--line');ctx.beginPath();ctx.moveTo(left,yy);ctx.lineTo(width-right,yy);ctx.stroke();
    ctx.fillStyle=color('--muted');ctx.textAlign='right';ctx.fillText(ticks[n],left-6,yy+4);
  }
  const timeTicks=w<230?2:4;
  for (let n=0;n<=timeTicks;n++) {
    const xx=left+w*n/timeTicks;ctx.textAlign=n===0?'left':n===timeTicks?'right':'center';
    ctx.fillText(metricTimeFormat.format(new Date(from+(to-from)*n/timeTicks)),xx,height-8);
  }
  for (const spec of series) {
    const current=selected?.[spec.key];
    ctx.strokeStyle=color(spec.color);ctx.lineWidth=2;ctx.setLineDash(spec.dashed?[6,3]:[]);ctx.beginPath();let previous: number | null = null;
    for (const point of points) {
      const v=point[spec.key],at=Date.parse(point.at);
      if (!isFiniteNumber(v) || at<from || at>to) {previous=null;continue;}
      if (previous===null || at-previous>metricData.interval_seconds*1800) ctx.moveTo(x(point.at),y(v));
      else ctx.lineTo(x(point.at),y(v));
      previous=at;
    }
    ctx.stroke();ctx.setLineDash([]);
    // Small dots also show isolated samples and explicitly measured zeroes.
    ctx.fillStyle=color(spec.color);
    for (let i=0;i<points.length;i++) {
      const p=points[i];if (!isFiniteNumber(p[spec.key])) continue;
      const adjacent=[points[i-1],points[i+1]].some(other=>other && isFiniteNumber(other[spec.key]) && Math.abs(Date.parse(other.at)-Date.parse(p.at))<=metricData!.interval_seconds*1800);
      if (!spec.dashed || !adjacent) {ctx.beginPath();ctx.arc(x(p.at),y((p[spec.key])!),1.6,0,2*Math.PI);ctx.fill();}
    }
    if (selected) {
      const xx=x(selected.at);ctx.strokeStyle=color('--chart-cursor');ctx.lineWidth=1;ctx.setLineDash([3,4]);ctx.beginPath();ctx.moveTo(xx,top);ctx.lineTo(xx,top+h);ctx.stroke();ctx.setLineDash([]);
      if (isFiniteNumber(current)) {ctx.fillStyle=color(spec.color);ctx.beginPath();ctx.arc(xx,y(current),4,0,2*Math.PI);ctx.fill();}
    }
  }
  if (!values.length) {ctx.fillStyle=color('--muted');ctx.textAlign='center';ctx.fillText('Aucune mesure disponible',left+w/2,top+h/2);}
}
window.addEventListener('jeego-theme',renderMetricCharts);
el('metrics-refresh').addEventListener('click',()=>refreshMetrics(true));
el('metrics-target').addEventListener('change',()=>{cancelMetrics();metricCheckedAt=0;refreshMetrics(true);});
function inspectMetricPoint(event: PointerEvent) {
  if (!metricData?.points.length) return;
  const canvas=(event.target as Element).closest<HTMLCanvasElement>('canvas');if (!canvas) return;
  const rect=canvas.getBoundingClientRect();
  const left=Number(canvas.dataset.plotLeft)||54;
  const ratio=Math.max(0,Math.min(1,(event.clientX-rect.left-left)/(rect.width-left-12)));
  const at=Date.parse(metricData.from)+(Date.parse(metricData.to)-Date.parse(metricData.from))*ratio;
  const index=metricData.points.reduce((best,p,i)=>Math.abs(Date.parse(p.at)-at)<Math.abs(Date.parse(metricData!.points[best].at)-at)?i:best,0);
  selectMetricPoint(index);
}
el('panel-historique').addEventListener('pointermove',inspectMetricPoint);
el('panel-historique').addEventListener('pointerdown',inspectMetricPoint);
el('panel-historique').addEventListener('keydown',event=>{
  if ((event.target as Element).tagName!=='CANVAS' || !metricData?.points.length) return;
  const positions: Record<string, number> = {ArrowLeft:metricIndex-1,ArrowRight:metricIndex+1,Home:0,End:metricData.points.length-1};
  if (!Object.hasOwn(positions,event.key)) return;
  event.preventDefault();selectMetricPoint(positions[event.key]);
});
new ResizeObserver(()=>renderMetricCharts()).observe(el('metrics-cpu'));

Object.assign(kinds, {'network-manager-install':'Préparation de NetworkManager','network-manager-cancel':'Annulation de la préparation réseau','network-manager-recovery':'Vérification de NetworkManager','cellular-install':'Installation de la prise en charge 4G','cellular-configure':'Configuration du secours 4G','cellular-disable':'Désactivation du secours 4G','cellular-power':'Alimentation du modem Luna','cellular-reconcile':'Secours Internet 4G'});
let cellularPageStatus: Partial<API.WebStatus> = {};
function clearCellularSecrets() {for (const id of ['cellular-pin','cellular-password']) el<HTMLInputElement>(id).value='';}
function cellularOptions(id: string, options: string[][], preferred = '') {
  const select=el<HTMLSelectElement>(id), selected=select.value || preferred;
  setChildren(select,options.map(([value,label])=>{const option=document.createElement('option');option.value=value;option.textContent=label;return option;}));
  if (options.some(([value])=>value===selected)) select.value=selected;
}
function renderCellular(s: Partial<API.WebStatus>) {
  if (s.cellular == null) {el('cellular-panel').hidden=true;return;}
  cellularPageStatus=s;
  if (Date.parse(s.cellular.checked_at!) < Date.parse(cellularReport?.checked_at!)) s={...s,cellular:cellularReport};
  cellularReport=s.cellular!;
  const r=cellularReport!,settings=r.settings;
  el('cellular-panel').hidden=false;
  const states: Record<string, string>={uninstalled:'Prise en charge à installer',unconfigured:'Modem à configurer',disabled:'Secours désactivé',connecting:'Connexion 4G en cours',standby:'4G prête en secours',fallback:'Connexion Internet sur la 4G',locked:'SIM à vérifier',error:'Secours à vérifier'};
  setText(el('cellular-state'),states[r.phase] || 'État indisponible');
  const modems=r.modems || [];
  const selected=modems.find(d=>d.path===el('cellular-modem').value) || modems[0];
  const detail=selected?[selected.operator,settings?.enabled&&selected.state==='connected'&&isFiniteNumber(selected.signal)?'Signal '+selected.signal+' %':''].filter(Boolean).join(' · '):'';
  setText(el('cellular-reason'),r.reason || detail);
  cellularOptions('cellular-modem',modems.map(d=>[d.path,[d.manufacturer,d.model].filter(Boolean).join(' ') || d.path]),settings?.modem);
  if (settings&&!cellularInitialized) {
    el('cellular-apn').value=settings.apn || '';el('cellular-username').value=settings.username || '';
    if (settings.modem) el('cellular-modem').value=settings.modem;
    cellularInitialized=true;
  }
  el('cellular-pin').placeholder=settings?.has_pin?'Enregistré · laisser vide pour conserver':'Si la SIM est protégée';
  el('cellular-password').placeholder=settings?.has_password?'Enregistré · laisser vide pour conserver':'';
  el('cellular-install').hidden=r.installed;
  el('cellular-power').hidden=!r.luna_power||modems.length>0;
  el('cellular-form').hidden=!r.installed||!modems.length;
  const busy=cellularBusy||operationBusy(s)||s.observation||!!networkPending||(networkReport?.setup&&!networkReport.setup.ready);
  for (const input of el('cellular-panel').querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('input,select,button')) input.disabled=!!busy;
  el('cellular-refresh').disabled=cellularBusy;
  el('cellular-install').disabled=busy||!r.available;
  el('cellular-save').disabled=busy||!r.available;
  el('cellular-disable').disabled=busy||!settings;
  const latest=taskNotice(s.tasks || [],t=>t.kind.startsWith('cellular-'),'cellular-message',cellularBusy);
  const error=cellularActionError || (!cellularBusy && ['failed','interrupted'].includes(latest?.status!)?latest!.error || 'Opération 4G en échec.':'');
  setText(el('cellular-error'),error);el('cellular-error').hidden=!error;

}
async function cellularPost(action: string, body: object = {}) {
  if (cellularBusy) return;
  cellularBusy=true;cellularActionError='';renderCellular(cellularPageStatus);
  const generation=session.generation;
  try {
    const task=await post('/api/v1/cellular/'+action,body);
    if(generation===session.generation&&task.id&&task.kind)cellularPageStatus.tasks=[task,...(cellularPageStatus.tasks || []).filter(t=>t.id!==task.id)];
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};if(generation===session.generation)cellularActionError=error.message;}
  finally {if(generation===session.generation){cellularBusy=false;clearCellularSecrets();if(session.authenticated){renderCellular(cellularPageStatus);await refresh();}}}

}
el('cellular-refresh').addEventListener('click',async()=>{
  if (cellularBusy) return;
  cellularBusy=true;el('cellular-refresh').disabled=true;
  const generation=session.generation;
  try {const r=await request<API.CellularReport>('/api/v1/cellular/status');if (generation===session.generation&&session.authenticated) renderCellular({...cellularPageStatus,cellular:r});}
  catch (caught) { const error = caught as Error & {status?: number; code?: string};if(generation===session.generation)cellularActionError=error.message;}
  finally {if(generation===session.generation){cellularBusy=false;if(session.authenticated&&cellularReport)renderCellular({...cellularPageStatus,cellular:cellularReport});}}
});
el('cellular-install').addEventListener('click',()=>cellularPost('install'));
el('cellular-power').addEventListener('click',()=>cellularPost('power'));
el('cellular-disable').addEventListener('click',()=>cellularPost('disable'));
el('cellular-form').addEventListener('submit',async event=>{
  event.preventDefault();
  const body: {modem: string; apn: string; username: string; pin?: string; password?: string}={modem:el('cellular-modem').value,apn:el('cellular-apn').value.trim(),username:el('cellular-username').value};
  if (el('cellular-pin').value) body.pin=el('cellular-pin').value;
  if (el('cellular-password').value) body.password=el('cellular-password').value;
  cellularPost('configure',body);
});

Object.assign(kinds, {'network-priority':'Priorité des connexions Internet','network-hotspot-install':'Installation de la prise en charge du hotspot'});
function renderHotspot(s: Partial<API.WebStatus>) {
  const h=networkReport?.hotspot;
  if (!h?.enabled || (hotspotPasswordProfile && hotspotPasswordProfile!==h.profile)) clearHotspotPasswords(false);
  el('hotspot-panel').hidden=!h;
  renderHotspotClients();
  if (!h) return;
  const supported=(h.devices || []).filter(d=>d.supported);
  const select=el('hotspot-interface'),previous=select.value;
  setChildren(select,(h.devices || []).map(d=>{const o=document.createElement('option');o.value=d.name;o.textContent=d.name+(d.supported?'':' · hotspot non pris en charge');o.disabled=!d.supported;return o;}));
  if (h.enabled&&supported.some(d=>d.name===h.interface)) select.value=h.interface || '';
  else if (supported.some(d=>d.name===previous)) select.value=previous;
  else if (supported.length) select.value=supported[0].name;
  const security=el('hotspot-security');
  const wpa3Option=security.querySelector<HTMLElement>('option[value="sae"]');
  if(h.wpa3_available===true&&!wpa3Option) {const option=document.createElement('option');option.value='sae';option.textContent='WPA3 personnel (SAE)';security.append(option);}
  else if(h.wpa3_available!==true&&wpa3Option) wpa3Option.remove();
  if (!hotspotInitialized) {el('hotspot-ssid').value=h.ssid || 'Jeego';security.value=h.security || 'wpa-psk';hotspotInitialized=true;}
  if(!security.value) security.value='wpa-psk';
  hotspotSecurity();
  const applying=networkPending?.action==='hotspot'&&networkPending.phase==='applying';
  const busy=networkBusy||operationBusy(s)||s.observation||!!networkPending||(networkReport?.setup&&!networkReport.setup.ready);
  const canConfigure=supported.length>0&&h.installed&&!h.client_configured&&!h.reason;
  const editing=canConfigure&&(!h.enabled||hotspotEditing);
  const reason=h.error || h.reason || (!supported.length?'Ce système ne propose aucune interface compatible avec un hotspot WPA2.':!h.installed?'Paquets à installer : '+(h.missing || []).join(', ')+'. Aucun redémarrage nécessaire.':h.enabled?'Hotspot « '+h.ssid+' »'+(h.active?' actif':' configuré')+(h.interface?' sur '+h.interface:'')+'.':'Le hotspot partagera la connexion Internet disponible.');
  setText(el('hotspot-reason'),reason);
  setText(el('hotspot-state'),applying?'Activation en cours…':h.error?'À vérifier':h.active?'Actif':h.enabled?'Configuré':!supported.length?'Non pris en charge':h.client_configured?'Wi-Fi client à désactiver':!h.installed?'À installer':'Désactivé');
  el('hotspot-form').hidden=!h.enabled&&!canConfigure;
  el('hotspot-ssid').hidden=!editing;
  el('hotspot-current-ssid').hidden=editing;
  security.hidden=!editing;
  el('hotspot-current-security').hidden=editing;
  el('hotspot-security-hint').hidden=!editing;
  el('hotspot-interface').hidden=h.enabled||!editing;
  el('hotspot-current-interface').hidden=!h.enabled;
  el('hotspot-address-field').hidden=!h.enabled;
  el('hotspot-saved-password-field').hidden=editing;
  el('hotspot-password-field').hidden=!editing;
  el('hotspot-password-hint').hidden=!editing;
  el('hotspot-sharing-hint').hidden=!editing;
  el('hotspot-password-label').htmlFor=editing?'hotspot-password':'hotspot-saved-password';
  setText(el('hotspot-current-ssid'),h.ssid || '—');
  setText(el('hotspot-current-security'),h.security==='sae'?'WPA3 personnel':'WPA2 personnel');
  setText(el('hotspot-current-interface'),h.interface || '—');
  setText(el('hotspot-current-address'),h.address || '—');
  el('hotspot-install').hidden=h.installed||!supported.length;
  el('hotspot-client-disable').hidden=!h.client_configured;
  el('hotspot-stop').hidden=!h.enabled||editing;
  el('hotspot-edit').hidden=!h.enabled||editing;
  el('hotspot-start').hidden=!editing;
  setText(el('hotspot-password-label'),editing?(h.enabled?'Nouveau mot de passe':'Mot de passe Wi-Fi'):'Mot de passe enregistré');
  setText(el('hotspot-password-hint'),h.enabled?'Laissez vide pour conserver le mot de passe enregistré.':'De 8 à 63 caractères ; le mot de passe sera enregistré.');
  el('hotspot-ssid').required=editing;
  el('hotspot-password').required=editing&&!h.enabled;
  el('hotspot-password').placeholder=h.enabled?'Conserver le mot de passe actuel':'';
  el('hotspot-cancel-edit').hidden=!h.enabled||!editing;
  setText(el('hotspot-start'),h.enabled?'Appliquer les modifications':'Activer le hotspot');
  el('hotspot-start').dataset.icon=h.enabled?'check':'wifi';
  for (const input of el('hotspot-panel').querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('input,select,button')) input.disabled=!!busy;
  el('hotspot-edit').disabled=busy||!canConfigure;
  el('hotspot-ssid').disabled=busy||!editing;
  el('hotspot-password').disabled=busy||!editing;
  el('hotspot-password-toggle').disabled=busy||!editing;
  el('hotspot-interface').disabled=busy||h.enabled;
  security.disabled=busy||!editing||h.wpa3_available!==true;
  el('hotspot-saved-password-toggle').disabled=!!hotspotPasswordRequest||(el('hotspot-saved-password').type==='password'&&(busy||!h.profile));
  el('hotspot-start').disabled=busy||!editing;
}
function clearHotspotPasswords(clearEdit=true) {
  hotspotPasswordGeneration++;hotspotPasswordRequest?.abort();hotspotPasswordRequest=null;hotspotPasswordProfile='';
  const saved=el('hotspot-saved-password');saved.value='';saved.type='password';
  setText(el('hotspot-saved-password-toggle'),'Afficher');el('hotspot-saved-password-toggle').setAttribute('aria-pressed','false');
  el('hotspot-password-error').hidden=true;setText(el('hotspot-password-error'),'');
  if(clearEdit) {el('hotspot-password').value='';el('hotspot-password').type='password';setText(el('hotspot-password-toggle'),'Afficher');el('hotspot-password-toggle').setAttribute('aria-pressed','false');}
}
async function toggleSavedHotspotPassword() {
  if(el('hotspot-saved-password').type==='text') {clearHotspotPasswords(false);return;}
  const h=networkReport?.hotspot;
  if(!session.authenticated||!h?.enabled||!h.profile||hotspotPasswordRequest)return;
  const profile=h.profile;
  clearHotspotPasswords(false);
  const controller=new AbortController(),generation=hotspotPasswordGeneration,authGeneration=session.generation;
  hotspotPasswordRequest=controller;hotspotPasswordProfile=profile;
  el('hotspot-saved-password-toggle').disabled=true;setText(el('hotspot-saved-password-toggle'),'Lecture…');
  try {
    const result=await post<{password: string}>('/api/v1/hotspot/password',{profile},{signal:AbortSignal.any([controller.signal,AbortSignal.timeout(8000)])});
    if(controller.signal.aborted||generation!==hotspotPasswordGeneration||authGeneration!==session.generation||!session.authenticated||activeTab!=='reseau'||document.hidden||networkReport?.hotspot?.profile!==profile)return;
    el('hotspot-saved-password').value=result.password;el('hotspot-saved-password').type='text';
    setText(el('hotspot-saved-password-toggle'),'Masquer');el('hotspot-saved-password-toggle').setAttribute('aria-pressed','true');
  } catch (caught) { const error = caught as Error & {status?: number; code?: string};
    if(!controller.signal.aborted&&generation===hotspotPasswordGeneration){setText(el('hotspot-password-error'),error.message);el('hotspot-password-error').hidden=false;setText(el('hotspot-saved-password-toggle'),'Afficher');}
  } finally {
    if(hotspotPasswordRequest===controller){hotspotPasswordRequest=null;renderHotspot(networkPageStatus);}
  }
}
el('hotspot-saved-password-toggle').addEventListener('click',toggleSavedHotspotPassword);
el('hotspot-password-toggle').addEventListener('click',async()=>{
  const input=el('hotspot-password');input.type=input.type==='password'?'text':'password';
  setText(el('hotspot-password-toggle'),input.type==='text'?'Masquer':'Afficher');el('hotspot-password-toggle').setAttribute('aria-pressed',String(input.type==='text'));
});
document.addEventListener('visibilitychange',()=>{if(document.hidden)clearHotspotPasswords(false);});
window.addEventListener('jeego-auth',event=>{if(!event.detail)clearHotspotPasswords();});
function hotspotClientCount(h: API.NetworkHotspotReport) {
  if (!h?.clients_known) return 'Clients indisponibles';
  const count=(h.clients || []).length;
  return count+(count===1?' client connecté':' clients connectés');
}
function renderHotspotClients() {
  if (!el('hotspot-clients-dialog').open) return;
  const h=networkReport?.hotspot;
  const clients=h?.active&&h.clients_known ? h.clients || [] : [];
  const rows=clients.map(client=>{
    const row=document.createElement('tr');
    for (const value of [client.name || 'Nom indisponible',client.mac,client.ip || 'Indisponible']) {
      const cell=document.createElement('td');cell.textContent=value;row.append(cell);
    }
    return row;
  });
  setChildren(el('hotspot-clients-rows'),rows);
  (el('hotspot-clients-rows').closest<HTMLElement>('.hotspot-clients-table-wrap'))!.hidden=!clients.length;
  setText(el('hotspot-clients-message'),!h?.active?'Le hotspot est désactivé.':!h.clients_known?h.clients_error || 'Lecture des clients indisponible.':!clients.length?'Aucun client connecté.':hotspotClientCount(h)+(networkReport!.checked_at?' · Relevé du '+date(networkReport!.checked_at):''));
}
function openHotspotClients() {
  if (!session.authenticated) return;
  if (!el('hotspot-clients-dialog').open) el('hotspot-clients-dialog').showModal();
  renderHotspotClients();
}
el('connections-list').addEventListener('click',event=>{if((event.target as Element).closest<HTMLElement>('[data-hotspot-clients]'))openHotspotClients();});
el('hotspot-clients-close').addEventListener('click',()=>el('hotspot-clients-dialog').close());
el('hotspot-clients-dialog').addEventListener('close',()=>el('hotspot-clients-rows').replaceChildren());
window.addEventListener('jeego-auth',event=>{if(!event.detail){el('hotspot-clients-dialog').close();el('hotspot-clients-rows').replaceChildren();}});
el('hotspot-edit').addEventListener('click',async()=>{
  hotspotEditing=!hotspotEditing;clearHotspotPasswords();
  if(hotspotEditing) {el('hotspot-ssid').value=networkReport?.hotspot?.ssid || 'Jeego';el('hotspot-security').value=networkReport?.hotspot?.security || 'wpa-psk';}
  renderHotspot(networkPageStatus);
});
el('hotspot-cancel-edit').addEventListener('click',async()=>{hotspotEditing=false;clearHotspotPasswords();renderHotspot(networkPageStatus);});
el('hotspot-install').addEventListener('click',async()=>{
  if(await confirmAction('Installer les paquets manquants pour le hotspot Wi-Fi ? Aucun redémarrage nécessaire.')) networkPost('/api/v1/hotspot/install',{});
});
el('hotspot-client-disable').addEventListener('click',async()=>{
  const nic=networkReport?.hotspot?.devices?.[0]?.name;
  if(nic&&await confirmAction('Désactiver les connexions Wi-Fi client et leur reconnexion automatique ? Leurs réglages seront conservés. Confirmez ensuite depuis Ethernet ou la CLI locale sous deux minutes.')) networkPost('/api/v1/network/apply',{interface:nic,action:'wifi-disable'});
});
el('hotspot-stop').addEventListener('click',async()=>{
  const nic=networkReport?.hotspot?.interface || el('hotspot-interface').value;
  if(nic&&await confirmAction('Désactiver le hotspot ? Confirmez ensuite depuis une autre connexion sous deux minutes.')) networkPost('/api/v1/network/apply',{interface:nic,action:'hotspot-stop'});
});
el('hotspot-form').addEventListener('submit',async event=>{
  event.preventDefault();
  if(el('hotspot-start').disabled)return;
  if(networkReport?.hotspot?.enabled&&!await confirmAction('Modifier le nom ou la clé du hotspot ? Reconnectez-vous puis confirmez sous deux minutes ; sinon les anciens réglages seront rétablis.'))return;
  const body={interface:el('hotspot-interface').value,action:'hotspot',ssid:el('hotspot-ssid').value,password:el('hotspot-password').value,security:el('hotspot-security').value};
  clearHotspotPasswords();
  hotspotEditing=false;
  networkPost('/api/v1/network/apply',body);
});

function hotspotSecurity() {
 const wpa3=el('hotspot-security').value==='sae';
 el('hotspot-password').maxLength=wpa3?63:64;
 const unavailable=networkReport?.hotspot?.wpa3_available!==true;
 const reason=networkReport?.hotspot?.wpa3_reason || 'WPA3 indisponible : version de wpa_supplicant non vérifiée.';
 setText(el('hotspot-security-hint'),wpa3?'WPA3 nécessite un système, un pilote et des appareils clients compatibles SAE/PMF. Aucun repli automatique vers WPA2.':(unavailable?reason+' ':'')+'WPA2 offre la meilleure compatibilité avec les appareils existants.');
}
el('hotspot-security').addEventListener('change',hotspotSecurity);

// Image checks and opt-in schedules share the operation state with Docker actions.
Object.assign(kinds, {'images-check':'Vérification des images Jeedom et services','images-settings':'Réglages des mises à jour d’images','images-auto-update':'Mise à jour automatique des images'});
const imagePolicySummaries = new WeakMap<HTMLElement, PolicySummary>();
let imagePolicyEditing: PolicySummary | null = null, imagePolicyStatus: API.WebStatus | null = null;
function renderImagePolicy(holder: HTMLElement, key: string, s: API.WebStatus, blocked: boolean, name = 'Jeedom') {
  let model = imagePolicySummaries.get(holder);
  if (!model) {
    const node = dockerElement('div','image-auto-summary');node.dataset.imagePolicy = key;
    const info = dockerElement('div'),title = dockerElement('strong','','Mise à jour automatique'),detail = dockerElement('p','hint');info.append(title,detail);
    const button = dockerElement('button','secondary','Configurer','edit');button.type = 'button';button.setAttribute('aria-haspopup','dialog');button.setAttribute('aria-controls','image-policy-dialog');
    node.append(info,button);holder.append(node);model = {node,detail,button,key,name};
    button.addEventListener('click',()=>openImagePolicy(model!));imagePolicySummaries.set(holder,model);
  }
  model.name = name;
  const policy = s.container_images?.policies?.[key] || {enabled:false,time:'03:00',stable_hours:48};
  setText(model.detail,policy.enabled ? 'Tous les jours à ' + policy.time + ' · Délai : ' + policy.stable_hours + ' h' : 'Désactivée');
  model.button.disabled = blocked;
}
function renderImagePolicyDialog(s: API.WebStatus | null, blocked: boolean) {
  if (!imagePolicyEditing) return;
  if (!imagePolicyEditing.node.isConnected) {el('image-policy-dialog').close();return;}
  const disabled = blocked || !!s!.container_images?.error;
  el('image-policy-enabled').disabled = disabled;
  el('image-policy-time').disabled = disabled || !el('image-policy-enabled').checked;
  el('image-policy-delay').disabled = disabled || !el('image-policy-enabled').checked;
  el('image-policy-save').disabled = disabled;
  setText(el('image-policy-timezone'),'Heure de l’hôte : ' + (s!.container_images?.timezone || 'fuseau de l’hôte') + '.');
}
function openImagePolicy(model: PolicySummary) {
  if (actionPending() || !csrf || model.button.disabled) return;
  imagePolicyEditing = model;
  const policy = imagePolicyStatus?.container_images?.policies?.[model.key] || {enabled:false,time:'03:00',stable_hours:48};
  model.policy = {...policy};
  el('image-policy-enabled').checked = policy.enabled;el('image-policy-time').value = policy.time;el('image-policy-delay').value = String(policy.stable_hours);
  setText(el('image-policy-target'),model.name);
  setText(el('image-policy-hint'),model.key === 'jeedom' ? 'Changement d’image direct, sans sauvegarde ni réinitialisation.' : 'Les volumes et les données sont conservés.');
  el('image-policy-error').hidden = true;renderImagePolicyDialog(imagePolicyStatus,false);el('image-policy-dialog').showModal();
}
el('image-policy-enabled').addEventListener('change',()=>renderImagePolicyDialog(imagePolicyStatus,operationBusy(imagePolicyStatus!)));
el('image-policy-cancel').addEventListener('click',()=>el('image-policy-dialog').close());
el('image-policy-dialog').addEventListener('close',()=>{imagePolicyEditing = null;el('image-policy-form').reset();el('image-policy-error').hidden = true;});
el('image-policy-form').addEventListener('submit',async event=>{
  event.preventDefault();if (!imagePolicyEditing || actionPending() || el('image-policy-save').disabled || !(event.target as HTMLFormElement).reportValidity()) return;
  const enabled = el('image-policy-enabled').checked, policy = imagePolicyEditing.policy;
  const body = {target:imagePolicyEditing.key,enabled,time:enabled ? el('image-policy-time').value : policy!.time,stable_hours:enabled ? Number(el('image-policy-delay').value) : policy!.stable_hours};
  if (await runAction('/api/v1/images/automatic',body,'image-policy-error')) el('image-policy-dialog').close();
});
function renderImageCheckBadge(card: ServiceCard, check: API.DeployImageUpdateCheck | undefined) {
  if (!card.imageCheck) {card.imageCheck = dockerElement('p','hint service-image-check');card.imageCheck.setAttribute('aria-live','polite');card.head.after(card.imageCheck);}
  const blocked = check?.blocked && check.blocked === check.fingerprint;
  const text = blocked ? 'Mise à jour automatique suspendue pour cette image. Vérifiez les événements puis intervenez manuellement.' : check?.error ? 'Vérification impossible : ' + check.error : check?.status === 'available' ? 'Nouvelle image disponible' + (check.first_seen_at && !check.first_seen_at.startsWith('0001-') ? ' · détectée le ' + date(check.first_seen_at) : '') : check?.status === 'current' ? 'Images à jour' : check?.status === 'stale' ? 'Vérification à actualiser' : 'Images non vérifiées';
  setText(card.imageCheck,text);card.imageCheck.classList.toggle('image-update-available',check?.status === 'available' && !blocked && !check?.error);card.imageCheck.classList.toggle('image-check-failed',!!blocked || !!check?.error);card.imageCheck.title = check?.checked_at ? 'Dernière vérification : ' + date(check.checked_at) : '';
}
function renderContainerImageUpdates(s: API.WebStatus) {
  imagePolicyStatus = s;
  const report = s.container_images,checks = report?.targets || {};
  const blocked = !csrf || s.observation || operationBusy(s) || !s.installation?.enabled;
  el('images-check').disabled = blocked || s.host?.docker?.state !== 'available';
  const task = (s.tasks || []).find(t=>t.kind === 'images-check' && t.status === 'running');
  const available = Object.values(checks).filter(c=>c.status === 'available').length;
  setText(el('images-check-summary'),task?.step || 'Vérification automatique toutes les six heures.' + (available ? ' ' + available + (available > 1 ? ' mises à jour disponibles.' : ' mise à jour disponible.') : '') + (report?.next_check_at && !report.next_check_at.startsWith('0001-') ? ' Prochain contrôle : ' + date(report.next_check_at) + '.' : ''));
  if (report?.error) {setText(el('images-check-error'),report.error);el('images-check-error').hidden = false;el('images-check-error').dataset.observation = 'true';}
  else if (el('images-check-error').dataset.observation) {el('images-check-error').hidden = true;delete el('images-check-error').dataset.observation;}
  const jeedom = el('jeedom-image-automatic');jeedom.hidden = s.installation?.state?.phase !== 'ready';
  if (!jeedom.hidden) renderImagePolicy(jeedom,'jeedom',s,blocked || !!report?.error);
  for (const [id,card] of catalogCards) {
    if (!card.node.isConnected) continue;
    const key = 'service:' + id;
    renderImageCheckBadge(card,checks[key]);renderImagePolicy(card.details,key,s,blocked || !!report?.error,card.name.textContent);
  }
  const external = s.docker_services || {containers:[],projects:[]};
  for (const c of external.containers || []) {
    const card = externalCards.get(c.id);if (!card) continue;
    const key = c.project ? 'compose:' + c.project : 'docker:' + c.name;
    const revision = c.project ? external.projects?.find(p=>p.id === c.project_id)?.revision : c.revision;
    const check = checks[key]?.identity === revision ? checks[key] : null;
    renderImageCheckBadge(card,check!);
    // A Compose stack has one policy shared by all of its containers.
    if (!c.project || !(external.containers || []).some(other=>other.id !== c.id && other.project_id === c.project_id)) {
      if ((c.actions || []).includes('update')) renderImagePolicy(card.details,key,s,blocked || !!external.busy || !!report?.error,card.name.textContent);
    }
  }
  for (const project of external.projects || []) {
    const card = externalGroups.get(project.id);if (!card?.node.isConnected) continue;
    const key = 'compose:' + project.name;
    renderImageCheckBadge(card,(checks[key]?.identity === project.revision ? checks[key] : null)!);
    if ((project.actions || []).includes('update')) renderImagePolicy(card.details,key,s,blocked || !!external.busy || !!report?.error,card.name.textContent);
  }
  renderImagePolicyDialog(s,blocked);
}
el('images-check').addEventListener('click',()=>runAction('/api/v1/images/check',{},'images-check-error'));
window.addEventListener('jeego-auth',()=>{
  el('image-policy-dialog').close();imagePolicyEditing = null;imagePolicyStatus = null;
  for (const button of document.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('.image-auto-summary button')) button.disabled = true;
  el('images-check').disabled = true;
});

Object.assign(kinds, {'eeprom-check':'Vérification de l’EEPROM','eeprom-update':'Préparation de l’EEPROM'});
function renderEEPROM(s: API.WebStatus) {
 const r=s.eeprom;el('eeprom-card').hidden=!r;if(!r)return;
 const task=(s.tasks||[]).find(t=>t.kind.startsWith('eeprom-')&&t.status==='running');
 const pending=s.installation?.state;
 const blocked=operationBusy(s)||s.observation||!!pending?.image_change||!!pending?.host_change||!!pending?.reset;
 el('eeprom-check').disabled=blocked;
 el('eeprom-update').disabled=blocked||r.status!=='available'||r.reboot_required||!!r.protection||!!r.package?.error;
 el('eeprom-indicator').hidden=r.status!=='available'&&!r.reboot_required;
 setText(el('eeprom-indicator'),r.reboot_required?'Redémarrage requis':'Mise à jour disponible');
 const version=(v: number)=>v?date(new Date(v*1000).toISOString())+' ('+v+')':'Inconnue';
 setText(el('eeprom-current'),version(r.current!));setText(el('eeprom-available'),version(r.available!));
 setText(el('eeprom-channel'),r.channel||'Inconnu');setText(el('eeprom-checked'),r.checked_at&&!r.checked_at.startsWith('0001-')?date(r.checked_at):'Non effectuée');
 const messages: Record<string, string>={current:'EEPROM à jour.',available:'Mise à jour disponible.',preparing:'Préparation en cours.',reboot_required:'Redémarrage requis.',verified:'Version active vérifiée après redémarrage.',stale:'Vérification à actualiser.',unknown:'Version ou disponibilité inconnue.',unsupported:'Matériel ou environnement non pris en charge.',tool_missing:'Outil rpi-eeprom-update absent.',protected:'Mise à jour protégée sur cet hôte.',failed:'Vérification ou préparation en échec.'};
 setText(el('eeprom-message'),task?.step||messages[r.status]||'Vérification à effectuer.');
 setText(el('eeprom-package'),r.package?.error?'Informations des dépôts périmées ou indisponibles : '+r.package.error:(r.stale?'Informations à actualiser. ': '')+(r.package?.available?'Paquet rpi-eeprom à actualiser : '+r.package.candidate:'')+(r.package?.held?' Paquet figé par APT.':''));
 if(r.usb_current) setText(el('eeprom-package'),el('eeprom-package').textContent+' · VL805 : '+r.usb_current+(r.usb_available&&r.usb_available!==r.usb_current?' → '+r.usb_available:''));
 const error=r.error||r.protection||'';setText(el('eeprom-error'),error);el('eeprom-error').hidden=!error;
 el('eeprom-reboot-hint').hidden=!r.reboot_required;
}
for(const action of ['check','update'])el('eeprom-'+action).addEventListener('click',async()=>{
 if(actionPending())return;
 if(action==='update'&&!await confirmAction('Préparer la mise à jour de l’EEPROM ? Vous déclencherez ensuite le redémarrage de la machine.'))return;
 return runAction('/api/v1/host/eeprom/'+action,action==='update'?{confirm:true}:{},'eeprom-error');
});

}
