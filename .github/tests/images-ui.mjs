import {serveBranding} from './branding.mjs';
import {observeConfirmations} from './confirmations.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const manifest=JSON.parse(await readFile('internal/deploy/testdata/mqtt2-mosquitto.json','utf8'));
const catalog=[{id:manifest.id,name:manifest.name,definition:manifest,actions:['install','start','stop','restart','recreate','update','remove','revert']}];
const digest='sha256:'+'a'.repeat(64),nextDigest='sha256:'+'b'.repeat(64);
let core='ghcr.io/jeedom/core:4.6.2',broker='docker.io/library/eclipse-mosquitto:2.0',installed=false,cleaned=false,storageError=false,sharedOnly=false,tasks=[];
let coreHistory=[],brokerHistory=[],corePinned='ghcr.io/jeedom/core@'+digest,brokerPinned='',pendingCore=false,pendingBroker=false;
const calls=[],errors=[];
const server=createServer(async(req,res)=>{
  if (await serveBranding(req, res)) return;
 const json=(v,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(v));};
 if(req.url==='/api/v1/session'){json({authenticated:true,csrf_token:'test'});return;}
 if(req.url==='/api/v1/tasks'){json(tasks);return;}
 if(req.url==='/api/v1/backups'){json({backups:[]});return;}
 if(req.url.startsWith('/api/v1/host/time')){json({current_time:new Date().toISOString(),timezone:'Europe/Paris',servers:[]});return;}
 if(req.url==='/api/v1/status'){
  json({version:'0.9.0',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeedom Luna',docker:{state:'available'},distribution:'Debian 11',architecture:'arm64',checked_at:new Date().toISOString()},network:{interfaces:[]},tasks,installation:{enabled:true,instance_status:'healthy',container_status:'running',state:{id:'a'.repeat(32),phase:'ready',mode:'auto',desired:'running',recovery:{},settings:{image:core},pinned_image:corePinned,image_history:coreHistory,image_change:pendingCore?{target:corePinned}:undefined}},self_update:{enabled:false},service_catalog:catalog,services:[{name:'Mosquitto',image:broker,status:installed?'running':'not-installed',installed,config_ready:true,pinned_image:brokerPinned,image_history:brokerHistory,pending_image:pendingBroker?broker:undefined}]});return;
 }
 if(req.url==='/api/v1/storage'){
  if(storageError){json({error:'Docker inaccessible'},409);return;}
  json({images_bytes:cleaned?2**30:2*2**30,volumes_bytes:3*2**30,volumes_complete:true,reclaimable_bytes:cleaned||sharedOnly?0:2**30,revision:'c'.repeat(64),candidates:cleaned?[]:[{id:nextDigest,references:['ghcr.io/jeedom/core@'+nextDigest],size_bytes:2**30}]});return;
 }
 if(req.method==='POST'){
  assert.equal(req.headers['x-jeehost-csrf'],'test');let raw='';for await(const chunk of req)raw+=chunk;const body=JSON.parse(raw);calls.push([req.url,body]);
  if(req.url==='/api/v1/image/update'){assert.equal(body.confirm,true);coreHistory=[{reference:core,pinned_image:corePinned}];core='ghcr.io/jeedom/core:'+body.version;corePinned='ghcr.io/jeedom/core@'+nextDigest;}
  else if(req.url==='/api/v1/services/mosquitto/install'){installed=true;broker='docker.io/library/eclipse-mosquitto:'+body.version;brokerPinned='docker.io/library/eclipse-mosquitto@'+digest;}
  else if(req.url==='/api/v1/services/mosquitto/update'){assert.equal(body.confirm,true);brokerHistory=[{reference:broker,pinned_image:brokerPinned}];broker='docker.io/library/eclipse-mosquitto@'+body.versions.broker;brokerPinned=broker;}
  else if(req.url==='/api/v1/image/revert'){assert.equal(body.confirm,true);const target=coreHistory.find(i=>i.pinned_image===body.image);assert.ok(target);coreHistory=[{reference:core,pinned_image:corePinned}];core=target.reference;corePinned=target.pinned_image;}
  else if(req.url==='/api/v1/services/mosquitto/revert'){assert.equal(body.confirm,true);const target=brokerHistory.find(i=>i.pinned_image===body.image);assert.ok(target);brokerHistory=[{reference:broker,pinned_image:brokerPinned}];broker=target.reference;brokerPinned=target.pinned_image;}
  else if(req.url==='/api/v1/storage/clean-images'){
   assert.deepEqual(body,{confirm:true,revision:'c'.repeat(64)});cleaned=true;tasks=[{id:'cleaned',kind:'images-clean',status:'succeeded',step:'Nettoyage terminé',logs:[],started_at:new Date().toISOString()}];
  }else{json({error:'unexpected endpoint'},400);return;}
  json({id:'task'},202);return;
 }
 const files={'/theme.js':'theme.js','/auth.js':'auth.js','/console.js':'console.js','/xterm.js':'xterm.js','/xterm-fit.js':'xterm-fit.js','/xterm.css':'xterm.css','/':'index.html','/app.js':'app.js','/style.css':'style.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
 if(!files[req.url]){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':req.url.endsWith('.js')?'text/javascript':req.url.endsWith('.css')?'text/css':req.url.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+files[req.url]));
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try{
 const page=await browser.newPage({viewport:{width:1280,height:1000}});const confirmations=await observeConfirmations(page);page.on('pageerror',e=>errors.push(e.message));
 await page.goto('http://127.0.0.1:'+server.address().port);
 await page.waitForFunction(()=>!document.getElementById('image-version').disabled);
 await page.locator('.image-maintenance summary').click();
 assert.equal(await page.textContent('#image-history'),'Aucune image précédente.');
 assert.equal(await page.locator('.image-maintenance #image-version').count(),1);
 assert.equal(await page.locator('.service-maintenance #version-mosquitto-broker').count(),0,'uninstalled services have no card');
 await page.fill('#image-version','4.6.3');await page.waitForTimeout(2700);
 assert.equal(await page.inputValue('#image-version'),'4.6.3','poll preserves version choice');
 await page.click('#image-select');
 assert.equal(await page.inputValue('#image-transition-strategy'),'backup','backup is selected by default');
 await page.selectOption('#image-transition-strategy','direct');
 assert.match(await page.textContent('#image-transition-description'),/sans créer de sauvegarde/);
 await page.click('#image-transition-cancel');assert.equal(calls.length,0,'cancel does not replace core');
 await page.click('#image-select');assert.equal(await page.inputValue('#image-transition-strategy'),'backup','each new change defaults to backup');
 await page.click('#image-transition-submit');await page.waitForFunction(()=>document.getElementById('image-reference').textContent.endsWith(':4.6.3'));
 assert.deepEqual(calls.at(-1),['/api/v1/image/update',{version:'4.6.3',instance_id:'a'.repeat(32),strategy:'backup',confirm:true}]);
 await page.click('#tab-services');await page.click('#services-add-open');await page.fill('#service-version','2.0.22');await page.click('#service-install');await page.waitForFunction(()=>document.getElementById('mosquitto-state')?.textContent==='Actif');
 assert.deepEqual(calls.at(-1),['/api/v1/services/mosquitto/install',{version:'2.0.22',ports:{broker:manifest.containers[0].ports.map(port=>({...port,protocol:port.protocol||'tcp'}))}}]);
 await page.locator('.service-maintenance summary').click();
 await page.fill('#version-mosquitto-broker',nextDigest);confirmations.once(d=>d.accept());await page.click('#mosquitto-update');await page.waitForFunction(()=>document.getElementById('mosquitto-title').title.startsWith('docker.io/library/eclipse-mosquitto@sha256:'));
 assert.deepEqual(calls.at(-1),['/api/v1/services/mosquitto/update',{confirm:true,versions:{broker:nextDigest}}]);
 pendingBroker=true;await page.waitForFunction(()=>document.querySelector('#history-mosquitto-broker button').disabled);
 pendingBroker=false;await page.waitForFunction(()=>!document.querySelector('#history-mosquitto-broker button').disabled);
 const beforeRevert=calls.length;confirmations.once(d=>d.dismiss());await page.click('#history-mosquitto-broker button');assert.equal(calls.length,beforeRevert,'cancel does not revert');
 confirmations.once(d=>{assert.match(d.message(),/données actuelles/);return d.accept();});await page.click('#history-mosquitto-broker button');
 await page.waitForFunction(()=>document.getElementById('mosquitto-title').title.split('\n')[0].endsWith(':2.0.22'));
 assert.deepEqual(calls.at(-1),['/api/v1/services/mosquitto/revert',{container:'broker',image:'docker.io/library/eclipse-mosquitto@'+digest,confirm:true}]);
 await page.setViewportSize({width:375,height:900});assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'service history fits mobile');
 await page.screenshot({path:'/tmp/jeehost-ui/image-history-service-mobile.png',fullPage:true});
 await page.click('#tab-accueil');
 pendingCore=true;await page.waitForFunction(()=>document.querySelector('#image-history button').disabled);
 pendingCore=false;await page.waitForFunction(()=>!document.querySelector('#image-history button').disabled);
 await page.click('#image-history button');
 await page.selectOption('#image-transition-strategy','restore');
 assert.match(await page.textContent('#image-transition-description'),/tous les fichiers Jeedom et la base de données sont effacés/);
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'transition dialog fits mobile');
 await page.screenshot({path:'/tmp/jeehost-ui/image-transition-restore-mobile.png'});
 await page.click('#image-transition-submit');
 await page.waitForFunction(()=>document.getElementById('image-reference').textContent.endsWith(':4.6.2'));
 assert.deepEqual(calls.at(-1),['/api/v1/image/revert',{image:'ghcr.io/jeedom/core@'+digest,instance_id:'a'.repeat(32),strategy:'restore',confirm:true}]);
 assert.match(await page.textContent('#image-history'),/4.6.3/,'image just left is available for another revert');
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'core history fits mobile');
 await page.screenshot({path:'/tmp/jeehost-ui/image-history-core-mobile.png',fullPage:true});
 await page.setViewportSize({width:1280,height:1000});
 await page.screenshot({path:'/tmp/jeehost-ui/image-history-core-desktop.png',fullPage:true});
 await page.click('#tab-services');await page.waitForFunction(()=>!document.getElementById('storage-clean').disabled);
 assert.equal(await page.textContent('#storage-images'),'2 Gio');assert.equal(await page.textContent('#storage-volumes'),'3 Gio');
 assert.equal(await page.textContent('#storage-reclaimable'),'Au moins 1 Gio');
 sharedOnly=true;await page.click('#storage-refresh');await page.waitForFunction(()=>document.getElementById('storage-reclaimable').textContent==='À mesurer au nettoyage');
 await page.locator('#storage-candidates summary').click();
 const before=calls.length;confirmations.once(d=>d.dismiss());await page.click('#storage-clean');assert.equal(calls.length,before,'cancel does not clean images');
 await page.screenshot({path:'/tmp/jeehost-ui/images-storage-desktop.png',fullPage:true});
 await page.setViewportSize({width:375,height:900});assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'long image digests fit mobile');
 await page.screenshot({path:'/tmp/jeehost-ui/images-storage-mobile.png',fullPage:true});
 confirmations.once(d=>{assert.match(d.message(),new RegExp(nextDigest));return d.accept();});await page.click('#storage-clean');
 await page.waitForFunction(()=>document.getElementById('storage-images').textContent==='1 Gio');
 assert.equal(await page.textContent('#storage-volumes'),'3 Gio');assert.equal(await page.isDisabled('#storage-clean'),true);
 storageError=true;await page.click('#storage-refresh');await page.waitForFunction(()=>document.getElementById('storage-error').textContent==='Docker inaccessible');assert.equal(await page.isDisabled('#storage-clean'),true);
 assert.deepEqual(errors,[]);console.log('Images web: core tag, Mosquitto tag/digest, preserved input, storage totals, confirmed/cancelled cleanup, errors and mobile layout passed.');
}finally{await browser.close();await new Promise(r=>server.close(r));}
