import {observeConfirmations} from './confirmations.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium} = createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const redis = JSON.parse(await readFile('internal/deploy/services/redis.json','utf8'));
const mqtt = JSON.parse(await readFile('internal/deploy/testdata/mqtt2-mosquitto.json','utf8'));
const lns = JSON.parse(await readFile('internal/deploy/testdata/plugin-lns.json','utf8'));
const stack = {schema_version:1,id:'stack',name:'Application & Redis',description:'Service à deux conteneurs <script>unsafe</script>',parameters:[{id:'port',label:'Port HTTP',type:'port',default:'8080'},{id:'mode',label:'Mode',type:'string',default:'normal',choices:['normal','debug']}],containers:[{id:'db',image:'docker.io/library/redis:7-alpine'},{id:'app',image:'docker.io/library/nginx:alpine',ports:[{container:80,host:'{{port}}'}],depends_on:['db']}]};
const actions = ['install','start','stop','restart','recreate','update','remove','configure','revert'];
const remote = await Promise.all(['zerotier','cloudflared','vscode','frp-client'].map(async id=>JSON.parse(await readFile(id==='frp-client'?'internal/deploy/testdata/core-frp-client.json':'internal/deploy/services/'+id+'.json','utf8'))));
const catalog = [mqtt,redis,stack,lns,...remote].map(definition=>({id:definition.id,name:definition.name,definition,actions}));
let observingBusy=false;
const states = new Map();const calls = [], logCalls = [], errors = [];
const metrics = {cpu_percent:6,cpu_count:2,memory_bytes:16*1024**2,memory_limit_bytes:256*1024**2,memory_percent:6.25};
function applyPorts(id,ports={}) {
 const status=states.get(id),d=catalog.find(item=>item.id===id).definition;
 status.ports={...status.ports,...ports};
 for(const c of d.containers){
  const bindings=(status.ports[c.id]??c.ports??[]).map(p=>({...p,host:String(p.host).replace(/\{\{([^}]+)\}\}/g,(_,key)=>status.parameters[key]),address:p.address||'127.0.0.1',protocol:p.protocol||'tcp'}));
  status.ports[c.id]=bindings;
  const effective=[...bindings];for(const p of c.local_ports||[])if(!bindings.some(b=>b.host===p.host&&b.container===p.container&&b.protocol==='tcp'&&['127.0.0.1','0.0.0.0'].includes(b.address)))effective.push({...p,address:'127.0.0.1',protocol:'tcp'});
  const member=status.containers.find(item=>item.id===c.id);member.ports=effective;member.network=c.network||'bridge';
 }
}
function install(id,parameters={},ports={}) {
 const d = catalog.find(item=>item.id===id).definition;
 states.set(id,{id,name:d.name,installed:true,config_ready:true,status:'running',parameters:Object.fromEntries((d.parameters||[]).filter(p=>p.type!=='secret').map(p=>[p.id,parameters[p.id]??p.default])),disk:{bytes:42*1024**2,sampled_at:new Date().toISOString()},containers:d.containers.map(c=>({id:c.id,name:'jeego-'+id+'-'+c.id,status:'running',image:c.image,pinned_image:c.image.split(':')[0]+'@sha256:'+'a'.repeat(64),resources:metrics,image_history:[{reference:c.image,pinned_image:'docker.io/library/redis@sha256:'+'b'.repeat(64)}]}))});
 applyPorts(id,ports);
}
const server = createServer(async(req,res)=>{
 const json = (value,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
 if(req.url==='/api/v1/session'){json({authenticated:true,csrf_token:'test'});return;}
 if(req.url==='/api/v1/backups'){json({backups:[]});return;}
 if(req.url==='/api/v1/tasks'){json([]);return;}
 if(req.url==='/api/v1/status'){
  json({version:'0.15.0',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeego',docker:{state:'available'},distribution:'Debian 13',architecture:'arm64',checked_at:new Date().toISOString()},network:{interfaces:[]},tasks:[],installation:{enabled:true,instance_status:'stopped',container_status:'exited',state:{id:'a'.repeat(32),phase:'ready',mode:'manual',desired:'stopped',recovery:{},pinned_image:'ghcr.io/jeedom/core@sha256:'+'a'.repeat(64)}},self_update:{enabled:false},docker_services:{containers:[],projects:[]},log_sources:[...states.values()].flatMap(state=>state.containers.map(c=>({id:"service:"+state.id+":"+c.id,label:state.name+" / "+c.id,group:"Services Jeego"}))),service_catalog:catalog,services:catalog.map(item=>observingBusy?{id:item.id,name:item.name,status:'busy',error:'Une opération est en cours'}:states.get(item.id)||{id:item.id,name:item.name,status:'not-installed',config_ready:true})});return;
 }
 if(req.url.includes('/logs?container=')){logCalls.push(req.url);json({logs:'Journal <script>unsafe</script>\n'});return;}
 if(req.method==='POST'&&req.url.startsWith('/api/v1/services/')){
  assert.equal(req.headers['x-jeego-csrf'],'test');let text='';for await(const chunk of req)text+=chunk;const body=JSON.parse(text);const [, , , ,id,action]=req.url.split('/');calls.push({id,action,body});
  if(['update','recreate','remove','configure','revert'].includes(action))assert.equal(body.confirm,true);
  if(action==='install')install(id,body.parameters,body.ports);
  if(action==='configure'){if(body.parameters){const d=catalog.find(c=>c.id===id).definition;Object.assign(states.get(id).parameters,Object.fromEntries(Object.entries(body.parameters).filter(([key])=>!d.parameters.find(p=>p.id===key&&p.type==='secret'))));}applyPorts(id,body.ports);}
  if(['start','restart'].includes(action)){states.get(id).status='running';for(const c of states.get(id).containers)c.status='running';}
  if(action==='stop'){states.get(id).status='exited';for(const c of states.get(id).containers)c.status='exited';}
  if(action==='remove')states.delete(id);
  if(action==='update'&&body.versions)for(const c of states.get(id).containers)if(body.versions[c.id])c.image=c.image.split(':')[0]+':'+body.versions[c.id];
  json({id:'task-'+calls.length},202);return;
 }
 const files={'/theme.js':'theme.js','/auth.js':'auth.js','/console.js':'console.js','/xterm.js':'xterm.js','/xterm-fit.js':'xterm-fit.js','/xterm.css':'xterm.css','/':'index.html','/app.js':'app.js','/style.css':'style.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
 if(!files[req.url]){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':req.url.endsWith('.js')?'text/javascript':req.url.endsWith('.css')?'text/css':req.url.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+files[req.url]));
});
await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
const browser = await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try {
 const page = await browser.newPage({viewport:{width:1280,height:1000}});const confirmations=await observeConfirmations(page);page.on('pageerror',e=>errors.push(e.message));confirmations.on(dialog=>dialog.accept());
 await page.goto('http://127.0.0.1:'+server.address().port+'/#services');await page.waitForFunction(expected=>document.querySelectorAll('#service-type option').length===expected,catalog.length);
 await page.click('#services-add-open');await page.selectOption('#service-type','redis');
 const portInput=(scope,id,field,index=0)=>scope.locator('.service-port-editor[data-container="'+id+'"] .service-port-row').nth(index).locator('[data-port-field="'+field+'"]');
 assert.equal(await portInput(page.locator('#service-ports'),'redis','host').inputValue(),'6379');assert.equal(await page.isVisible('#service-setup'),false);
 await portInput(page.locator('#service-ports'),'redis','host').fill('6380');await page.waitForTimeout(2200);assert.equal(await portInput(page.locator('#service-ports'),'redis','host').inputValue(),'6380','polling preserves port edits');
 await page.click('#service-install');await page.waitForSelector('[data-service="redis"]',{timeout:10000}).catch(async error=>{console.error('Calls',calls,'Errors',errors,'UI',await page.textContent('#error'));throw error;});assert.deepEqual(calls.at(-1),{id:'redis',action:'install',body:{ports:{redis:[{host:'6380',container:6379,protocol:'tcp',address:'127.0.0.1'}]}}});
 await page.click('#services-add-open');await page.selectOption('#service-type','mosquitto');await page.click('#service-install');await page.waitForSelector('[data-service="mosquitto"]');
 for(const id of ['redis','mosquitto']){assert.equal(await page.locator('[data-service="'+id+'"] > .section-head .service-resources > div').count(),3);assert.equal(await page.locator('[data-service="'+id+'"] > .service-bottom > .service-lifecycle').count(),1);assert.equal(await page.locator('[data-service="'+id+'"] > .service-bottom > .service-maintenance').count(),1);assert.equal(await page.locator('[data-service="'+id+'"] > p.hint:not(.service-image-check)').count(),0,'no service description');}
 assert.equal(await page.locator('.service-reference').count(),0,'image rows have been removed');
 assert.match(await page.getAttribute('#redis-title','title'),/^docker.io\/library\/redis:7-alpine\n.*@sha256:/,'image and pinned digest appear on the container name');
 const before=await page.locator('#redis-resources').textContent(),image=await page.getAttribute('#redis-title','title');
 observingBusy=true;await page.waitForFunction(()=>document.querySelector('#redis-state').title.includes('Dernier relevé'));
 for(const id of ['redis','mosquitto']){assert.equal(await page.textContent('#'+id+'-state'),'Actif');assert.equal(await page.isDisabled('#'+id+'-stop'),true);assert.equal(await page.isVisible('#service-error-'+id),false);}
 assert.equal(await page.textContent('#redis-resources'),before);assert.equal(await page.getAttribute('#redis-title','title'),image);
 observingBusy=false;await page.waitForFunction(()=>!document.querySelector('#redis-stop').disabled);
 states.get('redis').status='unavailable';states.get('redis').error='Docker inaccessible';await page.waitForFunction(()=>!document.querySelector('#service-error-redis').hidden);
 states.get('redis').status='running';delete states.get('redis').error;await page.waitForFunction(()=>document.querySelector('#service-error-redis').hidden);
 states.get('mosquitto').status='unavailable';states.get('mosquitto').installed=false;states.get('mosquitto').error='Moteur Docker inaccessible';await page.waitForFunction(()=>!document.querySelector('#service-error-mosquitto')?.hidden);
 assert.equal(await page.isVisible('#service-mosquitto'),true,'real observation errors remain visible even if presence cannot be read');
 states.get('mosquitto').status='running';states.get('mosquitto').installed=true;delete states.get('mosquitto').error;await page.waitForFunction(()=>document.querySelector('#service-error-mosquitto').hidden);
 const card = page.locator('[data-service="redis"]');await card.locator('summary').click();await portInput(card,'redis','host').fill('6381');await portInput(card,'redis','container').fill('6378');
 await card.getByText('Ajouter un port',{exact:true}).click();await portInput(card,'redis','host',1).fill('6382');await portInput(card,'redis','container',1).fill('6379');await portInput(card,'redis','protocol',1).selectOption('udp');await portInput(card,'redis','address',1).selectOption('0.0.0.0');
 await page.waitForTimeout(2200);assert.equal(await portInput(card,'redis','host',1).inputValue(),'6382');await card.getByText('Appliquer la configuration',{exact:true}).click();
 await page.waitForFunction(()=>document.querySelector('[data-service="redis"] .catalog-member .service-ports').textContent.includes('6381'));
 assert.deepEqual(calls.at(-1).body,{confirm:true,ports:{redis:[{host:'6381',container:6378,protocol:'tcp',address:'127.0.0.1'},{host:'6382',container:6379,protocol:'udp',address:'0.0.0.0'}]}});
 await page.fill('#version-redis-redis','7.4');await card.getByText('Mettre à jour l’image',{exact:true}).click();await page.waitForFunction(()=>document.getElementById('redis-title').title.includes('7.4'));
 assert.deepEqual(calls.at(-1).body,{confirm:true,versions:{redis:'7.4'}});
 await Promise.all([page.waitForResponse(response=>response.url().endsWith('/redis/revert')&&response.status()===202),card.getByText('Revenir à cette image',{exact:true}).click()]);assert.equal(calls.at(-1).action,'revert');assert.equal(calls.at(-1).body.container,'redis');
 await card.getByText('Lire les journaux',{exact:true}).click();await page.waitForFunction(()=>document.querySelector('#logs-output').textContent.includes('unsafe'));
 assert.match(logCalls.at(-1),/services\/redis\/logs\?container=redis&paged=1$/);assert.equal(await page.locator('#logs-output script').count(),0);
 await page.click('#tab-services');await page.click('#services-add-open');await page.selectOption('#service-type','stack');
 assert.equal(await page.isVisible('#service-version'),false);assert.equal(await page.locator('#service-versions input').count(),2);
 await portInput(page.locator('#service-ports'),'app','host').fill('8090');await page.selectOption('#install-mode','debug');await page.fill('#install-version-app','stable');await page.click('#service-install');
 await page.waitForSelector('[data-service="stack"]');assert.deepEqual(calls.at(-1).body,{parameters:{mode:'debug'},ports:{db:[],app:[{host:'8090',container:80,protocol:'tcp',address:'127.0.0.1'}]},versions:{app:'stable'}});
 const multi = page.locator('[data-service="stack"]');assert.equal(await multi.locator('.catalog-member').count(),2);assert.equal(await multi.locator('script').count(),0);
 const toggle = multi.locator(':scope > .service-bottom .service-members-toggle');
 assert.equal(await toggle.textContent(),'Conteneurs (2)');assert.equal(await toggle.getAttribute('aria-expanded'),'false');
 assert.equal(await multi.locator('.service-members').isVisible(),false,'multi-container services start collapsed');
 assert.equal(await multi.locator(':scope > .section-head progress').first().evaluate(n=>n.value),12,'stack CPU adds the normalized usage of both members');
 const foldedCalls=calls.length;await toggle.press('Enter');assert.equal(calls.length,foldedCalls,'expanding does not send an action');
 await page.waitForTimeout(2200);assert.equal(await toggle.getAttribute('aria-expanded'),'true','polling preserves expanded containers');
 assert.equal(await multi.locator('.service-members').isVisible(),true);
 assert.match(await multi.locator('[data-member="app"] h3').getAttribute('title'),/^docker.io\/library\/nginx:alpine/);
 for(const member of ['db','app'])assert.equal(await multi.locator('[data-member="'+member+'"] progress').first().evaluate(n=>n.value),6,'member CPU is not divided by its core count again');
 await multi.locator('[data-member="app"]').getByText('Lire les journaux',{exact:true}).click();await page.waitForFunction(()=>document.querySelector('#logs-source').value==='service:stack:app');await page.waitForTimeout(200);assert.match(logCalls.at(-1),/services\/stack\/logs\?container=app&paged=1$/);
 await page.click('#tab-services');await multi.locator(':scope > .service-bottom > .service-maintenance > summary').click();await portInput(multi,'app','host').fill('8091');await page.waitForTimeout(2200);assert.equal(await portInput(multi,'app','host').inputValue(),'8091');
 for(const width of [1280,375]){await page.setViewportSize({width,height:1000});await page.screenshot({path:'/tmp/jeego-ui/catalog-services-'+width+'.png',fullPage:true});assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'layout at '+width);}
 await multi.getByText('Retirer le service',{exact:true}).click();await page.waitForFunction(()=>!document.querySelector('[data-service="stack"]'));
 // The same editor migrates an existing host-network broker explicitly.
 states.get('mosquitto').containers[0].network='host';delete states.get('mosquitto').ports;
 await page.reload();await page.waitForSelector('#service-mosquitto');const broker=page.locator('#service-mosquitto');await broker.locator('summary').click();
 assert.equal(await broker.locator('.service-ports').textContent(),'Réseau hôte');assert.equal(await broker.getByText('Appliquer les ports fera passer ce conteneur du réseau hôte au réseau privé.').isVisible(),true);
 await portInput(broker,'broker','host').fill('1884');await broker.getByText('Appliquer la configuration',{exact:true}).click();await page.waitForFunction(()=>document.querySelector('#service-mosquitto .service-ports').textContent.includes('1884'));
 assert.equal(calls.at(-1).body.ports.broker[0].host,'1884');assert.match(await broker.locator('.service-ports').textContent(),/127.0.0.1:1883/,'local MQTT2 access preserved');
 const redisCard=page.locator('#service-redis');await redisCard.locator('summary').click();for(let i=0;i<2;i++)await redisCard.locator('.service-port-remove').first().click();
 await redisCard.getByText('Appliquer la configuration',{exact:true}).click();await page.waitForFunction(()=>document.querySelector('#service-redis .service-ports').hidden);assert.deepEqual(calls.at(-1).body.ports,{redis:[]});
 // The real seven-container LNS manifest stays compact until explicitly expanded.
 const openMaintenance=page.locator('#catalog-services > .service-card > .service-bottom > .service-maintenance[open] > summary');
 while(await openMaintenance.count())await openMaintenance.first().click();
 await page.click('#services-add-open');await page.selectOption('#service-type','lns');await page.click('#service-install');await page.waitForSelector('#service-lns');
 const lnsCard=page.locator('#service-lns'),lnsToggle=lnsCard.locator(':scope > .service-bottom .service-members-toggle');
 assert.equal(await lnsToggle.textContent(),'Conteneurs (7)');assert.equal(await lnsToggle.getAttribute('aria-expanded'),'false');
 assert.equal(await lnsCard.locator('.catalog-member').count(),7);assert.equal(await lnsCard.locator('.service-members').isVisible(),false);
 await page.setViewportSize({width:1280,height:1000});assert.ok((await lnsCard.boundingBox()).height<220,'a folded seven-container service remains compact');
 await lnsCard.screenshot({path:'/tmp/jeego-ui/lns-collapsed-desktop.png'});
 await lnsCard.locator(':scope > .service-bottom #lns-stop').click();await page.waitForFunction(()=>document.getElementById('lns-state').textContent==='Arrêté');
 assert.deepEqual(await lnsCard.locator(':scope > .service-bottom > .service-lifecycle > :visible').allTextContents(),['Démarrer','Conteneurs (7)'],'stopped groups keep lifecycle controls before disclosure');
 assert.equal(await lnsToggle.getAttribute('aria-expanded'),'false','global controls work without expanding');
 await page.click('#lns-start');await page.waitForFunction(()=>document.getElementById('lns-state').textContent==='Actif');
 assert.equal(await lnsToggle.isEnabled(),true,'container disclosure remains available after a Docker action');
 await lnsToggle.click();await page.waitForTimeout(2200);assert.equal(await lnsToggle.getAttribute('aria-expanded'),'true');
 assert.equal(await lnsCard.locator('[data-member="chirpstack"] h3').getAttribute('title'),states.get('lns').containers.find(c=>c.id==='chirpstack').image+'\n'+states.get('lns').containers.find(c=>c.id==='chirpstack').pinned_image);
 for(const width of [1280,375,320]){await page.setViewportSize({width,height:1000});assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'seven-container layout at '+width);if(width!==320)await lnsCard.screenshot({path:'/tmp/jeego-ui/lns-expanded-'+width+'.png'});}
 await lnsToggle.press('Space');assert.equal(await lnsToggle.getAttribute('aria-expanded'),'false');

 // A web interface is directly accessible even while LNS members are folded.
 const lnsLink=page.locator('#lns-web-chirpstack');assert.equal(await lnsLink.isVisible(),true);
 assert.equal(await lnsLink.getAttribute('href'),'http://127.0.0.1:8080/');
 assert.equal(await lnsLink.getAttribute('target'),'_blank');assert.match(await lnsLink.getAttribute('rel'),/noopener/);
 assert.equal(await lnsLink.textContent(),'','web access uses an icon without visible text');
 assert.match(await lnsLink.evaluate(n=>getComputedStyle(n,'::before').maskImage),/data:image\/svg\+xml/,'web access renders its decorative MDI icon');
 assert.match(await lnsLink.getAttribute('aria-label'),/LNS.*nouvel onglet/);
 assert.equal(await lnsLink.evaluate(n=>n.closest('.service-state').querySelector('.pill').id),'lns-state','link stays beside the group status while members are folded');
 assert.deepEqual(await lnsLink.evaluate(n=>{const s=getComputedStyle(n);return [s.backgroundColor,s.borderTopWidth,s.borderBottomWidth,s.cursor];}),['rgba(0, 0, 0, 0)','0px','0px','pointer']);
 assert.equal(await page.locator('#jeedom-link').getAttribute('target'),'_blank');
 assert.match(await page.locator('#jeedom-link').getAttribute('rel'),/noopener/);
 await page.setViewportSize({width:1280,height:1000});
 await page.click('#services-add-open');await page.selectOption('#service-type','zerotier');
 assert.match(await page.textContent('#service-setup-text'),/ZeroTier Central/);
 await page.fill('#install-network-id','wrong');await page.click('#service-install');assert.notEqual(calls.at(-1)?.id,'zerotier');
 await page.fill('#install-network-id','0123456789abcdef');await page.click('#service-install');await page.waitForSelector('#service-zerotier');
 assert.deepEqual(calls.at(-1).body,{parameters:{'network-id':'0123456789abcdef'}});
 assert.equal(await page.locator('#zerotier-web-zerotier').isVisible(),false);
 await page.click('#services-add-open');await page.selectOption('#service-type','cloudflared');
 assert.equal(await page.getAttribute('#install-token','type'),'password');assert.equal(await page.getAttribute('#install-token','required'),'');
 await page.fill('#install-token','private-cloudflare-token');await page.click('#service-install');await page.waitForSelector('#service-cloudflared');
 assert.equal(await page.inputValue('#install-token'),'','secret cleared after install');
 const tunnel=page.locator('#service-cloudflared');await tunnel.locator('summary').click();
 assert.equal(await page.inputValue('#config-cloudflared-token'),'');
 await Promise.all([page.waitForResponse(r=>r.url().endsWith('/cloudflared/configure')&&r.status()===202),tunnel.getByText('Appliquer la configuration',{exact:true}).click()]);await page.waitForFunction(()=>!document.querySelector('#cloudflared-stop').disabled);assert.deepEqual(calls.at(-1).body,{confirm:true},'blank secret preserves private value');
 await page.fill('#config-cloudflared-token','replacement-token');await page.waitForTimeout(2200);assert.equal(await page.inputValue('#config-cloudflared-token'),'replacement-token');
 await Promise.all([page.waitForResponse(r=>r.url().endsWith('/cloudflared/configure')&&r.status()===202),tunnel.getByText('Appliquer la configuration',{exact:true}).click()]);await page.waitForFunction(()=>document.querySelector('#config-cloudflared-token').value==='');assert.equal(calls.at(-1).body.parameters.token,'replacement-token');
 assert.equal(await page.inputValue('#config-cloudflared-token'),'','secret cleared after configuration');
 await page.click('#services-add-open');await page.selectOption('#service-type','vscode');
 assert.match(await page.textContent('#service-setup-text'),/lecture et écriture dans \/host/);
 await page.fill('#install-password','private-editor-password');await page.click('#service-install');await page.waitForSelector('#service-vscode');
 const editor=page.locator('#service-vscode'),editorLink=page.locator('#vscode-web-code-server');
 assert.equal(await editorLink.getAttribute('href'),'http://127.0.0.1:8443/');
 await page.context().route('http://127.0.0.1:8443/**',route=>route.fulfill({contentType:'text/html',body:'<p>Editor fixture</p>'}));
 const originURL=page.url(),popupPromise=page.waitForEvent('popup');await editorLink.click();const popup=await popupPromise;await popup.waitForLoadState();
 assert.equal(popup.url(),'http://127.0.0.1:8443/');assert.equal(page.url(),originURL,'interface opens in a separate tab');await popup.close();
 await editor.locator('summary').click();await portInput(editor,'code-server','host').fill('8444');await editor.getByText('Appliquer la configuration',{exact:true}).click();
 await page.waitForFunction(()=>document.querySelector('#vscode-web-code-server').href==='http://127.0.0.1:8444/');
 assert.equal(calls.at(-1).body.parameters,undefined,'port edits never resend a saved password');
 await page.click('#vscode-stop');await page.waitForFunction(()=>document.querySelector('#vscode-web-code-server').hidden);
 await page.click('#vscode-start');await page.waitForFunction(()=>!document.querySelector('#vscode-web-code-server').hidden);
 // Non-web and removed publications must never produce a guessed link.
 const binding=states.get('vscode').containers[0].ports;states.get('vscode').containers[0].ports=[];
 await page.waitForFunction(()=>document.querySelector('#vscode-web-code-server').hidden);
 states.get('vscode').containers[0].ports=binding;await page.waitForFunction(()=>!document.querySelector('#vscode-web-code-server').hidden);
 await page.click('#services-add-open');await page.selectOption('#service-type','frp-client');
 assert.equal(await page.locator('#install-password').getAttribute('type'),'password');
 assert.equal(await page.inputValue('#install-relay'),'jeeprdfrp-01.eu.jeedom.link');
 assert.equal(await page.inputValue('#install-local-ip'),'127.0.0.1');
 assert.equal(await page.inputValue('#install-local-port'),'80');
 assert.equal(await page.locator('#install-ca-file').count(),0,'embedded certificate needs no CA path prompt');
 assert.equal(await page.locator('#service-ports .service-port-editor').count(),0,'FRP has no published ports');
 await page.fill('#install-username','dns-user');await page.fill('#install-password','private-dns-password');
 await page.fill('#install-relay','jeeprdfrp-01.eu.jeedom.link,jeeprdfrp-02.eu.jeedom.link');
 assert.equal(await page.locator('#install-relay').evaluate(el=>el.checkValidity()),true,'relay list accepted by the form');
 await page.click('#service-install');await page.waitForSelector('#service-frp-client');
 assert.equal(calls.at(-1).body.parameters.password,'private-dns-password');
 assert.equal(calls.at(-1).body.parameters.relay,'jeeprdfrp-01.eu.jeedom.link,jeeprdfrp-02.eu.jeedom.link');
 assert.equal(await page.inputValue('#install-password'),'','DNS password cleared after install');
 const frp=page.locator('#service-frp-client');await frp.locator('summary').click();
 assert.equal(await page.locator('#config-frp-client-ca-file').count(),0,'CA path stays absent from configuration');
 assert.equal(await page.inputValue('#config-frp-client-password'),'','saved DNS secret stays private');
 await Promise.all([page.waitForResponse(r=>r.url().endsWith('/frp-client/configure')&&r.status()===202),frp.getByText('Appliquer la configuration',{exact:true}).click()]);
 assert.equal(calls.at(-1).body.parameters?.password,undefined,'blank DNS secret is omitted during configuration');
 const expectedActions = new Map([
  ['mosquitto',['Arrêter','Redémarrer','Lire les journaux']],
  ['redis',['Arrêter','Redémarrer','Lire les journaux']],
  ['lns',['Arrêter','Redémarrer','Conteneurs (7)']],
  ['zerotier',['Arrêter','Redémarrer','Lire les journaux']],
  ['cloudflared',['Arrêter','Redémarrer','Lire les journaux']],
  ['vscode',['Arrêter','Redémarrer','Lire les journaux']],
  ['frp-client',['Arrêter','Redémarrer','Lire les journaux']],
 ]);
 for(const width of [1280,375,320]){
  await page.setViewportSize({width,height:1000});assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'remote service layout at '+width);
  for(const [id,expected] of expectedActions)assert.deepEqual(await page.locator('#service-'+id+' > .service-bottom > .service-lifecycle > :visible').allTextContents(),expected,id+' action order at '+width);
  for(const id of ['lns','vscode']){
   const header=page.locator('#service-'+id+' > .section-head .service-state');
   assert.equal(await header.locator('.service-web-link:visible').count(),1);
   const pillBox=await header.locator('.pill').boundingBox(),linkBox=await header.locator('.service-web-link:visible').boundingBox();
   assert.ok(Math.abs(pillBox.y+pillBox.height/2-linkBox.y-linkBox.height/2)<1,'state and link stay on one line at '+width);
  }
 }
 await page.setViewportSize({width:1280,height:1000});
 for(const sequence of [['lns-web-chirpstack','lns-stop','lns-restart'],['vscode-web-code-server','vscode-stop','vscode-restart','vscode-logs-code-server']]){
  await page.locator('#'+sequence[0]).focus();
  for(const id of sequence.slice(1)){await page.keyboard.press('Tab');assert.equal(await page.locator('#'+id).evaluate(node=>node===document.activeElement),true,'keyboard follows action order: '+id);}
 }
 await page.keyboard.press('Tab');await page.waitForTimeout(2200);
 for(const [id,expected] of expectedActions)assert.deepEqual(await page.locator('#service-'+id+' > .service-bottom > .service-lifecycle > :visible').allTextContents(),expected,'polling preserves '+id+' action order');
 await page.setViewportSize({width:320,height:1000});
 await page.locator('#service-vscode').screenshot({path:'/tmp/jeego-ui/vscode-mobile.png'});
 await page.setViewportSize({width:1280,height:1000});await page.locator('#service-cloudflared').screenshot({path:'/tmp/jeego-ui/cloudflared-desktop.png'});
 assert.equal(errors.length,0,errors.join('\n'));console.log('Service catalog UI: generated forms, ports, multi-container versions/logs, shared action order, keyboard, input preservation, confirmations and mobile passed.');
} finally {await browser.close();server.close();}
