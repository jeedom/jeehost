import {serveBranding} from './branding.mjs';
import {observeConfirmations} from './confirmations.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const manifest=JSON.parse(await readFile('internal/deploy/testdata/mqtt2-mosquitto.json','utf8'));
const catalog=[{id:manifest.id,name:manifest.name,definition:manifest,actions:['install','start','stop','restart','recreate','update','remove','revert'],setup_hint:'Préparez la configuration dans MQTT Manager.'}];
let status='not-installed', installed=false, ready=false;
let metrics={cpu_percent:2.5,cpu_count:2,memory_bytes:12*1024**2,memory_limit_bytes:96*1024**2,memory_percent:12.5}, disk={bytes:3*1024**2,sampled_at:new Date().toISOString()};
let jeedomDisk={bytes:2*1024**3,sampled_at:new Date().toISOString()};
const actions=[], errors=[];
let external={containers:[],projects:[]};
const externalCalls=[],logReads=[];
let logDelay=0;
const server=createServer(async(req,res)=>{
  if (await serveBranding(req, res)) return;
 const json=(value,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
 if(req.url==='/api/v1/session'){json({authenticated:true,csrf_token:'test'});return;}
 if(req.url==='/api/v1/tasks'){json([]);return;}
 if(req.url==='/api/v1/backups'){json({backups:[]});return;}
 if(req.url==='/api/v1/status'){
  json({version:'0.7.0',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeedom Luna',docker:{state:'available'},distribution:'Debian 11',architecture:'arm64',checked_at:new Date().toISOString()},network:{interfaces:[]},tasks:[],installation:{disk:jeedomDisk,enabled:true,instance_status:'stopped',container_status:'exited',state:{id:'a'.repeat(32),phase:'ready',mode:'manual',desired:'stopped',recovery:{},pinned_image:'ghcr.io/jeedom/core@sha256:'+'a'.repeat(64)}},self_update:{enabled:false},docker_services:external,log_sources:[
    {id:'system',label:'Système · toutes les unités'},
    ...(installed?[{id:'service:mosquitto:broker',label:'Mosquitto',group:'Services Jeehost'}]:[]),
    ...external.containers.map(c=>({id:'container:'+c.id,label:c.project?c.project+' / '+c.name:c.name,group:'Autres conteneurs'})),
  ],service_catalog:catalog,services:[{name:'Mosquitto',image:'docker.io/library/eclipse-mosquitto:2.0',status,installed,config_ready:ready,resources:metrics,disk,error:status==='busy'?'Une opération est en cours':status==='conflict'?'Configuration Docker modifiée':undefined}]});return;
 }
 if(req.url.startsWith('/api/v1/docker-services/')&&new URL(req.url,'http://localhost').pathname.endsWith('/logs')){
  assert.equal(new URL(req.url,'http://localhost').searchParams.get('paged'),'1','log reads use pagination');
  const id=new URL(req.url,'http://localhost').pathname.split('/')[4];logReads.push(id);const wait=logDelay;
  await new Promise(r=>setTimeout(r,wait));
  if(!external.containers.some(c=>c.id===id)){json({error:'Conteneur absent'},409);return;}
  json({logs:id+' Container <script>unsafe</script>\n'});return;
 }
 if(req.url.startsWith('/api/v1/logs?source=')){const source=new URL(req.url,'http://localhost').searchParams.get('source');logReads.push(source);json({logs:source==='mosquitto'?'Broker actif <script>test</script>\n':'Journal '+source});return;}
 if(req.method==='POST'&&req.url.startsWith('/api/v1/docker-services/')){
  assert.equal(req.headers['x-jeehost-csrf'],'test');
  let data='';for await(const chunk of req)data+=chunk;const body=JSON.parse(data);
  const action=req.url.split('/').at(-1);externalCalls.push({action,...body});
  assert.match(body.revision,/^[a-f0-9]{64}$/);
  if(['remove','recreate','update'].includes(action))assert.equal(body.confirm,true);
  const selected=external.containers.filter(c=>c.id===body.target||c.project_id===body.target);
  for(const c of selected)if(['start','stop','restart'].includes(action))c.status=action==='stop'?'exited':'running';
  if(action==='remove')external.containers=external.containers.filter(c=>!selected.includes(c));
  json({id:'docker-task'},202);return;
 }
 if(req.url.startsWith('/api/v1/services/mosquitto/logs')){json({logs:'Broker actif <script>test</script>\n'});return;}
 if(req.method==='POST'&&req.url.startsWith('/api/v1/services/mosquitto/')){
  assert.equal(req.headers['x-jeehost-csrf'],'test');
  let data='';for await(const chunk of req)data+=chunk;const body=JSON.parse(data);
  const action=req.url.split('/').at(-1);actions.push(action);
  if(['update','recreate','remove'].includes(action))assert.equal(body.confirm,true);
  installed=action!=='remove';status=action==='stop'?'exited':action==='remove'?'missing':'running';json({id:'service-task'},202);return;
 }
 const files={'/theme.js':'theme.js','/auth.js':'auth.js','/console.js':'console.js','/xterm.js':'xterm.js','/xterm-fit.js':'xterm-fit.js','/xterm.css':'xterm.css','/':'index.html','/app.js':'app.js','/style.css':'style.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
 if(!files[req.url]){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':req.url.endsWith('.js')?'text/javascript':req.url.endsWith('.css')?'text/css':req.url.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+files[req.url]));
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try{
 const page=await browser.newPage({viewport:{width:1280,height:1050}});const confirmations=await observeConfirmations(page);
 page.on('pageerror',e=>errors.push(e.message));confirmations.on(dialog=>dialog.accept());
 await page.goto('http://127.0.0.1:'+server.address().port+'/#services');
 await page.waitForFunction(()=>document.querySelectorAll('#service-type option').length===1);
 assert.equal(await page.getAttribute('#tab-services','aria-selected'),'true');
 assert.equal(await page.locator('#service-mosquitto').isVisible(),false,'uninstalled broker is absent from the list');
 assert.equal(await page.isEnabled('#services-add-open'),true);
 await page.click('#services-add-open');
 assert.equal(await page.inputValue('#service-type'),'mosquitto');
 assert.equal(await page.isDisabled('#service-install'),true,'configuration must be prepared first');
 assert.equal(await page.isVisible('#service-setup'),true);
 await page.screenshot({path:'/tmp/jeehost-ui/service-picker-desktop.png',fullPage:true});
 await page.setViewportSize({width:320,height:900});
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'service picker fits mobile');
 await page.screenshot({path:'/tmp/jeehost-ui/service-picker-mobile.png',fullPage:true});
 await page.setViewportSize({width:1280,height:1050});
 await page.click('#service-close');
 assert.equal(await page.isVisible('#service-dialog'),false);
 await page.click('#services-add-open');
 ready=true;await page.waitForFunction(()=>!document.getElementById('service-install').disabled);
 await page.click('#service-install');await page.waitForFunction(()=>document.getElementById('mosquitto-state')?.textContent==='Actif');
 assert.match(await page.textContent('#mosquitto-cpu'),/2,5\s%/);
 assert.equal(await page.textContent('#mosquitto-memory'),'12 Mio');
 assert.equal(await page.textContent('#mosquitto-disk'),'3 Mio');
 assert.match(await page.getAttribute('#mosquitto-title','title'),/docker.io\/library\/eclipse-mosquitto:2.0/);
 assert.equal(await page.locator('.service-reference').count(),0,'the image is only in the name tooltip');
 const withMetrics=await page.locator('.service-panel').boundingBox();
 const geometry=locator=>locator.evaluate(n=>{const s=getComputedStyle(n);return {height:n.getBoundingClientRect().height,padding:s.padding,font:s.font};});
 const stopGeometry=await geometry(page.locator('#mosquitto-stop'));
 for(const id of ['mosquitto-restart','mosquitto-logs-broker'])assert.deepEqual(await geometry(page.locator('#'+id)),stopGeometry,'service action sizes match');
 const stopColor=await page.locator('#mosquitto-stop').evaluate(n=>getComputedStyle(n).borderTopColor.match(/\d+/g).map(Number));
 assert.ok(stopColor[0]>stopColor[1]*1.5 && stopColor[0]>stopColor[2]*1.5,'stop has the destructive action border');
 assert.equal(await page.isVisible('#service-dialog'),false,'successful installation closes the picker');
 assert.equal(await page.isDisabled('#services-add-open'),true,'installed services cannot be added twice');
 assert.ok(await page.locator('#mosquitto-cpu').evaluate(n=>parseFloat(getComputedStyle(n.parentElement).fontSize))>=17,'metrics are readable');
 assert.equal(await page.locator('#mosquitto-cpu-meter').evaluate(n=>n.value),2.5,'CPU value and bar use the same host capacity');
 assert.equal(await page.locator('#mosquitto-cpu-meter').evaluate(n=>n.title),'','no CPU scale explanation');
 assert.equal(await page.locator('#mosquitto-memory-meter').evaluate(n=>n.value),12.5,'RAM bar uses the Docker memory limit');
 await page.click('#tab-accueil');
 assert.equal(await page.textContent('#instance-disk'),'2 Gio','disk available even when Jeedom is stopped');
 jeedomDisk=null;
 await page.waitForFunction(()=>document.getElementById('instance-disk').textContent==='—');
 await page.click('#tab-services');
 assert.equal(logReads.length,0,'opening Services does not load logs');
 assert.equal(await page.locator('.service-panel #mosquitto-logs-broker').count(),1);
 assert.equal(await page.locator('#mosquitto-logs').count(),0,'no separate log panel');
 assert.ok(withMetrics.height<220,'collapsed service card is compact');
 await page.click('#mosquitto-logs-broker');
 await page.waitForFunction(()=>document.getElementById('logs-output').textContent.startsWith('Broker actif'));
 assert.equal(await page.getAttribute('#tab-logs','aria-selected'),'true');
 assert.equal(await page.inputValue('#logs-source'),'service:mosquitto:broker');
 assert.match(await page.textContent('#logs-output'),/<script>test<\/script>/);
 assert.equal(await page.locator('#logs-output script').count(),0);
 await page.click('#tab-services');
 await page.screenshot({path:'/tmp/jeehost-ui/services-desktop.png',fullPage:true});
 for(const width of [320,375,640]){
  await page.setViewportSize({width,height:900});
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'metrics fit width '+width);
 }
 await page.setViewportSize({width:375,height:900});
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'services and navigation fit mobile');
 await page.screenshot({path:'/tmp/jeehost-ui/services-mobile.png',fullPage:true});
 const mobileStop=await geometry(page.locator('#mosquitto-stop'));
 assert.ok(mobileStop.height>=44,'touch actions have a 44px target');
 await page.click('#mosquitto-stop');await page.waitForFunction(()=>document.getElementById('mosquitto-state')?.textContent==='Arrêté');
 assert.equal(await page.textContent('#mosquitto-cpu'),'—','stopped service hides old CPU');
 assert.equal(await page.textContent('#mosquitto-memory'),'—','stopped service hides old memory');
 assert.equal(await page.isVisible('#mosquitto-cpu-meter'),false);
 assert.equal(await page.isVisible('#mosquitto-memory-meter'),false);
 assert.equal(await page.textContent('#mosquitto-disk'),'3 Mio','stopped service keeps persistent disk');

 assert.deepEqual(await geometry(page.locator('#mosquitto-start')),mobileStop,'green start uses the same dimensions');
 assert.deepEqual(await page.locator('#mosquitto-start').evaluate(n=>{const size=()=>{const r=n.getBoundingClientRect();return [r.width,r.height];};const primary=size();n.classList.add('secondary');const secondary=size();n.classList.remove('secondary');return [primary,secondary];}).then(([a,b])=>a.map((v,i)=>v-b[i])),[0,0],'color alone never changes button width or height');
 await page.click('#mosquitto-start');await page.waitForFunction(()=>document.getElementById('mosquitto-state')?.textContent==='Actif');
 metrics={cpu_percent:100,cpu_count:2,memory_bytes:0,memory_percent:0};
 await page.waitForFunction(()=>document.getElementById('mosquitto-cpu').textContent.startsWith('100'));
 assert.equal(await page.locator('#mosquitto-cpu-meter').evaluate(n=>n.value),100,'all cores fill the CPU bar');
 metrics={cpu_percent:0,cpu_count:2,memory_bytes:0,memory_percent:0};disk={bytes:0,sampled_at:new Date().toISOString()};
 await page.waitForFunction(()=>document.getElementById('mosquitto-memory').textContent==='0 Mio' && document.getElementById('mosquitto-cpu').textContent.startsWith('0 '));
 assert.match(await page.textContent('#mosquitto-cpu'),/^0\s%$/);
 assert.equal(await page.textContent('#mosquitto-disk'),'0 Mio');
 assert.equal(await page.isVisible('#mosquitto-memory-meter'),true,'zero is an available measurement');
 assert.equal(await page.locator('#mosquitto-memory-meter').evaluate(n=>n.value),0);
 metrics={cpu_percent:null,memory_bytes:null};disk=null;
 await page.waitForFunction(()=>document.getElementById('mosquitto-memory').textContent==='—');
 assert.equal(await page.textContent('#mosquitto-cpu'),'—');
 assert.equal(await page.textContent('#mosquitto-disk'),'—');
 await page.locator('.service-maintenance summary').click();
 for(const action of ['restart','recreate','update']){await Promise.all([page.waitForResponse(r=>new URL(r.url()).pathname==='/api/v1/services/mosquitto/'+action),page.click('#mosquitto-'+action)]);await page.waitForFunction(()=>!document.getElementById('mosquitto-restart').disabled);}
 status='busy';
 await page.waitForFunction(()=>document.getElementById('mosquitto-state').title.includes('Dernier relevé'));
 assert.equal(await page.textContent('#mosquitto-state'),'Actif','contention preserves the active service');
 assert.equal(await page.isVisible('#service-error-mosquitto'),false,'contention is not an error');
 assert.equal(await page.isVisible('#mosquitto-start'),false,'an active service never looks stopped');
 assert.equal(await page.isDisabled('#mosquitto-stop'),true,'commands remain blocked');
 assert.equal(await page.isVisible('#service-mosquitto'),true,'temporary contention keeps an existing card');
 status='running';await page.waitForFunction(()=>!document.getElementById('mosquitto-remove').disabled);
 await page.click('#mosquitto-remove');await page.waitForFunction(()=>!document.querySelector('#service-mosquitto'));
 assert.equal(await page.locator('#service-mosquitto').isVisible(),false,'removed broker disappears');
 assert.equal(await page.isEnabled('#services-add-open'),true,'removed broker can be installed again');
 installed=true;status='conflict';await page.waitForFunction(()=>document.getElementById('mosquitto-state')?.textContent==='À vérifier');
 assert.equal(await page.isDisabled('#mosquitto-start'),true);
 assert.deepEqual(actions,['install','stop','start','restart','recreate','update','remove']);
 const allActions=['start','stop','restart','recreate','update','remove'];
 const container=(id,name,project='',service='',project_id='')=>({id:id.repeat(64),name,image:'redis:7',status:'running',project,service,project_id,revision:'f'.repeat(64),actions:[...allActions],resources:{cpu_percent:3.2,cpu_count:4,memory_bytes:16*1024**2}});
 const projectID='project-'+'1'.repeat(64);
 external={containers:[container('a','Redis <script>'),container('b','single-web','single','web','project-'+'2'.repeat(64)),container('c','application-web','application','web',projectID),container('d','application-db','application','db',projectID)],projects:[{id:projectID,name:'application',revision:'f'.repeat(64),actions:[...allActions]},{id:'project-'+'2'.repeat(64),name:'single',revision:'f'.repeat(64),actions:[...allActions]}]};
 external.containers[1].status='exited';external.containers[1].actions=['start','stop','restart','remove'];external.containers[1].reason='Fichier Compose absent';
 await page.waitForFunction(()=>document.querySelectorAll('.external-container').length===4);
 assert.equal(await page.locator('.compose-project').count(),1,'only multi-container projects need a group');
 assert.equal(await page.locator('.compose-project .external-container').count(),2);
 assert.equal(await page.locator('#docker-services script').count(),0);
 const solo=page.locator('[data-container="'+'a'.repeat(64)+'"]');
 assert.equal(await solo.locator('progress').first().evaluate(n=>n.value),3.2,'external container CPU is already normalized');
 assert.equal(await page.locator('.compose-project > .section-head progress').first().evaluate(n=>n.value),6.4,'Compose adds the normalized CPU of its members');
 const projectToggle=page.locator('.compose-project > .service-bottom .service-members-toggle');
 assert.deepEqual(await page.locator('.compose-project > .service-bottom > .service-lifecycle > :visible').allTextContents(),['Tout arrêter','Tout redémarrer','Conteneurs (2)'],'Compose uses the shared action order');
 assert.equal(await projectToggle.textContent(),'Conteneurs (2)');assert.equal(await projectToggle.getAttribute('aria-expanded'),'false');
 assert.equal(await page.locator('.compose-containers').isVisible(),false,'Compose members start collapsed');
 assert.equal(await solo.locator('h3').getAttribute('title'),'redis:7');
 await projectToggle.press('Enter');await page.waitForTimeout(2200);
 assert.deepEqual(await solo.locator(':scope > .service-bottom > .service-lifecycle > :visible').allTextContents(),['Arrêter','Redémarrer','Lire les journaux'],'external containers use the shared action order');
 assert.equal(await projectToggle.getAttribute('aria-expanded'),'true','polling preserves expanded Compose members');
 assert.equal(externalCalls.length,0,'expanding Compose does not invoke a Docker action');
 const single=page.locator('[data-container="'+'b'.repeat(64)+'"]');
 assert.match(await single.textContent(),/Compose · single/);
 await single.locator('summary').click();
 assert.equal(await single.locator('[data-action="recreate"]').isDisabled(),true);
 await single.locator('[data-action="start"]').click();
 await page.waitForFunction(()=>document.querySelector('[data-container="'+'b'.repeat(64)+'"] .pill').textContent==='Actif');
 assert.equal(await projectToggle.isEnabled(),true,'Compose disclosure remains available after a Docker action');
 assert.equal(await page.locator('optgroup[label="Autres conteneurs"] option').count(),4);
 assert.equal(await page.locator('.compose-project>.service-bottom details[open]').count(),0,'advanced project actions are collapsed');
 const advanced=page.locator('.compose-project>.service-bottom details');
 await advanced.locator('summary').click();
 assert.equal(await advanced.locator('[data-action="remove"]').isVisible(),true);
 await advanced.locator('summary').click();
 for(const [id,card] of [['a',solo],['b',single],['c',page.locator('[data-container="'+'c'.repeat(64)+'"]')]]){
  await card.locator('[data-logs]').click();
  await page.waitForFunction(id=>document.getElementById('logs-output').textContent.startsWith(id.repeat(64)),id);
  assert.equal(await page.getAttribute('#tab-logs','aria-selected'),'true');
  assert.equal(await page.inputValue('#logs-source'),'container:'+id.repeat(64));
  assert.match(await page.textContent('#logs-output'),/<script>unsafe<\/script>/);
  assert.equal(await page.locator('#logs-output script').count(),0);
  const count=logReads.length;
  await page.waitForFunction(()=>!document.getElementById('logs-refresh').disabled);
  if(id==='a'){
   await page.waitForTimeout(2400);assert.ok(logReads.length>count,'external journal follows live');
   await page.uncheck('#logs-live');
  }
  await page.click('#tab-services');
  const paused=logReads.length;await page.waitForTimeout(2200);assert.equal(logReads.length,paused,'leaving Logs stops reads');
 }
 // A pending external response cannot overwrite the next service journal.
 logDelay=1200;
 const pending=page.waitForRequest(r=>new URL(r.url()).pathname.endsWith('/'+ 'a'.repeat(64)+'/logs'));
 await solo.locator('[data-logs]').click();await pending;
 await page.selectOption('#logs-source','service:mosquitto:broker');
 await page.waitForFunction(()=>document.getElementById('logs-output').textContent.startsWith('Broker actif'));
 await page.waitForTimeout(1400);assert.match(await page.textContent('#logs-output'),/^Broker actif/);
 logDelay=0;
 await page.click('#tab-services');
 await solo.locator('summary').click();await solo.locator('[data-action="recreate"]').click();
 await page.waitForFunction(()=>!document.querySelector('[data-container="'+'a'.repeat(64)+'"] [data-action="recreate"]').disabled);
 assert.equal(await solo.locator('details').getAttribute('open'),'','polling retains maintenance state');
 await page.locator('.compose-project>.service-bottom [data-action="stop"]').click();
 await page.waitForFunction(()=>[...document.querySelectorAll('.compose-project .external-container .pill')].every(n=>n.textContent==='Arrêté'));
 for(const width of [320,375,640,1280]){
  await page.setViewportSize({width,height:1050});
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'external services fit '+width);
 }
 await page.screenshot({path:'/tmp/jeehost-ui/docker-services-desktop.png',fullPage:true});
 await page.setViewportSize({width:375,height:950});await page.screenshot({path:'/tmp/jeehost-ui/docker-services-mobile.png',fullPage:true});
 await solo.locator('[data-action="remove"]').click();
 await page.waitForFunction(()=>document.querySelectorAll('.external-container').length===3);
 // A source removed by another client remains selected and reports its absence.
 await page.click('#tab-logs');await page.selectOption('#logs-source','container:'+'b'.repeat(64));
 await page.waitForFunction(()=>document.getElementById('logs-output').textContent.startsWith('b'.repeat(64)));
 external.containers=external.containers.filter(c=>c.id!=='b'.repeat(64));
 await page.waitForFunction(()=>document.getElementById('logs-source').selectedOptions[0].textContent.endsWith(' · absent'));
 assert.equal(await page.inputValue('#logs-source'),'container:'+'b'.repeat(64));
 await page.waitForFunction(()=>!document.getElementById('logs-error').hidden);
 assert.match(await page.textContent('#logs-error'),/absent/);
 await page.selectOption('#logs-source','service:mosquitto:broker');
 await page.waitForFunction(()=>!document.querySelector('optgroup[label="Autres conteneurs"] option[value="container:'+ 'b'.repeat(64)+'"]'));
 await page.waitForFunction(()=>document.getElementById('logs-output').textContent.startsWith('Broker actif'));
 assert.deepEqual(externalCalls.map(c=>c.action),['start','recreate','stop','remove']);
 assert.equal(externalCalls[2].target,projectID);
 assert.deepEqual(errors,[]);console.log('Services web: prepared configuration, broker lifecycle, confirmations, escaped logs, foreign resources and mobile layout passed.');
}finally{await browser.close();await new Promise(r=>server.close(r));}

