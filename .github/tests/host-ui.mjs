import {serveBranding} from './branding.mjs';
import {observeConfirmations} from './confirmations.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile,mkdir} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const actions=[],errors=[];
let tasks=[],power=null,observation=false,timeError='',zone='Europe/Paris',servers=['0.fr.pool.ntp.org'],hostname='jeedom-luna';
let hardwareReads=0,hardwareError=false,usbConnected=true;
const unattendedPath='/api/v1/host/unattended-upgrades';
let unattended={frequency:'monthly',enabled:true,active:true,restart_check_available:false,lists_overdue:true,last_update:'2026-10-12T06:25:00Z',last_run:'2026-10-22T06:25:00Z',updated:0};
let unattendedReads=0;
let rebootSchedule={enabled:false,frequency:'daily',day:0,time:'03:00'};
let separateScheduleReads=0;
const rebootSchedulePath='/api/v1/host/reboot-schedule';
const rebootScheduleReport=settings=>({
 settings, editable:!observation, timezone:zone,
 next_at:settings.enabled?'2026-10-31T'+settings.time+':00+01:00':undefined
});
let chronyInstalled=false,timeEnabled=false,timeSynchronized=false,otherTimeServices=['systemd-timesyncd.service'],timeSetupCount=0;
let now=Date.parse('2026-10-22T12:30:00Z');
const server=createServer(async(req,res)=>{
  if (await serveBranding(req, res)) return;
 const json=(v,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(v));};
 if(req.url==='/api/v1/session'){json({authenticated:true,csrf_token:'test'});return;}
 if(req.url==='/api/v1/tasks'){json(tasks);return;}
 if(req.url==='/api/v1/backups'){json({backups:[]});return;}
 if(req.url===unattendedPath&&req.method==='GET'){unattendedReads++;json(unattended);return;}
 if(req.url===rebootSchedulePath&&req.method==='GET'){separateScheduleReads++;json(rebootScheduleReport(rebootSchedule));return;}
 if(req.url==='/api/v1/status'){
  json({version:'0.8.0',started_at:'2026-10-22T10:00:00Z',observation,power,reboot_schedule:rebootScheduleReport(rebootSchedule),config:{web:{address:'0.0.0.0',port:81}},host:{name:hostname,reboot_required:actions.length===0,machine_type:'Luna',systemd:true,docker:{state:'available'},distribution:'Debian 11',architecture:'arm64',checked_at:new Date().toISOString()},network:{interfaces:[]},tasks,installation:{enabled:true},self_update:{enabled:false}});return;
 }
 if(req.url==='/api/v1/host/hardware'){
  hardwareReads++;
  if(hardwareError){json({error:'Inventaire temporairement indisponible'},503);return;}
  json({machine_type:'Luna',model:'Rockchip RK3328 EVB',cpu:'Rockchip RK3328',cpu_count:4,frequency_mhz:1200,min_frequency_mhz:408,max_frequency_mhz:1512,memory_bytes:2*1024**3,swap_bytes:0,kernel:'6.12-fixture',architecture:'arm64',uptime_seconds:90061,checked_at:new Date().toISOString(),disks:[{name:'/dev/mmcblk0',bytes:32*1024**3}],radios:usbConnected?[{name:'Zigbee',device:'/dev/ttyUSB0'},{name:'Port Z-Wave',device:'/dev/ttyS1'},{name:'LoRa SX1302',device:'/dev/spidev0.0',eui:'0011223344556677'}]:[],usb:usbConnected?[{name:'Radio <script>unsafe</script>',port:'1-2.3',bus:'1',address:'4',vendor_id:'10c4',product_id:'ea60',speed_mbps:'12',devices:['/dev/ttyUSB0']}]:[]});return;
 }
 if(req.url.startsWith('/api/v1/host/time')&&req.method==='GET'){
  const needsSetup=!chronyInstalled||!timeEnabled||otherTimeServices.length>0;
  json({current_time:new Date(now).toISOString(),timezone:zone,timezones:req.url.includes('zones=1')?['Europe/Paris','America/New_York']:undefined,service:chronyInstalled?'chrony.service':'',chrony_installed:chronyInstalled,needs_setup:needsSetup,other_services:otherTimeServices,servers,enabled:timeEnabled,synchronized:!needsSetup&&timeSynchronized,server:!needsSetup?servers[0]:'',error:timeError});return;
 }
 if(req.method==='POST'&&req.url.startsWith('/api/v1/host/')){
  assert.equal(req.headers['x-jeehost-csrf'],'test');let data='';for await(const chunk of req)data+=chunk;const body=JSON.parse(data);actions.push([req.url,body]);
  if(req.url===rebootSchedulePath+'/preview'){json(rebootScheduleReport(body));return;}
  if(req.url===rebootSchedulePath){rebootSchedule=body;json(rebootScheduleReport(rebootSchedule));return;}
  if(req.url===unattendedPath){
   if(body.install_diagnostic){
    assert.deepEqual(body,{install_diagnostic:true});
    unattended.restart_check_available=true;
   }else if(body.frequency){
    assert.deepEqual(Object.keys(body),['frequency']);
    unattended.frequency=body.frequency;
   }else{
    assert.deepEqual(body,{enabled:!unattended.enabled});
    unattended={...unattended,enabled:body.enabled,active:body.enabled,lists_overdue:false};
   }
   tasks=[{id:'settings-'+actions.length,kind:'host-unattended-upgrades',status:'succeeded',logs:[],started_at:new Date().toISOString()}];
  }
  if(req.url==='/api/v1/host/hostname'){
   if(body.hostname.includes(' ')){json({error:'Nom d’hôte invalide'},400);return;}
   if(body.hostname==='blocked'){tasks=[{id:'hostname-failed',kind:'host-hostname-configure',status:'failed',step:'Configuration du nom',error:'Service hostname indisponible',logs:[],started_at:new Date().toISOString()}];}
   else{hostname=body.hostname;tasks=[{id:'hostname-saved',kind:'host-hostname-configure',status:'succeeded',step:'Nom d’hôte enregistré et appliqué : '+hostname,logs:[],started_at:new Date().toISOString()}];}
  }
  if(req.url==='/api/v1/host/time'){zone=body.timezone;servers=body.servers;tasks=[{id:'saved',kind:'host-time-configure',status:'succeeded',step:'Configuration enregistrée',logs:[],started_at:new Date().toISOString()}];}
  if(req.url==='/api/v1/host/time/setup'){assert.deepEqual(body,{});chronyInstalled=true;timeEnabled=true;timeSynchronized=true;otherTimeServices=[];timeSetupCount++;tasks=[{id:'chrony-setup-'+timeSetupCount,kind:'host-time-setup',status:'succeeded',step:'Chrony activé ; synchronisation automatique en cours',logs:[],started_at:new Date().toISOString()}];}
  if(req.url==='/api/v1/host/time/sync'){tasks=[{id:'sync',kind:'host-time-sync',status:'failed',step:'Attente',error:'Serveur NTP inaccessible',logs:[],started_at:new Date().toISOString()}];}
  if(req.url==='/api/v1/host/power'){assert.equal(body.confirm,true);power={action:body.action,expires_at:new Date(Date.now()+120000).toISOString()};}
  json({id:'host-task'},202);return;
 }
 const files={'/theme.js':'theme.js','/auth.js':'auth.js','/console.js':'console.js','/xterm.js':'xterm.js','/xterm-fit.js':'xterm-fit.js','/xterm.css':'xterm.css','/':'index.html','/app.js':'app.js','/style.css':'style.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
 if(!files[req.url]){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':req.url.endsWith('.js')?'text/javascript':req.url.endsWith('.css')?'text/css':req.url.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+files[req.url]));
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try{
 await mkdir('/tmp/jeehost-ui',{recursive:true});
 const page=await browser.newPage({viewport:{width:1280,height:1100},timezoneId:'America/Los_Angeles'});const confirmations=await observeConfirmations(page);
 page.on('pageerror',e=>errors.push(e.message));
 await page.goto('http://127.0.0.1:'+server.address().port+'/#hote');
 await page.waitForSelector('#time-setup:visible');
 await page.getByText('Aucun redémarrage planifié',{exact:true}).waitFor();
 assert.equal(separateScheduleReads,0,'disabled schedule is rendered from the first host status');
 assert.equal(await page.textContent('#time-setup'),'Installer Chrony');
 assert.equal(await page.isHidden('#time-form'),true,'NTP fields wait for Chrony setup');
 assert.equal(actions.length,0,'reading the time never installs or disables a daemon');
 await page.waitForFunction(()=>document.getElementById('host-unattended').checked);
 assert.equal(await page.inputValue('#host-unattended-frequency'),'monthly');
 assert.equal(await page.textContent('#host-unattended-count'),'0');
 assert.match(await page.textContent('#host-unattended-lists'),/11\/10\/2026.*23:25/);
 assert.equal(await page.textContent('#host-unattended-state'),'En retard');
 assert.match(await page.textContent('#warnings'),/Redémarrez la box complète/);
 assert.match(await page.textContent('#host-unattended-last'),/21\/10\/2026.*23:25/);
 confirmations.once(d=>d.dismiss());
 await page.click('#host-unattended');
 await page.waitForSelector('#action-confirm-dialog',{state:'hidden'});
 assert.equal(actions.length,0);
 assert.equal(await page.isChecked('#host-unattended'),true);
 assert.equal(unattendedReads,1);
 confirmations.once(d=>d.dismiss());
 await page.selectOption('#host-unattended-frequency','daily');
 await page.waitForSelector('#action-confirm-dialog',{state:'hidden'});
 assert.equal(actions.length,0);
 assert.equal(await page.inputValue('#host-unattended-frequency'),'monthly');
 for(const frequency of ['weekly','daily','monthly']){
  confirmations.once(d=>d.accept());
  await page.selectOption('#host-unattended-frequency',frequency);
  await page.waitForFunction(value=>document.getElementById('host-unattended-frequency').value===value,frequency);
  assert.deepEqual(actions.at(-1),[unattendedPath,{frequency}]);
  assert.equal(await page.isChecked('#host-unattended'),true);
 }
 confirmations.once(d=>d.accept());
 await page.click('#host-restart-install');
 await page.waitForFunction(()=>document.getElementById('host-restart-check').hidden && !document.getElementById('host-unattended').disabled);
 assert.deepEqual(actions.at(-1),[unattendedPath,{install_diagnostic:true}]);
 assert.equal(await page.isChecked('#host-unattended'),true);
 for(const enabled of [false,true]){
  confirmations.once(d=>d.accept());
  await page.click('#host-unattended');
  await page.waitForFunction(expected=>document.getElementById('host-unattended').checked===expected,enabled);
  assert.deepEqual(actions.at(-1),[unattendedPath,{enabled}]);
  assert.equal(await page.textContent('#host-unattended-state'),enabled?'Actives':'Désactivées');
  assert.equal(await page.isHidden('#warnings'),true);
  assert.equal(await page.textContent('#host-unattended-count'),'0','toggle preserves last run');
 }
 await page.setViewportSize({width:375,height:900});
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'Chrony setup fits mobile');
 await page.screenshot({path:'/tmp/jeehost-ui/chrony-install-mobile.png',fullPage:true});
 await page.click('#time-setup');
 await page.waitForFunction(()=>!document.getElementById('time-save').disabled);
 assert.equal(timeSetupCount,1);
 assert.equal(await page.isHidden('#time-setup'),true);
 timeEnabled=false;otherTimeServices=['ntpsec.service'];
 await page.waitForSelector('#time-setup:visible');
 assert.equal(await page.textContent('#time-setup'),'Configurer Chrony');
 assert.match(await page.textContent('#time-setup-hint'),/désactive les autres/);
 await page.click('#time-setup');
 await page.waitForFunction(()=>!document.getElementById('time-save').disabled);
 assert.equal(timeSetupCount,2);assert.deepEqual(otherTimeServices,[]);
 await page.setViewportSize({width:1280,height:1100});
 await page.waitForFunction(()=>!document.getElementById('time-save').disabled);
 await page.emulateMedia({colorScheme:'dark'});
 await page.waitForFunction(()=>document.documentElement.dataset.theme==='dark');
 assert.equal(await page.inputValue('#theme-preference'),'auto');
 await page.selectOption('#theme-preference','light');
 assert.equal(await page.evaluate(()=>document.documentElement.dataset.theme),'light','explicit light overrides a dark system');
 await page.selectOption('#theme-preference','dark');
 await page.emulateMedia({colorScheme:'light'});
 await page.reload();
 await page.waitForFunction(()=>!document.getElementById('time-save').disabled);
 assert.equal(await page.inputValue('#theme-preference'),'dark','preference survives reload');
 assert.equal(await page.evaluate(()=>getComputedStyle(document.body).backgroundColor),'rgb(15, 18, 13)');
 assert.equal(await page.locator('#hostname-input').evaluate(n=>getComputedStyle(n).backgroundColor),'rgb(33, 38, 29)');
 for(const width of [1280,375,320]) {
  await page.setViewportSize({width,height:1100});
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'theme settings fit '+width);
  await page.screenshot({path:'/tmp/jeehost-ui/theme-dark-'+width+'.png',fullPage:true});
 }
 await page.setViewportSize({width:1280,height:1100});
 await page.selectOption('#theme-preference','auto');
 assert.equal(await page.evaluate(()=>document.documentElement.dataset.theme),'light');
 assert.equal(hardwareReads,0,'inventory is not part of background polling');
 assert.equal(await page.textContent('#machine-type'),'Luna');
 assert.equal(await page.locator('#host-state').count(),0,'compatibility badge removed');
 assert.equal(await page.locator('#panel-hote h2').filter({hasText:/^Machine$/}).count(),0,'redundant machine heading removed');
 assert.equal(await page.locator('#hardware-open').evaluate(n=>n.parentElement.className),'card-head','Info replaces the badge');
 assert.equal(await page.locator('#update-check').evaluate(n=>n.closest('[role="tabpanel"]').id),'panel-hote');
 assert.equal(await page.locator('#storage-clean').evaluate(n=>n.closest('[role="tabpanel"]').id),'panel-services');
 assert.equal(await page.locator('#image-check').evaluate(n=>n.closest('[role="tabpanel"]').id),'panel-accueil');
 await page.click('#hardware-open');await page.waitForSelector('#hardware-content .hardware-section');
 await page.emulateMedia({colorScheme:'dark'});
 await page.waitForFunction(()=>document.documentElement.dataset.theme==='dark');
 assert.equal(await page.locator('#hardware-dialog').evaluate(n=>getComputedStyle(n).backgroundColor),'rgb(26, 30, 23)');
 await page.screenshot({path:'/tmp/jeehost-ui/theme-dark-dialog.png'});
 await page.emulateMedia({colorScheme:'light'});
 await page.waitForFunction(()=>document.documentElement.dataset.theme==='light');
 assert.match(await page.textContent('#hardware-content'),/Rockchip RK3328/);
 assert.match(await page.textContent('#hardware-content'),/1[\s\u202f]?512 MHz/);
 assert.match(await page.textContent('#hardware-content'),/32 Gio/);
 assert.match(await page.textContent('#hardware-content'),/Port 1-2.3 · bus 1 · adresse 4 · 12 Mbit/);
 const radios=page.locator('#hardware-content section').filter({has:page.getByRole('heading',{name:'Radios intégrées'})});
 assert.deepEqual(await radios.locator('dt').allTextContents(),['Zigbee','Port Z-Wave','LoRa SX1302']);
 assert.deepEqual(await radios.locator('dd').allTextContents(),['/dev/ttyUSB0','/dev/ttyS1','/dev/spidev0.0 · EUI 0011223344556677']);
 assert.equal(await page.locator('#hardware-content script').count(),0,'USB strings cannot inject HTML');
 await page.screenshot({path:'/tmp/jeehost-ui/hardware-desktop.png'});
 await page.setViewportSize({width:375,height:900});
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'inventory fits mobile');
 await page.screenshot({path:'/tmp/jeehost-ui/hardware-mobile.png'});
 usbConnected=false;await page.click('#hardware-refresh');
 await page.waitForFunction(()=>document.getElementById('hardware-content').textContent.includes('Aucun périphérique USB'));
 assert.doesNotMatch(await page.textContent('#hardware-content'),/ttyUSB0/,'refresh removes disconnected devices');
 assert.equal(await radios.count(),0,'no empty or stale radio section');
 hardwareError=true;await page.click('#hardware-refresh');await page.waitForSelector('#hardware-error:visible');
 assert.equal(await page.locator('#hardware-content .hardware-section').count(),0,'old hardware does not hide an inventory failure');
 hardwareError=false;await page.click('#hardware-refresh');await page.waitForSelector('#hardware-content .hardware-section');
 await page.keyboard.press('Escape');await page.waitForFunction(()=>!document.getElementById('hardware-dialog').open && document.getElementById('hardware-content').textContent==='');
 assert.equal(await page.textContent('#hardware-content'),'','closing clears the inventory');
 await page.setViewportSize({width:1280,height:1100});
 await page.goto('http://127.0.0.1:'+server.address().port+'/#evenements');
 await page.waitForSelector('#panel-evenements:visible');
 assert.equal(await page.textContent('#view-title'),'Événements','operations have their own page');
 await page.click('#tab-hote');
 await page.waitForFunction(()=>!document.getElementById('time-save').disabled);
 assert.match(await page.textContent('#host-clock'),/14:30:/,'host timezone, independent from browser');
 assert.equal(await page.inputValue('#time-servers'),'0.fr.pool.ntp.org');
 zone='';await page.waitForFunction(()=>document.getElementById('time-detail').textContent.includes('Fuseau non identifié'));
 assert.equal(await page.locator('#time-zone option:checked').textContent(),'Fuseau non identifié — choisir…','unknown timezone has an explicit label');
 assert.equal(await page.locator('#time-zone').evaluate(e=>e.checkValidity()),false,'unknown timezone cannot be silently saved');
 assert.match(await page.textContent('#host-clock'),/12:30:/,'unknown timezone explicitly displays UTC');
 zone='Etc/UTC';await page.waitForFunction(()=>document.getElementById('time-zone').value==='Etc/UTC');
 assert.equal(await page.locator('#time-zone option:checked').textContent(),'Etc/UTC','timezone absent from the initial list is still selected');
 zone='Europe/Paris';await page.waitForFunction(()=>document.getElementById('time-zone').value==='Europe/Paris');
 await page.fill('#time-servers','192.168.1.1, 2001:db8::1');
 await page.waitForTimeout(5500);
 assert.equal(await page.inputValue('#time-servers'),'192.168.1.1, 2001:db8::1','poll preserves unsaved input');
 await page.selectOption('#time-zone','America/New_York');
 await page.click('#time-save');
 await page.waitForFunction(()=>document.getElementById('time-message').textContent==='Dernière opération : Configuration enregistrée');
 assert.deepEqual(actions.find(([path])=>path==='/api/v1/host/time'),['/api/v1/host/time',{timezone:'America/New_York',servers:['192.168.1.1','2001:db8::1']}]);
 await page.waitForFunction(()=>document.getElementById('host-clock').textContent.includes('08:30:'));
 await page.click('#time-sync');
 await page.waitForFunction(()=>document.getElementById('time-error').textContent==='Serveur NTP inaccessible');
 assert.equal(await page.isVisible('#time-error'),true);
 tasks=[{id:'sync-ok',kind:'host-time-sync',status:'succeeded',step:'Synchronisation NTP confirmée',logs:[],started_at:new Date().toISOString()}];
 timeSynchronized=false;
 await page.waitForFunction(()=>document.getElementById('time-state').textContent==='En attente NTP');
 assert.equal(await page.textContent('#time-message'),'Dernière opération : Synchronisation NTP confirmée','past task success is explicitly distinct from current NTP state');
 timeSynchronized=true;
 await page.waitForFunction(()=>document.getElementById('time-state').textContent==='Synchronisée');
 assert.equal(await page.isDisabled('#time-sync'),false);
 timeEnabled=false;timeSynchronized=false;
 await page.waitForFunction(()=>document.getElementById('time-state').textContent==='À configurer');
 assert.equal(await page.isDisabled('#time-sync'),true,'a previous successful task does not imply the NTP service is running');
 timeEnabled=true;tasks=[];
 await page.waitForFunction(()=>!document.getElementById('time-sync').disabled);
 assert.equal(await page.textContent('#time-message'),'','removed task clears its feedback');
 assert.equal(await page.inputValue('#hostname-input'),'jeedom-luna');
 assert.equal(await page.isDisabled('#hostname-save'),true,'unchanged hostname cannot be submitted');
 await page.fill('#hostname-input','Jeedom-Bureau');
 await page.waitForTimeout(5500);
 assert.equal(await page.inputValue('#hostname-input'),'Jeedom-Bureau','poll preserves unsaved hostname');
 await page.click('#hostname-save');
 await page.waitForFunction(()=>document.getElementById('hostname').textContent==='jeedom-bureau');
 assert.deepEqual(actions.at(-1),['/api/v1/host/hostname',{hostname:'jeedom-bureau'}]);
 assert.equal(await page.inputValue('#hostname-input'),'jeedom-bureau');
 assert.equal(await page.textContent('#hostname'),'jeedom-bureau','machine card refreshes after rename');
 await page.fill('#hostname-input','bad name');await page.click('#hostname-save');
 await page.waitForFunction(()=>!document.getElementById('hostname-error').hidden&&document.getElementById('hostname-error').textContent==='Nom d’hôte invalide');
 assert.equal(await page.inputValue('#hostname-input'),'bad name','failed validation preserves input');
 assert.equal(await page.textContent('#hostname'),'jeedom-bureau');
 await page.fill('#hostname-input','blocked');await page.click('#hostname-save');
 await page.waitForFunction(()=>document.getElementById('hostname-error').textContent==='Service hostname indisponible');
 await page.fill('#hostname-input','jeedom-atelier');await page.click('#hostname-save');
 await page.waitForFunction(()=>document.getElementById('hostname').textContent==='jeedom-atelier');
 assert.equal(await page.isVisible('#hostname-error'),false,'retry clears hostname failure');
 tasks=[{id:'busy',kind:'host-check',status:'running',step:'Vérification des paquets hôte',logs:[],started_at:new Date().toISOString()}];
 await page.waitForFunction(()=>document.getElementById('hostname-input').disabled);
 assert.equal(await page.isDisabled('#host-unattended-frequency'),true);
 assert.equal(await page.isDisabled('#host-unattended'),true,'a running task blocks automatic update settings');
 assert.equal(await page.isEnabled('#theme-preference'),true,'appearance stays available during server operations');
 tasks=[];await page.waitForFunction(()=>!document.getElementById('hostname-input').disabled);
 await page.screenshot({path:'/tmp/jeehost-ui/host-time-desktop.png',fullPage:true});
 await page.setViewportSize({width:375,height:900});
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'host fits mobile');
 await page.screenshot({path:'/tmp/jeehost-ui/host-time-mobile.png',fullPage:true});
 hostname='a'.repeat(63);await page.waitForFunction(()=>document.getElementById('hostname').textContent.length===63);
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'long hostname fits mobile');
 const schedule=page.locator('.reboot-schedule');
 const scheduleToggle=schedule.getByRole('switch');
 const scheduleSave=schedule.getByRole('button',{name:'Enregistrer',exact:true});
 await scheduleToggle.check();
 assert.equal(await schedule.getByLabel('Jour de la semaine').count(),0);
 await schedule.getByRole('radio',{name:'Chaque semaine'}).check();
 await schedule.getByLabel('Jour de la semaine').selectOption('2');
 await schedule.getByRole('radio',{name:'Chaque mois'}).check();
 await schedule.getByLabel('Jour du mois').selectOption('31');
 await schedule.getByLabel('Heure',{exact:true}).fill('04:20');
 await page.waitForFunction(()=>document.querySelector('.reboot-schedule-footer strong').textContent.includes('04:20'));
 assert.match(await schedule.textContent(),/dernier jour du mois/);
 assert.equal(rebootSchedule.enabled,false,'preview never saves the draft');
 for(const width of [320,1280]){
  await page.setViewportSize({width,height:900});
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'reboot schedule fits '+width);
  await schedule.screenshot({path:'/tmp/jeehost-ui/reboot-schedule-'+width+'.png'});
 }
 await scheduleSave.click();
 await page.waitForFunction(()=>document.querySelector('.reboot-schedule-footer p').textContent==='Prochain redémarrage');
 assert.deepEqual(rebootSchedule,{enabled:true,frequency:'monthly',day:31,time:'04:20'});
 await page.reload();
 await page.waitForSelector('#reboot-schedule-monthday');
 assert.equal(await schedule.getByLabel('Jour du mois').inputValue(),'31','saved schedule survives reload');
 await schedule.getByLabel('Heure',{exact:true}).fill('');
 await scheduleToggle.uncheck();
 const disabledSaved=page.waitForResponse(response=>response.url().endsWith(rebootSchedulePath)&&response.request().method()==='POST');
 await scheduleSave.click();
 await disabledSaved;
 await page.waitForFunction(()=>document.querySelector('.reboot-schedule-footer strong').textContent==='Aucun redémarrage planifié');
 assert.equal(rebootSchedule.enabled,false);
 assert.equal(rebootSchedule.time,'04:20','disabling preserves the last valid time');
 await page.setViewportSize({width:375,height:900});
 const beforePower=actions.length;
 confirmations.once(d=>d.dismiss());await page.click('#host-reboot');assert.equal(actions.length,beforePower,'cancelled confirmation sends nothing');
 confirmations.once(d=>d.accept());await page.click('#host-reboot');
 await page.waitForFunction(()=>document.getElementById('power-message').textContent.includes('Redémarrage de l’hôte programmé'));
 assert.deepEqual(actions.at(-1),['/api/v1/host/power',{action:'reboot',confirm:true}]);
 assert.equal(await page.isDisabled('#time-save'),true,'pending reboot blocks time configuration');
 assert.equal(await page.isDisabled('#hostname-input'),true,'pending reboot blocks hostname configuration');
 power=null;await page.waitForFunction(()=>!document.getElementById('host-reboot').disabled);
 observation=true;await page.waitForFunction(()=>document.getElementById('host-reboot').disabled);
 assert.equal(await page.isDisabled('#host-unattended'),true);
 assert.equal(await page.isDisabled('#host-poweroff'),true);assert.equal(await page.isDisabled('#time-sync'),true);
 assert.equal(await page.isDisabled('#hostname-input'),true,'observation blocks hostname configuration');
 observation=false;await page.waitForFunction(()=>!document.getElementById('host-poweroff').disabled);
 confirmations.once(d=>d.accept());await page.click('#host-poweroff');
 await page.waitForFunction(()=>document.getElementById('power-message').textContent.includes('Arrêt de l’hôte programmé'));
 assert.deepEqual(actions.at(-1),['/api/v1/host/power',{action:'poweroff',confirm:true}]);
 assert.equal(separateScheduleReads,0,'navigation and refreshing do not poll a standalone schedule endpoint');
 assert.deepEqual(errors,[]);console.log('Host web: hostname, polling, NTP, reboot schedule, power confirmations, observation and mobile layout passed.');
}finally{await browser.close();await new Promise(r=>server.close(r));}
