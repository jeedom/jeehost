'use strict';
const el = id => document.getElementById(id);
let csrf = '';
let refreshing = false;
let loadedVersion = '';
let postingUpdate = false;
let postingCheck = false;
let postingInstall = false;
let updateBusy = false;
function pendingUpdate() { try { const p = JSON.parse(sessionStorage.getItem('jeego-update')); return p && Date.now() - p.time < 10 * 60 * 1000 ? p : null; } catch { return null; } }
function rememberUpdate(id) { try { sessionStorage.setItem('jeego-update', JSON.stringify({id, time:Date.now()})); } catch { /* Progress also comes from the server. */ } }
function forgetUpdate() { try { sessionStorage.removeItem('jeego-update'); } catch { /* Storage may be disabled. */ } }
const labels = { running: 'En cours', succeeded: 'Terminée', failed: 'Échec', interrupted: 'Interrompue' };
const kinds = { diagnostic: 'Diagnostic de la machine', 'install-service': 'Installation du service', 'install-full':'Installation Docker et Jeedom', 'self-update': 'Mise à jour de Jeego' };
const date = value => new Date(value).toLocaleString('fr-FR');
function pill(id, text, level = '') { el(id).textContent = text; el(id).className = 'pill ' + level; }
async function request(path, options) {
  const response = await fetch(path, { cache: 'no-store', ...options, signal: AbortSignal.timeout(8000) });
  const body = await response.json();
  if (!response.ok) throw new Error(body.error || 'Requête impossible');
  return body;
}
async function post(path, body = {}) {
  csrf = (await request('/api/v1/session')).csrf_token;
  return request(path, {method:'POST', headers:{'Content-Type':'application/json','X-Jeego-CSRF':csrf}, body:JSON.stringify(body)});
}
function renderUpdate(s) {
  const u = s.self_update || {enabled:false, reason:'Mise à jour web indisponible sur cette version.'};
  const worker = u.worker;
  updateBusy = worker && ['starting','running'].includes(worker.status);
  const operationBusy = updateBusy || postingUpdate || postingInstall || (s.tasks || []).some(t => t.status === 'running');
  if (!postingCheck) el('update-channel').value = u.channel || 'stable';
  el('update-channel').disabled = !u.enabled || s.observation || operationBusy || postingCheck || u.state === 'checking';
  el('update-check').disabled = !u.enabled || s.observation || operationBusy || postingCheck || u.state === 'checking';
  el('update-check').textContent = u.state === 'checking' ? 'Vérification…' : 'Vérifier les mises à jour';
  el('update-install').hidden = u.state !== 'available' && !updateBusy && !postingUpdate;
  el('update-install').disabled = !u.enabled || s.observation || operationBusy || postingCheck || u.state !== 'available';
  el('update-install').textContent = updateBusy || postingUpdate ? 'Mise à jour en cours…' : 'Mettre à jour Jeego';
  el('update-install').dataset.version = u.result?.latest || '';
  el('update-install').dataset.channel = u.channel || 'stable';
  let text = 'Version installée : ' + s.version + '. Vérifiez si une nouvelle version est disponible.';
  if (!u.enabled) text = u.reason;
  else if (u.state === 'checking') text = 'Recherche de la dernière version publiée…';
  else if (u.state === 'available') text = 'Version ' + u.result.latest + ' disponible · version installée : ' + s.version + '.';
  else if (u.state === 'current') text = 'Jeego est à jour pour ce canal · version installée : ' + s.version + ' · dernière release : ' + u.result.latest + '. Aucun downgrade automatique.';
  else if (worker?.status === 'succeeded') text = 'Opération terminée · version installée : ' + s.version + '.';
  el('update-message').textContent = text;
  const error = u.error || (worker?.status === 'failed' ? worker.error : '');
  el('update-error').textContent = error || ''; el('update-error').hidden = !error;
  el('update-progress').hidden = !updateBusy && !postingUpdate;
  if (updateBusy) {
    rememberUpdate(worker.id);
    const task = (s.tasks || []).find(t => t.kind === 'self-update' && new Date(t.started_at) >= new Date(worker.started_at));
    el('update-step').textContent = task?.step || 'Préparation de la mise à jour…';
  } else if (worker && ['succeeded','failed'].includes(worker.status)) forgetUpdate();
}
function renderInstallation(s) {
  const i = s.installation || {enabled:false,reason:'Installation indisponible sur cette version.'};
  const running = (s.tasks || []).find(t => t.kind === 'install-full' && t.status === 'running');
  const busy = postingInstall || postingUpdate || updateBusy || (s.tasks || []).some(t => t.status === 'running');
  el('install-full').disabled = !i.enabled || s.observation || busy;
  el('install-full').textContent = running || postingInstall ? 'Installation en cours…' : i.state ? 'Vérifier / reprendre l’installation' : 'Installer Docker et Jeedom';
  const states = {'not-installed':'Non installé', running:'Conteneur actif', exited:'Arrêté', created:'Créé', missing:'Conteneur absent', unavailable:'Docker inaccessible', conflict:'À vérifier'};
  const healthy = i.container_status === 'running' && i.health === 'healthy';
  pill('install-state', healthy ? 'Jeedom disponible' : states[i.container_status] || 'À vérifier', healthy ? '' : 'warn');
  el('install-message').textContent = running?.step || (postingInstall ? 'Préparation de l’installation…' : !i.enabled ? i.reason || i.error : healthy ? 'Jeedom est disponible. Vos données sont conservées lors d’une réexécution.' : i.state ? 'Une installation est enregistrée. Vous pouvez la vérifier ou reprendre une opération interrompue.' : 'Prêt à installer Jeedom sur cette machine.');
  el('install-image').textContent = i.state?.pinned_image || i.settings?.image || '';
  const error = i.error || '';
  el('install-error').textContent = error; el('install-error').hidden = !error;
  el('jeedom-link').hidden = !healthy;
  if (healthy) { const target = new URL(window.location.href); target.protocol = 'http:'; target.port = '80'; target.pathname = '/'; target.search = ''; target.hash = ''; el('jeedom-link').href = target.href; }
}
function renderTasks(tasks) {
  const container = el('tasks');
  const opened = new Set([...container.querySelectorAll('details[open]')].map(item => item.dataset.id));
  container.replaceChildren();
  if (!tasks.length) { const p = document.createElement('p'); p.className = 'empty'; p.textContent = 'Aucune opération pour le moment.'; container.append(p); }
  for (const task of tasks) {
    const row = document.createElement('details'); row.className = 'task'; row.dataset.id = task.id; row.open = opened.has(task.id) || task.status === 'running';
    const summary = document.createElement('summary');
    const title = document.createElement('strong'); title.textContent = kinds[task.kind] || task.kind;
    const time = document.createElement('time'); time.dateTime = task.started_at; time.textContent = date(task.started_at);
    const badge = document.createElement('span'); badge.className = 'pill ' + (task.status === 'failed' || task.status === 'interrupted' ? 'bad' : ''); badge.textContent = labels[task.status] || task.status;
    summary.append(title, time, badge);
    const log = document.createElement('pre'); log.textContent = [...task.logs, task.error || ''].filter(Boolean).join('\n') || task.step;
    row.append(summary, log); container.append(row);
  }
}
async function refresh() {
  if (refreshing) return;
  refreshing = true;
  try {
    const s = await request('/api/v1/status');
    if (loadedVersion && loadedVersion !== s.version) { window.location.reload(); return; }
    loadedVersion = s.version;
    el('error').hidden = true;
    el('version').textContent = s.version;
    el('hostname').textContent = s.host.name || 'Machine locale';
    el('uptime').textContent = 'Démarré le ' + date(s.started_at);
    el('listen').textContent = s.config.web.address + ':' + s.config.web.port;
    el('config-source').textContent = s.config_source;
    pill('manager-state', s.observation ? 'Observation seule' : 'Gestionnaire disponible', s.observation ? 'warn' : '');
    pill('jeego-state', s.observation ? 'À vérifier' : 'Actif', s.observation ? 'warn' : '');
    const docker = s.host.docker;
    pill('docker-state', {available:'Accessible',absent:'Non détecté',unavailable:'Indisponible',error:'À vérifier'}[docker.state] || 'À vérifier', docker.state === 'available' ? '' : 'warn');
    el('docker-version').textContent = docker.version ? 'Version ' + docker.version : 'Moteur local';
    el('docker-detail').textContent = docker.detail;
    el('distribution').textContent = s.host.distribution || 'Distribution inconnue';
    el('architecture').textContent = (s.host.architecture === 'amd64' ? 'x64 / amd64' : s.host.architecture) + ' · ' + (s.host.systemd ? 'systemd actif' : 'systemd non détecté');
    pill('host-state', s.host.supported ? 'Plateforme cible' : 'Hors cible', s.host.supported ? '' : 'warn');
    el('disk').textContent = (s.host.free_bytes / 1024 ** 3).toLocaleString('fr-FR', {maximumFractionDigits:1}) + ' Gio';
    el('reboot').textContent = s.host.reboot_required ? 'Oui' : 'Non détecté';
    el('warnings').textContent = (s.warnings || []).join('\n'); el('warnings').hidden = !s.warnings?.length;
    renderTasks(s.tasks || []);
    renderUpdate(s);
    renderInstallation(s);
    el('diagnostic').disabled = !csrf || s.observation || updateBusy || postingUpdate || postingInstall || (s.tasks || []).some(t => t.status === 'running');
    el('updated').textContent = 'Dernier relevé : ' + date(s.host.checked_at);
  } catch (error) {
    const restarting = updateBusy || postingUpdate || pendingUpdate();
    el('diagnostic').disabled = true; el('update-check').disabled = true; el('update-channel').disabled = true; el('update-install').disabled = true; el('install-full').disabled = true;
    if (restarting) {
      el('error').hidden = true; pill('manager-state','Reconnexion…','warn');
      el('update-progress').hidden = false; el('update-step').textContent = 'Gestionnaire en cours de redémarrage. Reconnexion automatique…';
    } else { el('error').textContent = 'Connexion au gestionnaire impossible : ' + error.message; el('error').hidden = false; pill('manager-state','Connexion perdue','bad'); }
  }
  finally { refreshing = false; }
}
el('install-full').addEventListener('click', async () => {
  if (postingInstall || postingUpdate || updateBusy) return;
  postingInstall = true; el('install-full').disabled = true; el('diagnostic').disabled = true; el('update-check').disabled = true;
  el('install-error').hidden = true;
  try { await post('/api/v1/install/full'); }
  catch (error) { el('install-error').textContent = error.message; el('install-error').hidden = false; }
  finally { postingInstall = false; await refresh(); }
});
el('diagnostic').addEventListener('click', async () => {
  el('diagnostic').disabled = true;
  try {
    await post('/api/v1/tasks/diagnostic');
    await refresh();
  } catch (error) { el('error').textContent = error.message; el('error').hidden = false; }
});
async function checkUpdates() {
  if (postingCheck || postingUpdate || updateBusy) return;
  const channel = el('update-channel').value;
  postingCheck = true;
  el('update-check').disabled = true; el('update-channel').disabled = true; el('update-install').hidden = true; el('update-error').hidden = true;
  let failure;
  try { await post('/api/v1/update/check', {channel}); }
  catch (error) { failure = error; }
  finally { postingCheck = false; await refresh(); }
  if (failure) { el('update-error').textContent = failure.message; el('update-error').hidden = false; }
}
el('update-check').addEventListener('click', checkUpdates);
el('update-channel').addEventListener('change', checkUpdates);
el('update-install').addEventListener('click', async () => {
  const version = el('update-install').dataset.version;
  const channel = el('update-install').dataset.channel;
  if (!version || postingUpdate || postingCheck || updateBusy) return;
  postingUpdate = true; el('update-install').disabled = true; el('update-check').disabled = true; el('diagnostic').disabled = true;
  el('update-progress').hidden = false; el('update-step').textContent = 'Préparation de la mise à jour…';
  try { const result = await post('/api/v1/update', {version, channel}); rememberUpdate(result.id); }
  catch (error) { el('update-error').textContent = error.message + ' Vérifiez l’état et l’historique avant de réessayer.'; el('update-error').hidden = false; }
  finally { postingUpdate = false; await refresh(); }
});
(async () => { try { csrf = (await request('/api/v1/session')).csrf_token; } catch { /* Status presents connection failures. */ } await refresh(); })();
setInterval(refresh, 2500);
