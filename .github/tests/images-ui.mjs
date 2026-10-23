import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const digest='sha256:'+'a'.repeat(64),nextDigest='sha256:'+'b'.repeat(64);
let core='ghcr.io/jeedom/core:4.6.2',broker='docker.io/library/eclipse-mosquitto:2.0',installed=false,cleaned=false,storageError=false,sharedOnly=false,tasks=[];
const calls=[],errors=[];
const server=createServer(async(req,res)=>{
 const json=(v,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(v));};
 if(req.url==='/api/v1/session'){json({csrf_token:'test'});return;}
 if(req.url==='/api/v1/tasks'){json(tasks);return;}
 if(req.url==='/api/v1/backups'){json({backups:[]});return;}
 if(req.url.startsWith('/api/v1/host/time')){json({current_time:new Date().toISOString(),timezone:'Europe/Paris',servers:[]});return;}
 if(req.url==='/api/v1/status'){
  json({version:'0.9.0',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeedom Luna',docker:{state:'available'},distribution:'Debian 11',architecture:'arm64',checked_at:new Date().toISOString()},network:{interfaces:[]},tasks,installation:{enabled:true,instance_status:'healthy',container_status:'running',state:{id:'a'.repeat(32),phase:'ready',mode:'auto',desired:'running',recovery:{},settings:{image:core},pinned_image:'ghcr.io/jeedom/core@'+digest}},self_update:{enabled:false},services:[{name:'Mosquitto',image:broker,status:installed?'running':'not-installed',installed,config_ready:true}]});return;
 }
 if(req.url==='/api/v1/storage'){
  if(storageError){json({error:'Docker inaccessible'},409);return;}
  json({images_bytes:cleaned?2**30:2*2**30,volumes_bytes:3*2**30,volumes_complete:true,reclaimable_bytes:cleaned||sharedOnly?0:2**30,revision:'c'.repeat(64),candidates:cleaned?[]:[{id:nextDigest,references:['ghcr.io/jeedom/core@'+nextDigest],size_bytes:2**30}]});return;
 }
 if(req.method==='POST'){
  assert.equal(req.headers['x-jeego-csrf'],'test');let raw='';for await(const chunk of req)raw+=chunk;const body=JSON.parse(raw);calls.push([req.url,body]);
  if(req.url==='/api/v1/image/update'){assert.equal(body.confirm,true);core='ghcr.io/jeedom/core:'+body.version;}
  else if(req.url==='/api/v1/services/mosquitto/install'){installed=true;broker='docker.io/library/eclipse-mosquitto:'+body.version;}
  else if(req.url==='/api/v1/services/mosquitto/update'){assert.equal(body.confirm,true);broker='docker.io/library/eclipse-mosquitto@'+body.version;}
  else if(req.url==='/api/v1/storage/clean-images'){
   assert.deepEqual(body,{confirm:true,revision:'c'.repeat(64)});cleaned=true;tasks=[{id:'cleaned',kind:'images-clean',status:'succeeded',step:'Nettoyage terminé',logs:[],started_at:new Date().toISOString()}];
  }else{json({error:'unexpected endpoint'},400);return;}
  json({id:'task'},202);return;
 }
 const files={'/':'index.html','/app.js':'app.js','/style.css':'style.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
 if(!files[req.url]){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':req.url.endsWith('.js')?'text/javascript':req.url.endsWith('.css')?'text/css':req.url.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+files[req.url]));
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try{
 const page=await browser.newPage({viewport:{width:1280,height:1000}});page.on('pageerror',e=>errors.push(e.message));
 await page.goto('http://127.0.0.1:'+server.address().port);
 await page.waitForFunction(()=>!document.getElementById('image-version').disabled);
 await page.locator('.image-maintenance summary').click();
 await page.fill('#image-version','4.6.3');await page.waitForTimeout(2700);
 assert.equal(await page.inputValue('#image-version'),'4.6.3','poll preserves version choice');
 page.once('dialog',d=>d.dismiss());await page.click('#image-select');assert.equal(calls.length,0,'cancel does not replace core');
 page.once('dialog',d=>d.accept());await page.click('#image-select');await page.waitForFunction(()=>document.getElementById('image-reference').textContent.endsWith(':4.6.3'));
 assert.deepEqual(calls.at(-1),['/api/v1/image/update',{confirm:true,version:'4.6.3'}]);
 await page.click('#tab-services');await page.locator('.service-maintenance summary').click();await page.fill('#mosquitto-version','2.0.22');await page.click('#mosquitto-install');await page.waitForFunction(()=>document.getElementById('mosquitto-state').textContent==='Actif');
 assert.deepEqual(calls.at(-1),['/api/v1/services/mosquitto/install',{version:'2.0.22'}]);
 await page.fill('#mosquitto-version',nextDigest);page.once('dialog',d=>d.accept());await page.click('#mosquitto-update');await page.waitForFunction(()=>document.getElementById('mosquitto-reference').textContent.includes('@sha256:'));
 assert.deepEqual(calls.at(-1),['/api/v1/services/mosquitto/update',{confirm:true,version:nextDigest}]);
 await page.click('#tab-hote');await page.waitForFunction(()=>!document.getElementById('storage-clean').disabled);
 assert.equal(await page.textContent('#storage-images'),'2 Gio');assert.equal(await page.textContent('#storage-volumes'),'3 Gio');
 assert.equal(await page.textContent('#storage-reclaimable'),'Au moins 1 Gio');
 sharedOnly=true;await page.click('#storage-refresh');await page.waitForFunction(()=>document.getElementById('storage-reclaimable').textContent==='À mesurer au nettoyage');
 await page.locator('#storage-candidates summary').click();
 const before=calls.length;page.once('dialog',d=>d.dismiss());await page.click('#storage-clean');assert.equal(calls.length,before,'cancel does not clean images');
 await page.screenshot({path:'/tmp/jeego-ui/images-storage-desktop.png',fullPage:true});
 await page.setViewportSize({width:375,height:900});assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'long image digests fit mobile');
 await page.screenshot({path:'/tmp/jeego-ui/images-storage-mobile.png',fullPage:true});
 page.once('dialog',d=>{assert.match(d.message(),new RegExp(nextDigest));return d.accept();});await page.click('#storage-clean');
 await page.waitForFunction(()=>document.getElementById('storage-images').textContent==='1 Gio');
 assert.equal(await page.textContent('#storage-volumes'),'3 Gio');assert.equal(await page.isDisabled('#storage-clean'),true);
 storageError=true;await page.click('#storage-refresh');await page.waitForFunction(()=>document.getElementById('storage-error').textContent==='Docker inaccessible');assert.equal(await page.isDisabled('#storage-clean'),true);
 assert.deepEqual(errors,[]);console.log('Images web: core tag, Mosquitto tag/digest, preserved input, storage totals, confirmed/cancelled cleanup, errors and mobile layout passed.');
}finally{await browser.close();await new Promise(r=>server.close(r));}
