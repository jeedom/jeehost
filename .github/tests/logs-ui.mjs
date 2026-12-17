import {serveBranding} from './branding.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const manifest=JSON.parse(await readFile('internal/deploy/testdata/mqtt2-mosquitto.json','utf8'));
const catalog=[{id:manifest.id,name:manifest.name,definition:manifest,actions:[]}];
const errors=[],reads=[];
let sequence=0,failure=false,delay=0,large=false,paged=false,exportFailure=false,exportDelay=0,exports=0;
let retention={hours:168,max_mib:128,level:'notice',editable:true,pending:false};
const exportZip=Buffer.from('UEsFBgAAAAAAAAAAAAAAAAAAAAAAAA==','base64');
const server=createServer(async(req,res)=>{
  if (await serveBranding(req, res)) return;
 const url=new URL(req.url,'http://localhost');
 const json=(value,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
 if(url.pathname==='/api/v1/session'){json({authenticated:true,csrf_token:'test'});return;}
 if(url.pathname==='/api/v1/backups'){json({backups:[]});return;}
 if(url.pathname==='/api/v1/tasks'){json([]);return;}
 if(url.pathname==='/api/v1/logs/retention'){
  if(req.method==='POST'){
   assert.equal(req.headers['x-jeehost-csrf'],'test');
   let body=''; for await(const chunk of req) body+=chunk;
   const {hours,max_mib,level}=JSON.parse(body);
   retention={...retention,hours,max_mib,level};
  }
  json(retention);return;
 }
 if(url.pathname==='/api/v1/logs/retention/verbose'){
  assert.equal(req.method,'POST');assert.equal(req.headers['x-jeehost-csrf'],'test');
  let body=''; for await(const chunk of req) body+=chunk;
  retention.verbose_until=JSON.parse(body).enabled ? new Date(Date.now()+3600000).toISOString() : undefined;
  json(retention);return;
 }
 if(url.pathname==='/api/v1/logs/download'){
  exports++;await new Promise(r=>setTimeout(r,exportDelay));
  if(exportFailure){json({error:'Une opération est en cours, réessayez.'},409);return;}
  res.writeHead(200,{'Content-Type':'application/zip','Content-Disposition':'attachment; filename="jeehost-logs-20261024-180000.zip"'});res.end(exportZip);return;
 }
 if(url.pathname==='/api/v1/status'){
  json({version:'0.9.0',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeedom Luna',docker:{state:'available'},distribution:'Debian 11',architecture:'arm64',checked_at:new Date().toISOString()},network:{interfaces:[]},tasks:[],installation:{enabled:false},self_update:{enabled:false},log_sources:[
    {id:'system',label:'Système · toutes les unités'},
    {id:'jeehost',label:'Jeehost'},
    {id:'kernel',label:'Système · noyau'},
    {id:'network',label:'Réseau et secours 4G'},
    {id:'docker',label:'Moteur Docker'},
    {id:'jeedom',label:'Conteneur Jeedom'},
    {id:'service:mosquitto:broker',label:'Mosquitto',group:'Services Jeehost'},
  ],service_catalog:catalog,services:[{id:"mosquitto",name:"Mosquitto",installed:true,status:"running",image:manifest.containers[0].image,config_ready:true}]});return;
 }
 if(url.pathname==='/api/v1/logs'||url.pathname==='/api/v1/services/mosquitto/logs'){
  const source=url.pathname.includes('/services/')?'mosquitto':url.searchParams.get('source'),id=++sequence;reads.push(source);
  const wait=delay;await new Promise(r=>setTimeout(r,wait));
  if(failure){json({error:'Journal temporairement indisponible'},409);return;}
  if(url.searchParams.get('before')==='older'){
   json({logs:'Ligne précédente\nDébut du journal',truncated:false});return;
  }
  const logs=large?'x'.repeat(256*1024):Array.from({length:300},(_,i)=>`${source} ${id} line ${i} <script>test</script>`).join('\n');
  json({logs,truncated:large,previous_cursor:paged?'older':undefined});return;
 }
 const files={'/theme.js':'theme.js','/auth.js':'auth.js','/console.js':'console.js','/xterm.js':'xterm.js','/xterm-fit.js':'xterm-fit.js','/xterm.css':'xterm.css','/':'index.html','/app.js':'app.js','/style.css':'style.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
 if(!files[url.pathname]){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':url.pathname.endsWith('.js')?'text/javascript':url.pathname.endsWith('.css')?'text/css':url.pathname.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+files[url.pathname]));
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try{
 const page=await browser.newPage({locale:'fr-FR',viewport:{width:1280,height:1050}});
 page.on('pageerror',e=>errors.push(e.message));
 await page.goto('http://127.0.0.1:'+server.address().port+'/#logs');
 await page.waitForFunction(()=>document.getElementById('logs-output')?.textContent.startsWith('system '));
 assert.equal(await page.getAttribute('#tab-logs','aria-selected'),'true');
 assert.equal(await page.locator('#logs-output script').count(),0);
 await page.locator('#logs-source').selectOption('jeehost');
 await page.waitForFunction(()=>document.getElementById('logs-output')?.textContent.startsWith('jeehost '));
 assert.equal(await page.locator('.logs-toolbar select').count(),1,'Jeehost has only the shared conservation settings');
 await page.locator('#logs-source').selectOption('system');
 // Custom retention is independent of the selected log source.
 const conservation=page.getByRole('button',{name:'Conservation',exact:true});
 const drawer=page.getByRole('dialog',{name:'Conservation des journaux'});
 const save=drawer.getByRole('button',{name:'Enregistrer',exact:true});
 await conservation.click();
 await drawer.locator('#journal-size').waitFor();
 assert.equal(await drawer.locator('#journal-size').inputValue(),'128');
 assert.equal(await drawer.locator('#journal-duration').inputValue(),'7');
 assert.equal(await save.isEnabled(),false);
 await drawer.getByLabel('Unité de durée').selectOption('hours');
 await drawer.locator('#journal-duration').fill('169');
 assert.equal(await save.isEnabled(),false);
 await drawer.locator('#journal-duration').fill('36');
 await drawer.locator('#journal-size').fill('7');
 assert.equal(await save.isEnabled(),false);
 await drawer.locator('#journal-size').fill('137');
 await drawer.getByLabel('Niveau minimal enregistré').selectOption('warning');
 await drawer.getByRole('button',{name:'Activer pour 1 heure'}).click();
 await drawer.getByRole('button',{name:'Arrêter maintenant'}).waitFor();
 assert.equal(retention.level,'notice','temporary logging preserves the saved level');
 assert.equal(await drawer.getByLabel('Niveau minimal enregistré').inputValue(),'warning');
 await drawer.getByRole('button',{name:'Arrêter maintenant'}).click();
 await drawer.getByRole('button',{name:'Activer pour 1 heure'}).waitFor();
 await save.click();
 await drawer.waitFor({state:'hidden'});
 assert.equal(retention.level,'warning');
 assert.equal(retention.hours,36);
 assert.equal(retention.max_mib,137);
 // A real download, duplicate click protection, explicit failure and retry.
 exportDelay=300;
 const downloaded=page.waitForEvent('download');
 await page.locator('#logs-download').evaluate(button=>{button.click();button.click();});
 assert.equal(await page.isDisabled('#logs-download'),true);
 const download=await downloaded;
 assert.equal(download.suggestedFilename(),'jeehost-logs-20261024-180000.zip');
 assert.deepEqual(await readFile(await download.path()),exportZip);
 await page.waitForFunction(()=>!document.getElementById('logs-download').disabled);
 assert.equal(exports,1);
 exportDelay=0;exportFailure=true;await page.click('#logs-download');
 await page.waitForFunction(()=>!document.getElementById('logs-download-error').hidden);
 assert.match(await page.textContent('#logs-download-error'),/opération/);
 assert.equal(await page.isDisabled('#logs-download'),false);
 exportFailure=false;
 const retry=page.waitForEvent('download');await page.click('#logs-download');await retry;
 assert.equal(await page.isVisible('#logs-download-error'),false);
 await page.waitForFunction(()=>{const p=document.getElementById('logs-output');return p.scrollHeight-p.clientHeight-p.scrollTop<5;});
 const first=await page.textContent('#logs-output');
 await page.waitForFunction(first=>document.getElementById('logs-output').textContent!==first,first);
 // Scroll during a delayed read: the response must not change text or position.
 delay=1200;
 const pending=page.waitForRequest(r=>r.url().includes('/api/v1/logs?'));
 await pending;
 await page.locator('#logs-output').evaluate(p=>p.scrollTop=400);
 await page.waitForFunction(()=>!document.getElementById('logs-resume').hidden);
 const frozen=await page.locator('#logs-output').evaluate(p=>({text:p.textContent,top:p.scrollTop}));
 const count=reads.length;
 await page.waitForTimeout(3500);
 assert.deepEqual(await page.locator('#logs-output').evaluate(p=>({text:p.textContent,top:p.scrollTop})),frozen);
 assert.equal(reads.length,count,'no polling while scrolled up');
 delay=0;
 await page.screenshot({path:'/tmp/jeehost-ui/logs-desktop.png',fullPage:true});
 await page.click('#logs-resume');
 await page.waitForFunction(f=>document.getElementById('logs-output').textContent!==f,frozen.text);
 // Bottom scrolling resumes automatically too.
 await page.locator('#logs-output').evaluate(p=>p.scrollTop=0);
 await page.waitForFunction(()=>!document.getElementById('logs-resume').hidden);
 await page.locator('#logs-output').evaluate(p=>p.scrollTop=p.scrollHeight);
 await page.waitForFunction(()=>document.getElementById('logs-resume').hidden);
 await page.uncheck('#logs-live');
 const paused=reads.length;await page.waitForTimeout(2300);assert.equal(reads.length,paused);
 await page.click('#logs-refresh');await page.waitForFunction(()=>!document.getElementById('logs-refresh').disabled);
 assert.equal(reads.length,paused+1,'manual refresh works while automatic mode is off');
 await page.selectOption('#logs-source','network');
 await page.waitForFunction(()=>document.getElementById('logs-output').textContent.startsWith('network '));
 assert.equal(await page.locator('#logs-source option:checked').textContent(),'Réseau et secours 4G');
 assert.equal(reads.at(-1),'network');
 await page.selectOption('#logs-source','docker');
 await page.waitForFunction(()=>document.getElementById('logs-output').textContent.startsWith('docker '));
 // Rapid source changes must not apply the stale response.
 delay=1200;
 const jeedomRead=page.waitForRequest(r=>r.url().includes('source=jeedom'));
 await page.selectOption('#logs-source','jeedom');
 await jeedomRead;
 delay=0;
 await page.selectOption('#logs-source','service:mosquitto:broker');
 await page.waitForFunction(()=>document.getElementById('logs-output').textContent.startsWith('mosquitto '));
 await page.waitForTimeout(1400);
 assert.match(await page.textContent('#logs-output'),/^mosquitto /);
 failure=true;await page.click('#logs-refresh');await page.waitForFunction(()=>!document.getElementById('logs-error').hidden);
 assert.match(await page.textContent('#logs-error'),/temporairement/);
 failure=false;large=true;await page.click('#logs-refresh');
 await page.waitForFunction(()=>!document.getElementById('logs-truncated').hidden);
 assert.equal((await page.textContent('#logs-output')).length,256*1024);
 await page.click('#logs-refresh');await page.waitForFunction(()=>!document.getElementById('logs-refresh').disabled);
 assert.equal((await page.textContent('#logs-output')).length,256*1024,'snapshots replace content without accumulating');
 large=false;paged=true;await page.selectOption('#logs-source','kernel');await page.waitForFunction(()=>document.getElementById('logs-output').textContent.startsWith('kernel '));
 const output=page.locator('#logs-output');
 await output.evaluate(p=>p.scrollTop=0);
 await page.waitForFunction(()=>document.getElementById('logs-output').textContent.startsWith('Ligne précédente\nDébut du journal\n'));
 assert.match(await output.textContent(),/kernel .* line 299/);
 assert.ok(await output.evaluate(p=>p.scrollTop)>0,'older entries keep the reading position');
 await page.setViewportSize({width:375,height:900});
 assert.equal(await page.isVisible('#logs-download'),true);
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'mobile fits viewport');
 await page.screenshot({path:'/tmp/jeehost-ui/logs-mobile.png',fullPage:true});
 await conservation.click();
 await drawer.locator('#journal-size').waitFor();
 assert.equal(await drawer.locator('#journal-size').inputValue(),'137');
 assert.equal(await drawer.getByLabel('Unité de durée').inputValue(),'hours');
 assert.equal(await drawer.locator('#journal-duration').inputValue(),'36');
 assert.ok(await drawer.evaluate(el=>el.scrollWidth<=el.clientWidth),'drawer fits mobile viewport');
 await page.keyboard.press('Escape');
 await drawer.waitFor({state:'hidden'});
 await page.check('#logs-live');
 await page.click('#tab-evenements');
 const hidden=reads.length;await page.waitForTimeout(2400);assert.equal(reads.length,hidden,'no polling outside logs tab');
 await page.click('#tab-logs');exportDelay=1200;
 let lateDownloads=0;page.on('download',()=>lateDownloads++);
 const inFlight=page.waitForRequest(r=>r.url().endsWith('/api/v1/logs/download'));
 await page.click('#logs-download');await inFlight;
 await page.evaluate(()=>window.JeehostAuth.lock('Session expirée'));
 await page.waitForTimeout(1500);assert.equal(lateDownloads,0,'revoked session must cancel export');
 assert.deepEqual(errors,[]);
 console.log('Logs UI passed: fine-grained retention, ZIP download, duplicate clicks, export failure/retry/revocation, live updates, frozen reading, cancellation, bounded DOM and mobile layout.');
}finally{await browser.close();await new Promise(r=>server.close(r));}
