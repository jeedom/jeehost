import {serveBranding} from './branding.mjs';
import {observeConfirmations} from './confirmations.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile} from 'node:fs/promises';
import {createRequire} from 'node:module';

const {chromium} = createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
let version = '0.1.1', state = 'idle', worker, offline = false, failCheck = false;
let rootLoads = 0, installs = 0, checks = 0, channel = 'stable';
let automaticEnabled = true, failAutomaticSetting = false;
const latest = () => channel === 'beta' ? '0.2.0-beta.2' : '0.1.2';
const errors = [];
let imageUpdate, hostUpdate, maintenanceTask;
const maintenanceCalls = [];
const resetCalls = [];
let resetPending = null, instanceID = 'a'.repeat(32);

let installationRunning = false, installationDone = false, fullInstalls = 0;
let installationStep = 'Image : 2 couches détectées · 1 téléchargées · 0 extraites — Couche aaaaaaaaaaaa : Téléchargement : 50 % (10.0 Mio / 20.0 Mio)';
let mode = 'auto', previousMode = '', desired = 'running', dockerAvailable = false, dockerInstalled = false;
let dockerTask, dockerInstalls = 0, failDockerInstall = true;
const actions = [];
let instanceBusy = false, metricsUnavailable = false, cpuPercent = 12.5;
let recovery = {};
let hostMetricsUnavailable = false;
let historyMetadata = false, historyRequests = 0;
const historyRecords = [
  {id:'past-install',kind:'install-full',status:'succeeded',started_at:'2026-10-21T09:00:00Z',step:'Installation terminée',logs:['Installation terminée']},
  {id:'past-diagnostic',kind:'diagnostic',status:'failed',started_at:'2026-10-20T09:00:00Z',step:'Diagnostic ancien',logs:['Diagnostic ancien'],error:'Ancien résultat conservé'}
];
const liveTasks = () => [...(dockerTask ? [dockerTask] : []), ...(maintenanceTask ? [maintenanceTask] : instanceBusy ? [{id:'instance-task',kind:'jeedom-mode',status:'running',started_at:new Date().toISOString(),step:'Pilotage de Jeedom',logs:[]}] : installationRunning ? [{id:'install-task',kind:'install-full',status:'running',started_at:new Date().toISOString(),step:installationStep,logs:[installationStep]}] : worker?.status === 'running' ? [{id:'task',kind:'self-update',status:'running',started_at:worker.started_at,step:'Téléchargement et vérification',logs:[]}] : [])];

const server = createServer(async (req, res) => {
  if (await serveBranding(req, res)) return;
  if (offline) { req.socket.destroy(); return; }
  const json = (data, code = 200) => {res.writeHead(code, {'Content-Type':'application/json', 'Cache-Control':'no-store'}); res.end(JSON.stringify(data));};
  if (req.method === 'POST') {
    let raw = ''; for await (const part of req) raw += part;
    if (req.headers['x-jeehost-csrf'] !== 'csrf-' + version) {json({error:'Protection expirée'},403); return;}
    if (req.url === '/api/v1/reset') {
      const body = JSON.parse(raw);
      assert.equal(body.instance_id,instanceID);
      assert.ok(body.confirm === 'RESET' || body.resume === true);
      resetCalls.push(body);
      resetPending = {confirmed:true,phase:'started'};
      maintenanceTask = {id:'reset-task',kind:'jeedom-reset',status:'running',started_at:new Date().toISOString(),step:'Initialisation vierge de Jeedom et SQL',logs:[]};
      json({id:'reset-task',status:'running'},202); return;
    }
    if (/^\/api\/v1\/(image|host)\//.test(req.url)) {
      const [, , , scope, action] = req.url.split('/');
      const body = JSON.parse(raw);
      maintenanceCalls.push({scope, action, force:body.force || false});
      if (action === 'update') assert.equal(body.confirm,true,'maintenance requires explicit confirmation');
      maintenanceTask = {id:'maintenance-task',kind:scope+'-'+action,status:'running',started_at:new Date().toISOString(),step:'Maintenance en cours',logs:[]};
      setTimeout(() => {
        if (scope === 'image') imageUpdate = {status:action === 'check' ? 'available':'current',platform:'linux/amd64',available:'ghcr.io/jeedom/core@sha256:'+'f'.repeat(64),checked_at:new Date().toISOString()};
        else hostUpdate = {status:action === 'check' ? 'available':'updated',packages:action === 'check' ? [{name:'docker-ce',version:'29.8.3'}]:[],reboot_required:action === 'update',checked_at:new Date().toISOString()};
        maintenanceTask = null;
      },500);
      json({id:'maintenance-task',status:'running'},202); return;
    }
    if (req.url.startsWith('/api/v1/instance/')) {
      const action = req.url.split('/').at(-1); actions.push(action); instanceBusy = true;
      const body = JSON.parse(raw);
      setTimeout(() => {
        if (action === 'mode') {
          if (body.mode === 'maintenance') previousMode = mode;
          mode = body.mode === 'resume' ? previousMode : body.mode;
        }
        if (action === 'stop') desired = 'stopped';
        if (action === 'start') desired = 'running';
        if (action === 'retry') recovery = {};
        if (action === 'docker-start') dockerAvailable = true;
        instanceBusy = false;
      }, 250);
      json({id:'instance-task',status:'running'},202); return;
    }
    if (req.url === '/api/v1/install/full') {
      assert.equal(dockerAvailable,true,'Jeedom requires Docker to be ready');
      fullInstalls++; installationRunning = true;
      json({id:'install-task',status:'running'},202); return;
    }
    if (req.url === '/api/v1/docker/install') {
      dockerInstalls++;
      dockerTask = {id:'docker-task',kind:'docker-install',status:'running',started_at:new Date().toISOString(),step:'Installation des paquets Docker',logs:[]};
      setTimeout(() => {
        dockerInstalled = true;
        dockerAvailable = !failDockerInstall;
        dockerTask.status = failDockerInstall ? 'failed' : 'succeeded';
        dockerTask.error = failDockerInstall ? 'Installation Docker interrompue : réseau indisponible.' : '';
        dockerTask.finished_at = new Date().toISOString();
      },600);
      json({id:'docker-task',status:'running'},202); return;
    }
    if (req.url === '/api/v1/update/check') {
      checks++;
      if (failCheck) {json({error:'Accès GitHub refusé'},409); return;}
      channel = JSON.parse(raw).channel; assert.ok(['stable','beta'].includes(channel));
      state = 'checking'; setTimeout(() => {state = version === '0.1.1' || channel === 'beta' && version !== latest() ? 'available' : 'current';},300);
      json({status:'checking'},202); return;
    }
    if (req.url === '/api/v1/update/automatic') {
      if (failAutomaticSetting) { json({error:'Réglage temporairement indisponible'},409); return; }
      const body = JSON.parse(raw); assert.equal(typeof body.enabled,'boolean');
      automaticEnabled = body.enabled; json({enabled:automaticEnabled}); return;
    }
    if (req.url === '/api/v1/update') {
      installs++; const target = latest(); assert.equal(JSON.parse(raw).version,target); assert.equal(JSON.parse(raw).channel,channel);
      worker = {id:'1234', status:'running', started_at:new Date().toISOString()};
      json(worker,202);
      setTimeout(() => {offline = true;},150);
      setTimeout(() => {version = target; state = 'idle'; worker.status = 'succeeded'; offline = false;},4500);
      return;
    }
    json({},202); return;
  }
  if (req.url === '/api/v1/session') {json({authenticated:true,csrf_token:'csrf-' + version}); return;}
  if (req.url.startsWith('/api/v1/logs?')) { json({logs:'System ready',truncated:false}); return; }
  if (req.url.startsWith('/api/v1/metrics?')) {const to=Date.now();json({target:'host',from:new Date(to-86400000).toISOString(),to:new Date(to).toISOString(),interval_seconds:300,entities:[{id:'host',name:'Hôte',kind:'host'}],points:[]});return;}
  if (req.url === '/api/v1/tasks') {historyRequests++; json([...liveTasks(), ...historyRecords]); return;}
  if (req.url === '/api/v1/status') {
    const allTasks = [...liveTasks(), ...historyRecords];
    json({version, started_at:new Date().toISOString(), config:{web:{address:'0.0.0.0',port:81}}, config_source:'principale', observation:false,
      host:{name:'jeehost-local',docker:{state:dockerAvailable?'available':dockerInstalled?'unavailable':'absent',version:dockerAvailable?'29.8.2':'',api_version:dockerAvailable?'1.47':'',detail:'Moteur local'},distribution:'Debian 13',architecture:'amd64',systemd:true,supported:true,free_bytes:10*1024**3,total_bytes:64*1024**3,used_bytes:54*1024**3,storage_path:'/var/lib/jeehost',resources:hostMetricsUnavailable?null:{cpu_percent:27.5,cpu_count:4,memory_bytes:3*1024**3,memory_total_bytes:8*1024**3,memory_percent:37.5,sampled_at:new Date().toISOString()},checked_at:new Date().toISOString()},
      image_update:imageUpdate,host_update:hostUpdate,
      tasks: historyMetadata ? allTasks.slice(0,100) : liveTasks(),
      tasks_truncated: historyMetadata ? allTasks.length > 100 : undefined,
      installation:{enabled:true,settings:{image:'ghcr.io/jeedom/core:4.6.2'},resources:installationDone&&desired==='running'&&!metricsUnavailable?{cpu_percent:cpuPercent,cpu_count:4,memory_bytes:384*1024**2,memory_limit_bytes:2*1024**3,memory_percent:18.75,sampled_at:new Date().toISOString()}:null,resources_error:metricsUnavailable?'Mesures CPU/RAM temporairement indisponibles':'',instance_status:installationDone?(desired==='running'?'healthy':'stopped'):'absent',container_status:installationDone?(desired==='running'?'running':'exited'):'not-installed',health:installationDone&&desired==='running'?'healthy':'',state:installationDone?{id:instanceID,reset:resetPending,phase:'ready',mode,desired,previous_mode:previousMode,recovery,pinned_image:'ghcr.io/jeedom/core@sha256:'+'a'.repeat(64)}:null},
      self_update:{enabled:true,channel,state,result:{latest:latest(),available:state==='available'},worker,automatic:{enabled:automaticEnabled,reason:channel==='beta'?'Suspendues sur le canal bêta.':'',next_check_at:'2026-11-01T12:00:00Z',last_check_at:'2026-10-25T12:00:00Z',message:'Jeehost est à jour.'}}}); return;
  }
  const files = {'/theme.js':'theme.js','/auth.js':'auth.js','/console.js':'console.js','/xterm.js':'xterm.js','/xterm-fit.js':'xterm-fit.js','/xterm.css':'xterm.css','/':'index.html','/app.js':'app.js','/style.css':'style.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
  if (!files[req.url]) {res.writeHead(404); res.end(); return;}
  if (req.url === '/') rootLoads++;
  res.writeHead(200, {'Content-Type':req.url.endsWith('.js') ? 'text/javascript' : req.url.endsWith('.css') ? 'text/css' : req.url.endsWith('.png') ? 'image/png' : 'text/html','Cache-Control':'no-store'});
  res.end(await readFile('internal/web/static/'+files[req.url]));
});
await new Promise(resolve => server.listen(0,'127.0.0.1',resolve));
const browser = await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try {
  const page = await browser.newPage({viewport:{width:1280,height:1100}});const confirmations=await observeConfirmations(page);
  page.on('pageerror', error => errors.push(error.message));
  await page.goto('http://127.0.0.1:'+server.address().port);
  const waitFor = fn => page.waitForFunction(fn,undefined,{timeout:15000});
  await waitFor(() => !document.getElementById('update-check').disabled);
  assert.equal(await page.locator('[role="tab"]').count(),9);
  assert.equal(await page.isVisible('#panel-accueil'),true);
  assert.equal(await page.isVisible('#panel-hote'),false);
  assert.equal(await page.isHidden('#install-full'),true,'Jeedom cannot be installed before Docker');
  assert.match(await page.textContent('#install-message'),/Docker.*Services/);
  await page.click('#install-docker-link');
  await waitFor(() => !document.getElementById('panel-services').hidden);
  assert.equal(await page.isVisible('#docker-install'),true);
  assert.equal(await page.isHidden('#docker-start'),true,'an absent engine must be installed first');
  assert.equal(fullInstalls,0);
  assert.equal(await page.locator('.jeedom-logo').count(), 0);
  assert.equal(await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--brand').trim()),'#94ca02');
  await page.click('#tab-hote');
  await waitFor(() => !document.getElementById('panel-hote').hidden);
  assert.equal(await page.isChecked('#update-automatic'),true);
  assert.match(await page.textContent('#update-automatic-status'),/Prochaine vérification.*Dernier contrôle/);
  await page.uncheck('#update-automatic');
  await waitFor(() => document.getElementById('update-automatic-status').textContent.startsWith('Désactivées.'));
  await page.reload();
  await waitFor(() => !document.getElementById('update-automatic').disabled);
  assert.equal(await page.isChecked('#update-automatic'),false,'automatic preference survives reload');
  await page.check('#update-automatic');
  await waitFor(() => document.getElementById('update-automatic-status').textContent.startsWith('Activées.'));
  failAutomaticSetting = true;
  await page.uncheck('#update-automatic');
  await waitFor(() => !document.getElementById('update-automatic-error').hidden);
  assert.equal(await page.isChecked('#update-automatic'),true,'a rejected setting restores the server value');
  failAutomaticSetting = false;
  await page.setViewportSize({width:375,height:900});
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),true,'automatic controls fit mobile');
  await page.screenshot({path:'/tmp/jeehost-ui/automatic-mobile.png',fullPage:true});
  await page.setViewportSize({width:1280,height:1100});
  await waitFor(() => document.getElementById('host-cpu').textContent === '27,5 %');
  assert.equal(await page.locator('#host-cpu-meter').evaluate(n=>n.value),27.5);
  assert.equal(await page.isVisible('#host-cpu-detail'),false,'no CPU explanation when a measurement is available');
  assert.equal(await page.locator('#host-cpu').evaluate(n=>n.closest('.resource-card').querySelectorAll('.resource-unit').length),0);
  assert.equal(await page.textContent('#host-memory'),'3 Gio');
  assert.match(await page.textContent('#host-memory-detail'),/8 Gio/);
  assert.equal(await page.textContent('#disk'),'10 Gio');
  assert.equal(await page.isVisible('#panel-accueil'),false);
  assert.equal(await page.isVisible('#host-check'),true);
  assert.equal(dockerAvailable,false,'host resources work before Docker is available');
  hostMetricsUnavailable = true;
  await waitFor(() => document.getElementById('host-cpu').textContent === '—');
  assert.equal(await page.textContent('#host-memory'),'—');
  hostMetricsUnavailable = false;
  await page.locator('#tab-hote').focus();
  await page.keyboard.press('ArrowRight');
  await waitFor(() => !document.getElementById('panel-services').hidden);
  await page.keyboard.press('ArrowRight');
  await waitFor(() => !document.getElementById('panel-reseau').hidden);
  await page.keyboard.press('ArrowRight');
  await waitFor(() => !document.getElementById('panel-depannage').hidden);
  await page.keyboard.press('ArrowRight');
  await waitFor(() => !document.getElementById('panel-logs').hidden);
  await page.keyboard.press('ArrowRight');
  await waitFor(() => !document.getElementById('panel-console').hidden);
  await page.keyboard.press('ArrowRight');
  await waitFor(() => !document.getElementById('panel-historique').hidden);
  await page.keyboard.press('ArrowRight');
  await waitFor(() => !document.getElementById('panel-evenements').hidden && document.getElementById('tasks').textContent.includes('Diagnostic de la machine'));
  assert.match(await page.textContent('#history-summary'),/2 opération/);
  assert.match(await page.textContent('#tasks'),/Ancien résultat conservé/,'history uses full task endpoint, not only the status snapshot');
  historyMetadata = true;
  historyRecords.push({id:'snapshot-history',kind:'diagnostic',status:'succeeded',started_at:'2026-10-19T09:00:00Z',step:'Snapshot initial',logs:['Snapshot initial']});
  await waitFor(() => document.getElementById('history-summary').textContent.includes('3 opérations'));
  const beforeRefresh = historyRequests;
  historyRecords.at(-1).logs = ['Snapshot actualisé'];
  await waitFor(() => document.getElementById('tasks').textContent.includes('Snapshot actualisé'));
  assert.equal(historyRequests,beforeRefresh,'a complete status snapshot avoids a second history request');
  for (let n=0;n<99;n++) historyRecords.push({id:'old-'+n,kind:'diagnostic',status:'succeeded',started_at:'2026-10-18T09:00:00Z',step:'Ancienne opération '+n,logs:['Ancienne opération '+n]});
  await waitFor(() => document.getElementById('tasks').textContent.includes('Ancienne opération 98'));
  assert.match(await page.textContent('#history-summary'),/102 opérations/);
  assert.ok(historyRequests>beforeRefresh,'truncated status falls back to the complete history');
  historyRecords.splice(2);
  await page.reload();
  await waitFor(() => document.getElementById('tab-evenements').getAttribute('aria-selected') === 'true');
  await page.goBack();
  await waitFor(() => document.getElementById('tab-historique').getAttribute('aria-selected') === 'true');
  await page.goBack();
  await waitFor(() => document.getElementById('tab-console').getAttribute('aria-selected') === 'true');
  await page.goBack();
  await waitFor(() => document.getElementById('tab-logs').getAttribute('aria-selected') === 'true');
  await page.goBack();
  await waitFor(() => document.getElementById('tab-depannage').getAttribute('aria-selected') === 'true');
  await page.goBack();
  await waitFor(() => document.getElementById('tab-reseau').getAttribute('aria-selected') === 'true');
  await page.goBack();
  await waitFor(() => document.getElementById('tab-services').getAttribute('aria-selected') === 'true');
  await page.goBack();
  await waitFor(() => document.getElementById('tab-hote').getAttribute('aria-selected') === 'true');
  await page.click('#tab-hote');
  await waitFor(() => !document.getElementById('panel-hote').hidden);
  await page.click('#update-check');
  await waitFor(() => !document.getElementById('update-install').hidden && !document.getElementById('update-install').disabled);
  assert.match(await page.textContent('#update-message'),/0\.1\.2 disponible/);
  await page.screenshot({path:'/tmp/jeehost-ui/available.png',fullPage:true});
  await page.click('#update-install');
  await waitFor(() => document.getElementById('update-step').textContent.includes('Reconnexion automatique'));
  assert.equal(await page.isHidden('#error'),true);
  await waitFor(() => document.getElementById('version').textContent === '0.1.2');
  assert.ok(rootLoads >= 2,'page reload after version change');
  assert.equal(installs,1,'update POST is never retried on reconnect');
  assert.match(await page.textContent('#update-message'),/Opération terminée/);
  await page.click('#update-check');
  await waitFor(() => document.getElementById('update-message').textContent.includes('Jeehost est à jour'));
  assert.equal(checks,2,'new CSRF session used after restart');
  assert.equal(await page.inputValue('#update-channel'),'stable');
  await page.selectOption('#update-channel','beta');
  await waitFor(() => document.getElementById('update-message').textContent.includes('0.2.0-beta.2 disponible'));
  assert.equal(channel,'beta','beta preference is saved by server');
  await waitFor(() => document.getElementById('update-automatic-status').textContent.includes('Suspendues sur le canal bêta'));
  assert.equal(await page.isChecked('#update-automatic'),true,'beta suspends automatic installs without erasing the preference');
  await page.reload();
  await waitFor(() => document.getElementById('update-channel').value === 'beta' && !document.getElementById('update-install').disabled);
  await page.screenshot({path:'/tmp/jeehost-ui/beta.png',fullPage:true});
  await page.click('#update-install');
  await waitFor(() => document.getElementById('version').textContent === '0.2.0-beta.2');
  assert.equal(await page.inputValue('#update-channel'),'beta','beta preference survives update restart');
  assert.equal(installs,2,'beta is installed once');
  await page.selectOption('#update-channel','stable');
  await waitFor(() => document.getElementById('update-message').textContent.includes('Jeehost est à jour'));
  assert.equal(await page.isHidden('#update-install'),true,'return to stable does not offer an older release');
  failCheck = true;
  await page.click('#update-check');
  await waitFor(() => !document.getElementById('update-error').hidden);
  assert.match(await page.textContent('#update-error'),/Accès GitHub refusé/);
  assert.equal(await page.isEnabled('#update-check'),true);
  await page.click('#tab-accueil');
  await page.click('#install-docker-link');
  await waitFor(() => !document.getElementById('panel-services').hidden);
  await page.setViewportSize({width:375,height:900});
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),true,'Docker installation fits mobile');
  await page.screenshot({path:'/tmp/jeehost-ui/docker-install-mobile.png',fullPage:true});
  await page.click('#docker-install');
  await waitFor(() => !document.getElementById('docker-error').hidden);
  assert.match(await page.textContent('#docker-error'),/réseau indisponible/);
  assert.match(await page.textContent('#docker-install'),/Vérifier/,'a partial installation can be resumed');
  assert.equal(fullInstalls,0,'Docker failure never starts Jeedom');
  failDockerInstall = false;
  await page.click('#docker-install');
  await waitFor(() => document.getElementById('docker-state').textContent === 'Accessible');
  assert.equal(await page.isHidden('#docker-install'),true);
  assert.equal(await page.isHidden('#docker-error'),true);
  assert.equal(dockerInstalls,2);
  assert.equal(fullInstalls,0,'Docker installation never starts Jeedom');
  await page.setViewportSize({width:1280,height:1100});
  await page.click('#tab-accueil');
  await waitFor(() => !document.getElementById('install-full').disabled);
  assert.equal(await page.textContent('#install-full'),'Installer Jeedom');
  assert.equal(await page.isHidden('#install-docker-link'),true);
  await page.click('#install-full');
  await waitFor(() => document.getElementById('install-message').textContent.includes('Téléchargement : 50 %'));
  assert.match(await page.textContent('#operation-step'),/10.0 Mio \/ 20.0 Mio/);
  await page.click('#operation-banner a');
  await waitFor(() => document.getElementById('tasks').textContent.includes('Téléchargement : 50 %'));
  await page.click('#tab-accueil');
  await waitFor(() => !document.getElementById('panel-accueil').hidden);
  assert.equal(await page.isEnabled('#update-check'),false,'installation blocks self-update');
  await page.setViewportSize({width:375,height:900});
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),true,'download progress fits mobile');
  await page.screenshot({path:'/tmp/jeehost-ui/image-download-mobile.png',fullPage:true});
  await page.setViewportSize({width:1280,height:1100});
  installationStep = 'Image : 2 couches détectées · 2 téléchargées · 1 extraites — Couche aaaaaaaaaaaa : Extraction : 30 % (30.0 Mio / 100.0 Mio)';
  await waitFor(() => document.getElementById('install-message').textContent.includes('Extraction : 30 %'));
  assert.match(await page.textContent('#operation-step'),/Extraction : 30 %/);
  installationRunning = false; installationDone = true;
  await waitFor(() => !document.getElementById('jeedom-link').hidden);
  assert.equal(fullInstalls,1);
  assert.match(await page.textContent('#install-state'),/Jeedom disponible/);
  assert.match(await page.getAttribute('#jeedom-link','href'),/^http:\/\/127\.0\.0\.1\/$/);
  assert.equal(await page.getAttribute('#jeedom-link','target'),'_blank');assert.match(await page.getAttribute('#jeedom-link','rel'),/noopener/);
  await page.context().route('http://127.0.0.1/',route=>route.fulfill({contentType:'text/html',body:'<p>Jeedom fixture</p>'}));
  const jeehostURL=page.url(),jeedomPopupPromise=page.waitForEvent('popup');await page.click('#jeedom-link');const jeedomPopup=await jeedomPopupPromise;await jeedomPopup.waitForLoadState();
  assert.equal(jeedomPopup.url(),'http://127.0.0.1/');assert.equal(page.url(),jeehostURL);await jeedomPopup.close();
  await waitFor(() => !document.getElementById('instance-mode').disabled);
  await waitFor(() => document.getElementById('instance-cpu').textContent === '12,5 %');
  assert.equal(await page.locator('#instance-cpu').evaluate(n=>n.closest('.resource-card').querySelectorAll('.resource-unit').length),0);
  assert.equal(await page.textContent('#instance-memory'),'384 Mio');
  assert.match(await page.textContent('#memory-percent'),/18,8 %/);
  assert.equal(await page.isVisible('#install-image'),false,'image digest is collapsed');
  assert.equal(await page.isHidden('#instance-start'),true,'running Jeedom does not offer a redundant start action');
  metricsUnavailable = true;
  await waitFor(() => !document.getElementById('resources-error').hidden && document.getElementById('instance-cpu').textContent === '—');
  assert.equal(await page.textContent('#instance-memory'),'—');
  assert.match(await page.textContent('#install-state'),/Jeedom disponible/,'stats failure does not degrade health');
  metricsUnavailable = false; cpuPercent = 0;
  await waitFor(() => document.getElementById('instance-cpu').textContent === '0 %');
  cpuPercent = 12.5;
  await page.selectOption('#instance-mode','manual');
  await waitFor(() => document.getElementById('mode-description').textContent.includes('Vous démarrez'));
  assert.equal(mode,'manual');
  await page.selectOption('#instance-mode','maintenance');
  await waitFor(() => !document.getElementById('mode-resume').hidden && !document.getElementById('mode-resume').disabled);
  await page.click('#mode-resume');
  await waitFor(() => document.getElementById('instance-mode').value === 'manual' && !document.getElementById('instance-stop').disabled);
  await page.click('#instance-stop');
  await waitFor(() => document.getElementById('desired-state').textContent.includes('arrêté'));
  await page.reload();
  await waitFor(() => document.getElementById('desired-state').textContent.includes('arrêté') && !document.getElementById('instance-start').disabled);
  assert.equal(await page.isEnabled('#instance-retry'),false);
  assert.equal(await page.textContent('#instance-cpu'),'—');
  assert.equal(await page.textContent('#instance-memory'),'—');
  await page.click('#instance-start');
  await waitFor(() => document.getElementById('desired-state').textContent.includes('démarré') && !document.getElementById('instance-mode').disabled);
  await page.selectOption('#instance-mode','auto');
  recovery = {suspended:true,attempts:3,reason:'Relances suspendues après échecs'};
  await waitFor(() => !document.getElementById('instance-retry').disabled && !document.getElementById('instance-retry').hidden);
  await page.click('#instance-retry');
  await waitFor(() => !document.getElementById('instance-restart').disabled);
  await page.click('#instance-restart');
  dockerAvailable = false; // Simulate the stopped engine before testing its Start action.
  await waitFor(() => !document.getElementById('docker-start').disabled);
  await page.click('#tab-services');
  await waitFor(() => !document.getElementById('panel-services').hidden);
  await page.click('#docker-start');
  await waitFor(() => document.getElementById('docker-start').hidden);
  await page.click('#tab-accueil');
  await waitFor(() => !document.getElementById('panel-accueil').hidden);
  assert.deepEqual(actions,['mode','mode','mode','stop','start','mode','retry','restart','docker-start']);
  await page.screenshot({path:'/tmp/jeehost-ui/supervision.png',fullPage:true});
  await page.locator('.install-panel').screenshot({path:'/tmp/jeehost-ui/jeedom-031.png'});
  await page.setViewportSize({width:375,height:900});
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),true,'no horizontal overflow on mobile');
  await page.screenshot({path:'/tmp/jeehost-ui/mobile.png',fullPage:true});
  await page.click('#instance-details summary');
  assert.equal(await page.isVisible('#install-image'),true);
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),true,'long image digest fits mobile details');
  await page.screenshot({path:'/tmp/jeehost-ui/mobile-details.png',fullPage:true});
  await page.setViewportSize({width:1280,height:1100});
  await waitFor(() => !document.getElementById('image-check').disabled);
  await page.click('#image-check');
  await waitFor(() => document.getElementById('image-message').textContent.includes('disponible') && !document.getElementById('image-update').disabled);
  await page.click('#image-update');
  await page.click('#image-transition-cancel');
  assert.equal(maintenanceCalls.filter(x => x.action === 'update').length,0,'cancelling confirmation sends no update');
  await page.click('#image-update');
  await page.click('#image-transition-submit');
  await waitFor(() => document.getElementById('image-message').textContent.includes('Image à jour') && !document.getElementById('image-force').disabled);
  assert.equal(maintenanceCalls.filter(x => x.scope === 'image' && x.action === 'update').length,1);
  await page.locator('.image-maintenance summary').click();
  await page.click('#image-force');
  await page.selectOption('#image-transition-strategy','direct');
  await page.click('#image-transition-submit');
  await waitFor(() => !document.getElementById('image-force').disabled);
  assert.equal(maintenanceCalls.at(-1).force,true);
  await page.click('#tab-hote');
  await waitFor(() => !document.getElementById('panel-hote').hidden);
  await page.click('#host-check');
  await waitFor(() => !document.getElementById('host-update').disabled);
  await page.click('#host-packages-details summary');
  assert.match(await page.textContent('#host-packages'),/docker-ce → 29.8.3/);
  await page.screenshot({path:'/tmp/jeehost-ui/host-desktop.png',fullPage:true});
  confirmations.once( d => d.accept());
  await page.click('#host-update');
  await waitFor(() => document.getElementById('host-message').textContent.includes('Redémarrage de la machine requis'));
  await page.setViewportSize({width:375,height:900});
  await page.screenshot({path:'/tmp/jeehost-ui/host-mobile.png',fullPage:true});
  await page.click('#tab-accueil');
  await waitFor(() => !document.getElementById('panel-accueil').hidden);
  await page.locator('[aria-labelledby="image-title"] summary').click();
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),true,'maintenance digests fit mobile');
  await page.screenshot({path:'/tmp/jeehost-ui/maintenance-mobile.png',fullPage:true});
  imageUpdate = {status:'unknown',error:'Registre inaccessible',checked_at:new Date().toISOString()};
  await waitFor(() => document.getElementById('image-message').textContent.includes('Vérification impossible'));
  assert.equal(await page.isEnabled('#image-update'),false,'registry failure is never shown as current');
  maintenanceTask = {id:'boot-task',kind:'jeedom-boot',status:'running',started_at:new Date().toISOString(),step:'Démarrage après reboot de l’hôte ; budget de récupération conservé : 0/3',logs:[]};
  await waitFor(() => !document.getElementById('operation-banner').hidden);
  await page.click('#operation-banner a');
  await waitFor(() => document.getElementById('tasks').textContent.includes('Démarrage après reboot'));
  await page.screenshot({path:'/tmp/jeehost-ui/history-mobile.png',fullPage:true});
  await page.setViewportSize({width:1280,height:1100});
  await page.screenshot({path:'/tmp/jeehost-ui/history-desktop.png',fullPage:true});
  assert.match(await page.textContent('#tasks'),/budget de récupération conservé : 0\/3/);
  maintenanceTask = null;
  await page.click('#tab-accueil');
  await waitFor(() => !document.getElementById('panel-accueil').hidden);
  await waitFor(() => !document.getElementById('reset-open').disabled);
  await page.click('#reset-open');
  assert.equal(await page.isVisible('#reset-dialog'),true);
  assert.equal(await page.isEnabled('#reset-submit'),false);
  await page.fill('#reset-confirm','reset');
  assert.equal(await page.isEnabled('#reset-submit'),false);
  await page.click('#reset-cancel');
  assert.equal(resetCalls.length,0,'cancelled reset sent no request');
  await page.click('#reset-open');
  await page.fill('#reset-confirm','RESET');
  await page.screenshot({path:'/tmp/jeehost-ui/reset-desktop.png',fullPage:true});
  await page.setViewportSize({width:375,height:900});
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),true,'reset dialog fits mobile');
  await page.screenshot({path:'/tmp/jeehost-ui/reset-mobile.png',fullPage:true});
  await page.click('#reset-submit');
  await waitFor(() => document.getElementById('operation-title').textContent === 'Réinitialisation de Jeedom');
  assert.equal(resetCalls.length,1);
  assert.equal(await page.isEnabled('#reset-open'),false,'busy reset blocked');
  await page.reload();
  await waitFor(() => document.getElementById('reset-open').textContent.includes('Reprendre'));
  assert.equal(await page.isEnabled('#image-force'),false,'image update blocked during reset');
  maintenanceTask = null;
  await waitFor(() => !document.getElementById('reset-open').disabled);
  await page.click('#reset-open');
  await waitFor(() => document.getElementById('operation-title').textContent === 'Réinitialisation de Jeedom');
  assert.equal(resetCalls.length,2);
  assert.equal(resetCalls[1].resume,true);
  resetPending = null; maintenanceTask = null; instanceID = 'b'.repeat(32);
  await waitFor(() => !document.getElementById('reset-open').disabled);
  assert.deepEqual(errors,[]);
  console.log('Web update: check, progress, reconnect, reload, CSRF renewal, errors, image download/extraction progress, supervision controls, CPU/RAM statistics, image/host maintenance, confirmations, registry errors, host metrics, complete history, tab navigation, Jeedom branding and mobile layout passed.');
} finally {
  await browser.close();
  await new Promise(resolve => server.close(resolve));
}
