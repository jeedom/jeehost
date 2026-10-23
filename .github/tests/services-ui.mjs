import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
let status='not-installed', installed=false, ready=false;
let metrics={cpu_percent:2.5,memory_bytes:12*1024**2}, disk={bytes:3*1024**2,sampled_at:new Date().toISOString()};
let jeedomDisk={bytes:2*1024**3,sampled_at:new Date().toISOString()};
const actions=[], errors=[];
let external={containers:[],projects:[]};
const externalCalls=[];
const server=createServer(async(req,res)=>{
 const json=(value,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
 if(req.url==='/api/v1/session'){json({csrf_token:'test'});return;}
 if(req.url==='/api/v1/tasks'){json([]);return;}
 if(req.url==='/api/v1/backups'){json({backups:[]});return;}
 if(req.url==='/api/v1/status'){
  json({version:'0.7.0',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeedom Luna',docker:{state:'available'},distribution:'Debian 11',architecture:'arm64',checked_at:new Date().toISOString()},network:{interfaces:[]},tasks:[],installation:{disk:jeedomDisk,enabled:true,instance_status:'stopped',container_status:'exited',state:{id:'a'.repeat(32),phase:'ready',mode:'manual',desired:'stopped',recovery:{},pinned_image:'ghcr.io/jeedom/core@sha256:'+'a'.repeat(64)}},self_update:{enabled:false},docker_services:external,services:[{name:'Mosquitto',image:'docker.io/library/eclipse-mosquitto:2.0',status,installed,config_ready:ready,resources:metrics,disk}]});return;
 }
 if(req.url.startsWith('/api/v1/docker-services/')&&req.url.endsWith('/logs')){json({logs:'Container <script>unsafe</script>\n'});return;}
 if(req.method==='POST'&&req.url.startsWith('/api/v1/docker-services/')){
  assert.equal(req.headers['x-jeego-csrf'],'test');
  let data='';for await(const chunk of req)data+=chunk;const body=JSON.parse(data);
  const action=req.url.split('/').at(-1);externalCalls.push({action,...body});
  assert.match(body.revision,/^[a-f0-9]{64}$/);
  if(['remove','recreate','update'].includes(action))assert.equal(body.confirm,true);
  const selected=external.containers.filter(c=>c.id===body.target||c.project_id===body.target);
  for(const c of selected)if(['start','stop','restart'].includes(action))c.status=action==='stop'?'exited':'running';
  if(action==='remove')external.containers=external.containers.filter(c=>!selected.includes(c));
  json({id:'docker-task'},202);return;
 }
 if(req.url==='/api/v1/services/mosquitto/logs'){json({logs:'Broker actif <script>test</script>\n'});return;}
 if(req.method==='POST'&&req.url.startsWith('/api/v1/services/mosquitto/')){
  assert.equal(req.headers['x-jeego-csrf'],'test');
  let data='';for await(const chunk of req)data+=chunk;const body=JSON.parse(data);
  const action=req.url.split('/').at(-1);actions.push(action);
  if(['update','recreate','remove'].includes(action))assert.equal(body.confirm,true);
  installed=true;status=action==='stop'?'exited':action==='remove'?'missing':'running';json({id:'service-task'},202);return;
 }
 const files={'/':'index.html','/app.js':'app.js','/style.css':'style.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
 if(!files[req.url]){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':req.url.endsWith('.js')?'text/javascript':req.url.endsWith('.css')?'text/css':req.url.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+files[req.url]));
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try{
 const page=await browser.newPage({viewport:{width:1280,height:1050}});
 page.on('pageerror',e=>errors.push(e.message));page.on('dialog',dialog=>dialog.accept());
 await page.goto('http://127.0.0.1:'+server.address().port+'/#services');
 await page.waitForFunction(()=>document.getElementById('mosquitto-state').textContent==='Non installé');
 assert.equal(await page.getAttribute('#tab-services','aria-selected'),'true');
 assert.equal(await page.isDisabled('#mosquitto-install'),true,'configuration must be prepared first');
 ready=true;await page.waitForFunction(()=>!document.getElementById('mosquitto-install').disabled);
 await page.click('#mosquitto-install');await page.waitForFunction(()=>document.getElementById('mosquitto-state').textContent==='Actif');
 assert.match(await page.textContent('#mosquitto-cpu'),/2,5\s%/);
 assert.equal(await page.textContent('#mosquitto-memory'),'12 Mio');
 assert.equal(await page.textContent('#mosquitto-disk'),'3 Mio');
 const withMetrics=await page.locator('.service-panel').boundingBox();
 await page.evaluate(()=>document.getElementById('mosquitto-resources').hidden=true);
 const withoutMetrics=await page.locator('.service-panel').boundingBox();
 assert.equal(withMetrics.height,withoutMetrics.height,'metrics fit in existing service space');
 await page.evaluate(()=>document.getElementById('mosquitto-resources').hidden=false);
 await page.click('#tab-accueil');
 assert.equal(await page.textContent('#instance-disk'),'2 Gio','disk available even when Jeedom is stopped');
 jeedomDisk=null;
 await page.waitForFunction(()=>document.getElementById('instance-disk').textContent==='—');
 await page.click('#tab-services');
 await page.click('#mosquitto-logs-refresh');await page.waitForFunction(()=>!document.getElementById('mosquitto-logs').hidden);
 assert.match(await page.textContent('#mosquitto-logs'),/<script>test<\/script>/);
 assert.equal(await page.locator('#mosquitto-logs script').count(),0);
 await page.screenshot({path:'/tmp/jeego-ui/services-desktop.png',fullPage:true});
 for(const width of [320,375,640]){
  await page.setViewportSize({width,height:900});
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'metrics fit width '+width);
 }
 await page.setViewportSize({width:375,height:900});
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'services and navigation fit mobile');
 await page.screenshot({path:'/tmp/jeego-ui/services-mobile.png',fullPage:true});
 await page.click('#mosquitto-stop');await page.waitForFunction(()=>document.getElementById('mosquitto-state').textContent==='Arrêté');
 assert.equal(await page.textContent('#mosquitto-cpu'),'—','stopped service hides old CPU');
 assert.equal(await page.textContent('#mosquitto-memory'),'—','stopped service hides old memory');
 assert.equal(await page.textContent('#mosquitto-disk'),'3 Mio','stopped service keeps persistent disk');
 await page.click('#mosquitto-start');await page.waitForFunction(()=>document.getElementById('mosquitto-state').textContent==='Actif');
 metrics={cpu_percent:0,memory_bytes:0};disk={bytes:0,sampled_at:new Date().toISOString()};
 await page.waitForFunction(()=>document.getElementById('mosquitto-memory').textContent==='0 Mio');
 assert.match(await page.textContent('#mosquitto-cpu'),/^0\s%$/);
 assert.equal(await page.textContent('#mosquitto-disk'),'0 Mio');
 metrics={cpu_percent:null,memory_bytes:null};disk=null;
 await page.waitForFunction(()=>document.getElementById('mosquitto-memory').textContent==='—');
 assert.equal(await page.textContent('#mosquitto-cpu'),'—');
 assert.equal(await page.textContent('#mosquitto-disk'),'—');
 await page.locator('.service-maintenance summary').click();
 for(const action of ['restart','recreate','update']){await page.click('#mosquitto-'+action);await page.waitForFunction(()=>!document.getElementById('mosquitto-restart').disabled);}
 await page.click('#mosquitto-remove');await page.waitForFunction(()=>document.getElementById('mosquitto-state').textContent==='Conteneur absent');
 assert.equal(await page.isVisible('#mosquitto-install'),true);
 status='conflict';await page.waitForFunction(()=>document.getElementById('mosquitto-state').textContent==='À vérifier');
 assert.equal(await page.isDisabled('#mosquitto-start'),true);
 assert.deepEqual(actions,['install','stop','start','restart','recreate','update','remove']);
 const allActions=['start','stop','restart','recreate','update','remove'];
 const container=(id,name,project='',service='',project_id='')=>({id:id.repeat(64),name,image:'redis:7',status:'running',project,service,project_id,revision:'f'.repeat(64),actions:[...allActions],resources:{cpu_percent:3.2,memory_bytes:16*1024**2}});
 const projectID='project-'+'1'.repeat(64);
 external={containers:[container('a','Redis <script>'),container('b','single-web','single','web','project-'+'2'.repeat(64)),container('c','application-web','application','web',projectID),container('d','application-db','application','db',projectID)],projects:[{id:projectID,name:'application',revision:'f'.repeat(64),actions:[...allActions]},{id:'project-'+'2'.repeat(64),name:'single',revision:'f'.repeat(64),actions:[...allActions]}]};
 external.containers[1].status='exited';external.containers[1].actions=['start','stop','restart','remove'];external.containers[1].reason='Fichier Compose absent';
 await page.waitForFunction(()=>document.querySelectorAll('.external-container').length===4);
 assert.equal(await page.locator('.compose-project').count(),1,'only multi-container projects need a group');
 assert.equal(await page.locator('.compose-project .external-container').count(),2);
 assert.equal(await page.locator('#docker-services script').count(),0);
 const solo=page.locator('[data-container="'+'a'.repeat(64)+'"]');
 const single=page.locator('[data-container="'+'b'.repeat(64)+'"]');
 assert.match(await single.textContent(),/Compose · single/);
 await single.locator('summary').click();
 assert.equal(await single.locator('[data-action="recreate"]').isDisabled(),true);
 await single.locator('[data-action="start"]').click();
 await page.waitForFunction(()=>document.querySelector('[data-container="'+'b'.repeat(64)+'"] .pill').textContent==='Actif');
 await solo.locator('[data-logs]').click();await solo.locator('pre').waitFor({state:'visible'});assert.match(await solo.locator('pre').textContent(),/<script>unsafe<\/script>/);
 assert.equal(await solo.locator('pre script').count(),0);
 await solo.locator('summary').click();await solo.locator('[data-action="recreate"]').click();
 await page.waitForFunction(()=>!document.querySelector('[data-container="'+'a'.repeat(64)+'"] [data-action="recreate"]').disabled);
 assert.equal(await solo.locator('details').getAttribute('open'),'','polling retains maintenance state');
 await page.locator('.compose-project>.service-actions [data-action="stop"]').click();
 await page.waitForFunction(()=>[...document.querySelectorAll('.compose-project .external-container .pill')].every(n=>n.textContent==='Arrêté'));
 for(const width of [320,375,640,1280]){
  await page.setViewportSize({width,height:1050});
  assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'external services fit '+width);
 }
 await page.screenshot({path:'/tmp/jeego-ui/docker-services-desktop.png',fullPage:true});
 await page.setViewportSize({width:375,height:950});await page.screenshot({path:'/tmp/jeego-ui/docker-services-mobile.png',fullPage:true});
 await solo.locator('[data-action="remove"]').click();
 await page.waitForFunction(()=>document.querySelectorAll('.external-container').length===3);
 assert.deepEqual(externalCalls.map(c=>c.action),['start','recreate','stop','remove']);
 assert.equal(externalCalls[2].target,projectID);
 assert.deepEqual(errors,[]);console.log('Services web: prepared configuration, broker lifecycle, confirmations, escaped logs, foreign resources and mobile layout passed.');
}finally{await browser.close();await new Promise(r=>server.close(r));}

