import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium} = createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const redis = JSON.parse(await readFile('internal/deploy/services/redis.json','utf8'));
const mqtt = JSON.parse(await readFile('internal/deploy/services/mosquitto.json','utf8'));
const stack = {schema_version:1,id:'stack',name:'Application & Redis',description:'Service à deux conteneurs <script>unsafe</script>',parameters:[{id:'port',label:'Port HTTP',type:'port',default:'8080'},{id:'mode',label:'Mode',type:'string',default:'normal',choices:['normal','debug']}],containers:[{id:'db',image:'docker.io/library/redis:7-alpine'},{id:'app',image:'docker.io/library/nginx:alpine',ports:[{container:80,host:'{{port}}'}],depends_on:['db']}]};
const actions = ['install','start','stop','restart','recreate','update','remove','configure','revert'];
const catalog = [mqtt,redis,stack].map(definition=>({id:definition.id,name:definition.name,definition,actions}));
let observingBusy=false;
const states = new Map();const calls = [], logCalls = [], errors = [];
const metrics = {cpu_percent:6,cpu_count:2,memory_bytes:16*1024**2,memory_limit_bytes:256*1024**2,memory_percent:6.25};
function install(id,parameters={}) {
 const d = catalog.find(item=>item.id===id).definition;
 states.set(id,{id,name:d.name,installed:true,config_ready:true,status:'running',parameters:Object.fromEntries((d.parameters||[]).map(p=>[p.id,parameters[p.id]??p.default])),disk:{bytes:42*1024**2,sampled_at:new Date().toISOString()},containers:d.containers.map(c=>({id:c.id,name:'jeego-'+id+'-'+c.id,status:'running',image:c.image,pinned_image:c.image.split(':')[0]+'@sha256:'+'a'.repeat(64),resources:metrics,image_history:[{reference:c.image,pinned_image:'docker.io/library/redis@sha256:'+'b'.repeat(64)}]}))});
}
const server = createServer(async(req,res)=>{
 const json = (value,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
 if(req.url==='/api/v1/session'){json({csrf_token:'test'});return;}
 if(req.url==='/api/v1/backups'){json({backups:[]});return;}
 if(req.url==='/api/v1/tasks'){json([]);return;}
 if(req.url==='/api/v1/status'){
  json({version:'0.15.0',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeego',docker:{state:'available'},distribution:'Debian 13',architecture:'arm64',checked_at:new Date().toISOString()},network:{interfaces:[]},tasks:[],installation:{enabled:true,instance_status:'stopped',container_status:'exited',state:{id:'a'.repeat(32),phase:'ready',mode:'manual',desired:'stopped',recovery:{},pinned_image:'ghcr.io/jeedom/core@sha256:'+'a'.repeat(64)}},self_update:{enabled:false},docker_services:{containers:[],projects:[]},service_catalog:catalog,services:catalog.map(item=>observingBusy?{id:item.id,name:item.name,status:'busy',error:'Une opération est en cours'}:states.get(item.id)||{id:item.id,name:item.name,status:'not-installed',config_ready:true})});return;
 }
 if(req.url.includes('/logs?container=')){logCalls.push(req.url);json({logs:'Journal <script>unsafe</script>\n'});return;}
 if(req.method==='POST'&&req.url.startsWith('/api/v1/services/')){
  assert.equal(req.headers['x-jeego-csrf'],'test');let text='';for await(const chunk of req)text+=chunk;const body=JSON.parse(text);const [, , , ,id,action]=req.url.split('/');calls.push({id,action,body});
  if(['update','recreate','remove','configure','revert'].includes(action))assert.equal(body.confirm,true);
  if(action==='install')install(id,body.parameters);
  if(action==='configure')states.get(id).parameters=body.parameters;
  if(['start','restart'].includes(action)){states.get(id).status='running';for(const c of states.get(id).containers)c.status='running';}
  if(action==='stop'){states.get(id).status='exited';for(const c of states.get(id).containers)c.status='exited';}
  if(action==='remove')states.delete(id);
  if(action==='update'&&body.versions)for(const c of states.get(id).containers)if(body.versions[c.id])c.image=c.image.split(':')[0]+':'+body.versions[c.id];
  json({id:'task-'+calls.length},202);return;
 }
 const files={'/':'index.html','/app.js':'app.js','/style.css':'style.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
 if(!files[req.url]){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':req.url.endsWith('.js')?'text/javascript':req.url.endsWith('.css')?'text/css':req.url.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+files[req.url]));
});
await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
const browser = await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try {
 const page = await browser.newPage({viewport:{width:1280,height:1000}});page.on('pageerror',e=>errors.push(e.message));page.on('dialog',dialog=>dialog.accept());
 await page.goto('http://127.0.0.1:'+server.address().port+'/#services');await page.waitForFunction(()=>document.querySelectorAll('#service-type option').length===3);
 await page.click('#services-add-open');await page.selectOption('#service-type','redis');
 assert.equal(await page.inputValue('#install-port'),'6379');assert.equal(await page.isVisible('#service-setup'),false);
 await page.fill('#install-port','6380');await page.waitForTimeout(2200);assert.equal(await page.inputValue('#install-port'),'6380','polling preserves parameter edits');
 await page.click('#service-install');await page.waitForSelector('[data-service="redis"]',{timeout:10000}).catch(async error=>{console.error('Calls',calls,'Errors',errors,'UI',await page.textContent('#error'));throw error;});assert.deepEqual(calls.at(-1),{id:'redis',action:'install',body:{parameters:{port:'6380'}}});
 await page.click('#services-add-open');await page.selectOption('#service-type','mosquitto');await page.click('#service-install');await page.waitForSelector('[data-service="mosquitto"]');
 for(const id of ['redis','mosquitto']){assert.equal(await page.locator('[data-service="'+id+'"] > .section-head .service-resources > div').count(),3);assert.equal(await page.locator('[data-service="'+id+'"] > .service-bottom > .service-lifecycle').count(),1);assert.equal(await page.locator('[data-service="'+id+'"] > .service-bottom > .service-maintenance').count(),1);assert.equal(await page.locator('[data-service="'+id+'"] > p.hint').count(),0,'no service description');}
 const before=await page.locator('#redis-resources').textContent(),image=await page.textContent('#redis-reference');
 observingBusy=true;await page.waitForFunction(()=>document.querySelector('#redis-state').title.includes('Dernier relevé'));
 for(const id of ['redis','mosquitto']){assert.equal(await page.textContent('#'+id+'-state'),'Actif');assert.equal(await page.isDisabled('#'+id+'-stop'),true);assert.equal(await page.isVisible('#service-error-'+id),false);}
 assert.equal(await page.textContent('#redis-resources'),before);assert.equal(await page.textContent('#redis-reference'),image);
 observingBusy=false;await page.waitForFunction(()=>!document.querySelector('#redis-stop').disabled);
 states.get('redis').status='unavailable';states.get('redis').error='Docker inaccessible';await page.waitForFunction(()=>!document.querySelector('#service-error-redis').hidden);
 states.get('redis').status='running';delete states.get('redis').error;await page.waitForFunction(()=>document.querySelector('#service-error-redis').hidden);
 states.get('mosquitto').status='unavailable';states.get('mosquitto').installed=false;states.get('mosquitto').error='Moteur Docker inaccessible';await page.waitForFunction(()=>!document.querySelector('#service-error-mosquitto')?.hidden);
 assert.equal(await page.isVisible('#service-mosquitto'),true,'real observation errors remain visible even if presence cannot be read');
 states.get('mosquitto').status='running';states.get('mosquitto').installed=true;delete states.get('mosquitto').error;await page.waitForFunction(()=>document.querySelector('#service-error-mosquitto').hidden);
 const card = page.locator('[data-service="redis"]');await card.locator('summary').click();await page.fill('#config-redis-port','6381');await card.getByText('Appliquer la configuration',{exact:true}).click();
 await page.waitForFunction(()=>document.querySelector('[data-service="redis"] .catalog-member .service-ports').textContent.includes('6381'));
 assert.deepEqual(calls.at(-1).body,{confirm:true,parameters:{port:'6381'}});
 await page.fill('#version-redis-redis','7.4');await card.getByText('Mettre à jour l’image',{exact:true}).click();await page.waitForFunction(()=>document.querySelector('[data-service="redis"] .image-reference').textContent.includes('7.4'));
 assert.deepEqual(calls.at(-1).body,{confirm:true,versions:{redis:'7.4'}});
 await Promise.all([page.waitForResponse(response=>response.url().endsWith('/redis/revert')&&response.status()===202),card.getByText('Revenir à cette image',{exact:true}).click()]);assert.equal(calls.at(-1).action,'revert');assert.equal(calls.at(-1).body.container,'redis');
 await card.getByText('Lire les journaux',{exact:true}).click();await page.waitForFunction(()=>document.querySelector('#logs-output').textContent.includes('unsafe'));
 assert.match(logCalls.at(-1),/services\/redis\/logs\?container=redis$/);assert.equal(await page.locator('#logs-output script').count(),0);
 await page.click('#tab-services');await page.click('#services-add-open');await page.selectOption('#service-type','stack');
 assert.equal(await page.isVisible('#service-version'),false);assert.equal(await page.locator('#service-versions input').count(),2);
 await page.fill('#install-port','8090');await page.selectOption('#install-mode','debug');await page.fill('#install-version-app','stable');await page.click('#service-install');
 await page.waitForSelector('[data-service="stack"]');assert.deepEqual(calls.at(-1).body,{parameters:{port:'8090',mode:'debug'},versions:{app:'stable'}});
 const multi = page.locator('[data-service="stack"]');assert.equal(await multi.locator('.catalog-member').count(),2);assert.equal(await multi.locator('script').count(),0);
 await multi.locator('[data-member="app"]').getByText('Lire les journaux',{exact:true}).click();await page.waitForFunction(()=>document.querySelector('#logs-source').value==='service:stack:app');await page.waitForTimeout(200);assert.match(logCalls.at(-1),/services\/stack\/logs\?container=app$/);
 await page.click('#tab-services');await multi.locator(':scope > .service-bottom > .service-maintenance > summary').click();await page.fill('#config-stack-port','8091');await page.waitForTimeout(2200);assert.equal(await page.inputValue('#config-stack-port'),'8091');
 for(const width of [1280,375]){await page.setViewportSize({width,height:1000});await page.screenshot({path:'/tmp/jeego-ui/catalog-services-'+width+'.png',fullPage:true});assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'layout at '+width);}
 await multi.getByText('Retirer le service',{exact:true}).click();await page.waitForFunction(()=>!document.querySelector('[data-service="stack"]'));
 assert.equal(errors.length,0,errors.join('\n'));console.log('Service catalog UI: generated forms, ports, multi-container versions/logs, input preservation, confirmations and mobile passed.');
} finally {await browser.close();server.close();}
