'use strict';
const el = id => document.getElementById(id);
let csrf = '';
let refreshing = false;
const labels = { running: 'En cours', succeeded: 'Terminée', failed: 'Échec', interrupted: 'Interrompue' };
const kinds = { diagnostic: 'Diagnostic de la machine', 'install-service': 'Installation du service', 'self-update': 'Mise à jour de Jeego' };
const date = value => new Date(value).toLocaleString('fr-FR');
function pill(id, text, level = '') { el(id).textContent = text; el(id).className = 'pill ' + level; }
async function request(path, options) {
  const response = await fetch(path, { cache: 'no-store', ...options, signal: AbortSignal.timeout(8000) });
  const body = await response.json();
  if (!response.ok) throw new Error(body.error || 'Requête impossible');
  return body;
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
    el('diagnostic').disabled = !csrf || s.observation || (s.tasks || []).some(t => t.status === 'running');
    el('updated').textContent = 'Dernier relevé : ' + date(s.host.checked_at);
  } catch (error) { el('error').textContent = 'Connexion au gestionnaire impossible : ' + error.message; el('error').hidden = false; pill('manager-state','Connexion perdue','bad'); el('diagnostic').disabled = true; }
  finally { refreshing = false; }
}
el('diagnostic').addEventListener('click', async () => {
  el('diagnostic').disabled = true;
  try {
    csrf = (await request('/api/v1/session')).csrf_token;
    await request('/api/v1/tasks/diagnostic', {method:'POST',headers:{'Content-Type':'application/json','X-Jeego-CSRF':csrf},body:'{}'});
    await refresh();
  } catch (error) { el('error').textContent = error.message; el('error').hidden = false; }
});
(async () => { try { csrf = (await request('/api/v1/session')).csrf_token; } catch { /* Status presents connection failures. */ } await refresh(); })();
setInterval(refresh, 5000);
