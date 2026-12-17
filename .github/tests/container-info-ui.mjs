import {serveBranding} from './branding.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile,mkdir} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const definitions=await Promise.all(['redis','lns'].map(async name=>{const definition=JSON.parse(await readFile(name==='lns'?'internal/deploy/testdata/plugin-lns.json':'internal/deploy/services/redis.json','utf8'));return {id:definition.id,name:definition.name,definition,actions:[]};}));
const ids=Array.from({length:12},(_,i)=>(i+1).toString(16).repeat(64));
let redisID=ids[1],fail=false,delay=0,environmentFail=false,environmentDelay=0;const reads=[],mutations=[],errors=[],environmentReads=[];
const environmentNames=['PATH','PASSWORD','EMPTY','CUSTOM_SETTING'];
const environmentValues=['/usr/local/bin:/usr/bin','first=secret\nsecond-line','','<img src=x onerror=alert(1)>'];

const details=id=>({Id:id,Name:'/container-'+id[0],Image:'sha256:'+id,Created:'2026-10-31T10:00:00Z',RestartCount:2,Config:{Image:'example/service:latest',User:'1000:1000',WorkingDir:'/app',ExposedPorts:{'8080/tcp':{}},Tty:false,Env:environmentNames.map((name,index)=>({name,index,empty:environmentValues[index]===''}))},HostConfig:{NetworkMode:'bridge',Privileged:true,ReadonlyRootfs:false,CapAdd:['NET_ADMIN'],CapDrop:['ALL'],Devices:[{PathOnHost:'/dev/net/tun',PathInContainer:'/dev/net/tun',CgroupPermissions:'rwm'}],RestartPolicy:{Name:'unless-stopped'},Memory:536870912,NanoCpus:1500000000,PortBindings:{'8080/tcp':[{HostIp:'127.0.0.1',HostPort:'8081'}]},SecurityOpt:['no-new-privileges:true'],Tmpfs:{'/tmp':'rw,noexec,size=64m'}},Mounts:[{Type:'bind',Source:'/etc/example/configuration-with-a-very-long-filename.conf',Destination:'/app/service.conf',RW:false,Mode:'ro'},{Type:'volume',Name:'example-data',Source:'/var/lib/docker/volumes/example-data/_data',Destination:'/data',RW:true}],State:{Status:id===redisID?'exited':'running',StartedAt:'2026-10-31T10:01:00Z',Health:{Status:'healthy'},ExitCode:0,OOMKilled:false},NetworkSettings:{Networks:{private:{IPAddress:'172.20.0.2',Gateway:'172.20.0.1',Aliases:['service']}}}});
const external={containers:[{id:ids[9],name:'external',status:'exited',actions:[],revision:ids[9]},{id:ids[10],name:'compose-web',project:'stack',project_id:'project-'+ids[11],status:'running',actions:[],revision:ids[10]},{id:ids[11],name:'compose-db',project:'stack',project_id:'project-'+ids[11],status:'running',actions:[],revision:ids[11]}],projects:[{id:'project-'+ids[11],name:'stack',revision:ids[11],actions:[]}]};
const server=createServer(async(req,res)=>{
  if (await serveBranding(req, res)) return;
 const json=(v,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(v));};
 if(req.method==='POST'&&req.url.endsWith('/environment/reveal')){
  let body='';for await(const part of req)body+=part;
  const {index,name}=JSON.parse(body),id=req.url.split('/')[4],failed=environmentFail,wait=environmentDelay;
  environmentReads.push({id,index,name});await new Promise(resolve=>setTimeout(resolve,wait));
  json(failed?{error:'Variable indisponible ; actualisez la configuration'}:{index,name,value:environmentValues[index]},failed?404:200);return;
 }
 if(req.method==='POST'){mutations.push(req.url);json({});return;}
 if(req.url==='/api/v1/session'){json({authenticated:true,csrf_token:'test'});return;}
 if(req.url==='/api/v1/backups'){json({backups:[]});return;}
 if(req.url==='/api/v1/status'){
  json({version:'test',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Box',docker:{state:'available'},distribution:'Debian 13',architecture:'amd64'},network:{interfaces:[]},tasks:[],installation:{enabled:true,instance_status:'healthy',container_status:'running',health:'healthy',state:{container_id:ids[0],id:'a'.repeat(32),phase:'ready',mode:'auto',desired:'running',recovery:{}}},self_update:{enabled:false},docker_services:external,service_catalog:definitions,services:definitions.map((d,i)=>({id:d.id,name:d.name,status:'running',installed:true,config_ready:true,containers:d.definition.containers.map((c,j)=>({id:c.id,name:c.id,status:i===0?'exited':'running',container_id:i===0?redisID:ids[j+2],image:c.image}))}))});return;
 }
 if(req.url.startsWith('/api/v1/containers/')){
  const id=req.url.split('/')[4];reads.push(id);const wait=delay,failed=fail;
  await new Promise(resolve=>setTimeout(resolve,wait));json(failed?{error:'Conteneur supprimé ou remplacé'}:details(id),failed?404:200);return;
 }
 const path=req.url==='/'?'index.html':req.url.slice(1);
 try{const data=await readFile('internal/web/static/'+path);res.writeHead(200,{'Content-Type':path.endsWith('.js')?'text/javascript':path.endsWith('.css')?'text/css':path.endsWith('.png')?'image/png':'text/html'});res.end(data);}catch{res.writeHead(404);res.end();}
});
await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try{
 await mkdir('/tmp/jeehost-ui',{recursive:true});
 const page=await browser.newPage({viewport:{width:1280,height:1000}});page.on('pageerror',e=>errors.push(e.message));
 await page.goto('http://127.0.0.1:'+server.address().port+'/');
 await page.waitForSelector('#jeedom-info:not([hidden])');
 assert.deepEqual(reads,[],'no inspect in status polling');
 await page.click('#jeedom-info');await page.waitForSelector('#container-info-content .hardware-section');
 assert.deepEqual(reads,[ids[0]]);
 let content=await page.textContent('#container-info-content');
 for(const text of ['/etc/example/configuration-with-a-very-long-filename.conf','/app/service.conf','Lecture seule','Lecture / écriture','example-data','bridge','127.0.0.1:8081','NET_ADMIN','no-new-privileges:true','/dev/net/tun','1000:1000'])assert.ok(content.includes(text),text);
 assert.deepEqual(environmentReads,[],'environment values are not sent with the details');
 const field=page.locator('#container-env-1'),toggle=page.locator('button[aria-controls="container-env-1"]');
 assert.equal(await field.inputValue(),'');assert.equal(await field.getAttribute('placeholder'),'********');
 assert.equal(await page.locator('#container-env-2').count(),0,'empty variable does not need revealing');
 await field.click();await page.waitForFunction(()=>document.getElementById('container-env-1').value==='first=secret\nsecond-line');
 assert.deepEqual(environmentReads,[{id:ids[0],index:1,name:'PASSWORD'}]);
 assert.equal(await page.locator('#container-env-0').inputValue(),'','only the clicked variable is fetched');
 await toggle.click();assert.equal(await field.inputValue(),'','masking erases the value');
 await toggle.click();await page.waitForFunction(()=>document.getElementById('container-env-1').value.length>0);assert.equal(environmentReads.length,2,'revealing again performs a fresh read');
 await page.evaluate(()=>window.lastEnvironmentField=document.getElementById('container-env-1'));
 await page.click('#container-info-refresh');await page.waitForSelector('#container-env-1');
 assert.equal(await page.evaluate(()=>window.lastEnvironmentField.value),'','refresh wipes detached fields too');
 assert.equal(await field.inputValue(),'','refresh remasks all values');
 environmentFail=true;await toggle.click();await page.waitForSelector('#container-info-content .notice.error:not([hidden])');assert.equal(await field.inputValue(),'');
 environmentFail=false;await toggle.click();await page.waitForFunction(()=>document.getElementById('container-env-1').value.length>0);
 await page.locator('#container-env-3').click();await page.waitForFunction(()=>document.getElementById('container-env-3').value.startsWith('<img'));
 assert.equal(await page.locator('#container-info-content img').count(),0,'environment values are text, never HTML');
 await page.evaluate(()=>window.lastEnvironmentField=document.getElementById('container-env-1'));
 await page.click('#container-info-dialog .container-info-advanced summary');assert.match(await page.textContent('#container-info-content'),/512 Mio/);
 await page.screenshot({path:'/tmp/jeehost-ui/container-info-desktop.png'});
 await page.keyboard.press('Escape');await page.waitForFunction(()=>!document.getElementById('container-info-dialog').open);
 assert.equal(await page.textContent('#container-info-content'),'');assert.equal(await page.evaluate(()=>window.lastEnvironmentField.value),'','close wipes revealed values before removing fields');
 await page.goto('http://127.0.0.1:'+server.address().port+'/#services');
 await page.waitForSelector('#service-redis .container-info-button:not([hidden])');
 fail=true;await page.click('#service-redis .container-info-button');await page.waitForSelector('#container-info-error:not([hidden])');
 assert.match(await page.textContent('#container-info-error'),/supprimé/);
 fail=false;await page.click('#container-info-refresh');await page.waitForSelector('#container-info-content .hardware-section');assert.equal(reads.at(-1),redisID);
 assert.match(await page.textContent('#container-info-content'),/exited/);
 await page.click('#container-info-close');
 const lns=page.locator('#service-lns');assert.equal(await lns.locator(':scope > .section-head .container-info-button').count(),0,'no abstract group info');
 await lns.locator('.service-members-toggle').click();
 const memberButtons=lns.locator('.service-members .container-info-button');assert.equal(await memberButtons.count(),definitions[1].definition.containers.length);
 await memberButtons.nth(1).click();await page.waitForSelector('#container-info-content .hardware-section');assert.equal(reads.at(-1),ids[3]);
 await page.click('#container-info-close');
 await page.locator('[data-project] .service-members-toggle').click();
 await page.locator('[data-container="'+ids[10]+'"] .container-info-button').click();await page.waitForSelector('#container-info-content .hardware-section');assert.equal(reads.at(-1),ids[10]);await page.click('#container-info-close');
 redisID='f'.repeat(64);await page.waitForFunction(id=>document.querySelector('#service-redis .container-info-button').dataset.containerInfo===id,redisID);
 await page.setViewportSize({width:360,height:820});await page.locator('#service-redis .container-info-button').click();await page.waitForSelector('#container-info-content .hardware-section');assert.equal(reads.at(-1),redisID);
 assert.equal(await page.evaluate(()=>{const d=document.getElementById('container-info-dialog');return d.scrollWidth<=d.clientWidth&&document.documentElement.scrollWidth<=innerWidth;}),true,'mobile has no horizontal scroll');
 await page.screenshot({path:'/tmp/jeehost-ui/container-info-mobile.png'});
 await page.evaluate(()=>{document.documentElement.dataset.theme='dark';});await page.screenshot({path:'/tmp/jeehost-ui/container-info-dark.png'});
 const count=reads.length,secretCount=environmentReads.length;await page.waitForTimeout(2800);assert.equal(reads.length,count,'open dialog does not inspect on each poll');assert.equal(environmentReads.length,secretCount,'values are not polled');
 environmentDelay=300;await page.locator('button[aria-controls="container-env-1"]').click();
 await page.waitForFunction(()=>document.querySelector('button[aria-controls="container-env-1"]').disabled);
 await page.click('#container-info-refresh');await page.waitForSelector('#container-env-1');await page.waitForTimeout(400);assert.equal(await page.locator('#container-env-1').inputValue(),'','late reveal after refresh ignored');
 environmentDelay=0;await page.locator('#container-env-1').click();await page.waitForFunction(()=>document.getElementById('container-env-1').value.length>0);
 await page.evaluate(()=>{window.lastEnvironmentField=document.getElementById('container-env-1');Object.defineProperty(document,'hidden',{configurable:true,value:true});document.dispatchEvent(new Event('visibilitychange'));});
 assert.equal(await page.evaluate(()=>window.lastEnvironmentField.value),'','hidden page wipes secrets');
 await page.evaluate(()=>{Object.defineProperty(document,'hidden',{configurable:true,value:false});document.dispatchEvent(new Event('visibilitychange'));});
 await page.locator('#service-redis .container-info-button').click();await page.waitForSelector('#container-env-1');
 environmentDelay=300;await page.locator('#container-env-1').click();
 await page.waitForFunction(()=>document.querySelector('button[aria-controls="container-env-1"]').disabled);
 await page.evaluate(()=>{window.lastEnvironmentField=document.getElementById('container-env-1');window.dispatchEvent(new CustomEvent('jeehost-auth',{detail:false}));});
 await page.waitForTimeout(400);assert.equal(await page.evaluate(()=>window.lastEnvironmentField.value),'','late reveal after logout ignored');environmentDelay=0;
 await page.locator('#service-redis .container-info-button').evaluate(button=>{button.hidden=false;button.dataset.containerInfo='f'.repeat(64);});
 await page.locator('#service-redis .container-info-button').click();await page.waitForSelector('#container-info-content .hardware-section');
 await page.click('#container-info-close');delay=300;await page.locator('#service-redis .container-info-button').click();
 await page.waitForFunction(()=>document.getElementById('container-info-dialog').open);
 await page.evaluate(()=>window.dispatchEvent(new CustomEvent('jeehost-auth',{detail:false})));
 await page.waitForTimeout(400);assert.equal(await page.isVisible('#container-info-dialog'),false);assert.equal(await page.textContent('#container-info-content'),'','late response after logout ignored');
 assert.deepEqual(mutations,[],'configuration view is read-only');assert.deepEqual(errors,[]);
 console.log('Container configuration: Jeedom, stopped service, multi-container, Compose, exact ID, errors/retry, mobile, masked environment, isolated reveal, wipe, no polling, logout: OK');
}finally{await browser.close();await new Promise(resolve=>server.close(resolve));}
