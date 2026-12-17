import {serveBranding} from './branding.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const errors=[];
let core='4.6.3', empty=false, unavailable=false, lockFailures=1, backupReads=0, workerStatus=null, backupDelay=0;
const name='backup-Jeedom-é-<test>-avec-un-nom-très-long-2026-10-22.tar.gz';
const server=createServer(async(req,res)=>{
  if (await serveBranding(req, res)) return;
 const json=(value,status=200)=>{res.writeHead(status,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
 if(req.url==='/api/v1/session'){json({authenticated:true,csrf_token:'test'});return;}
 if(req.url==='/api/v1/tasks'){json([]);return;}
 if(req.url==='/api/v1/status'){
  json({version:'0.7.0',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeedom Luna',docker:{state:'available'},distribution:'Debian 11',architecture:'arm64',checked_at:new Date().toISOString()},network:{interfaces:[]},tasks:[],installation:{enabled:true,core_version:core,core_version_error:core?'':'Fichier de version inaccessible',instance_status:'stopped',container_status:'exited',state:{id:'a'.repeat(32),phase:'ready',mode:'manual',desired:'stopped',recovery:{},pinned_image:'ghcr.io/jeedom/core@sha256:'+'a'.repeat(64)}},self_update:{enabled:false,worker:workerStatus?{id:'update',status:workerStatus,started_at:'2026-10-23T11:00:00Z'}:undefined}});return;
 }
 if(req.url==='/api/v1/backups'){backupReads++;await new Promise(r=>setTimeout(r,backupDelay));if(lockFailures-->0){json({error:'une autre opération Jeehost est déjà en cours'},409);return;}json(unavailable?{error:'Volume Jeedom inaccessible'}:{backups:empty?[]:[{name,size:123456789,modified_at:'2026-10-22T16:00:00Z',revision:'a'.repeat(64)}]},unavailable?503:200);return;}
 if(req.url.startsWith('/api/v1/backups/')){res.writeHead(200,{'Content-Type':'application/gzip','Content-Disposition':`attachment; filename*=UTF-8''${encodeURIComponent(name)}`});res.end('archive-data');return;}
 const files={'/theme.js':'theme.js','/auth.js':'auth.js','/console.js':'console.js','/xterm.js':'xterm.js','/xterm-fit.js':'xterm-fit.js','/xterm.css':'xterm.css','/':'index.html','/app.js':'app.js','/style.css':'style.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
 if(!files[req.url]){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':req.url.endsWith('.js')?'text/javascript':req.url.endsWith('.css')?'text/css':req.url.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+files[req.url]));
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
// Chromium derives download names from the locale charset on Linux: without a
// UTF-8 locale, accented names fall back to "download" before any app logic runs.
const utf8=/utf-?8/i.test(process.env.LC_ALL||process.env.LC_CTYPE||process.env.LANG||'');
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox'],env:utf8?process.env:{...process.env,LC_ALL:'C.UTF-8'}});
try{
 const page=await browser.newPage({viewport:{width:1280,height:1050}});page.on('pageerror',e=>errors.push(e.message));
 await page.goto('http://127.0.0.1:'+server.address().port);
 await page.waitForFunction(()=>document.getElementById('backups-message').textContent.includes('après l’opération'));
 assert.equal(await page.isVisible('#backups-error'),false,'startup lock contention is not a persistent error');
 await page.waitForFunction(()=>document.getElementById('backups-list').children.length===1);
 assert.ok(backupReads>=2,'lock contention is retried automatically without a click');
 assert.equal(await page.textContent('#core-version'),'4.6.3');
 assert.match(await page.textContent('#install-state'),/Arrêté/);
 assert.match(await page.textContent('#backups-list'),/é-<test>/);
 assert.equal(await page.locator('#backups-list test').count(),0,'archive names are escaped');
 assert.match(await page.textContent('#backups-list'),/117,7 Mio/);
 const downloadPromise=page.waitForEvent('download');await page.click('#backups-list a');const download=await downloadPromise;
 assert.equal(download.suggestedFilename(),name.replace(/[<>]/g,'_'));assert.equal(await download.failure(),null);assert.equal(await readFile(await download.path(),'utf8'),'archive-data');
 await page.screenshot({path:'/tmp/jeehost-ui/backups-desktop.png',fullPage:true});
 await page.setViewportSize({width:375,height:900});
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'backup list fits mobile');
 await page.screenshot({path:'/tmp/jeehost-ui/backups-mobile.png',fullPage:true});
 // Simulate the new manager starting while the update worker still holds its lock.
 workerStatus='running';const beforeUpdate=backupReads;
 await page.reload();
 await page.waitForFunction(()=>document.getElementById('backups-message').textContent.includes('après l’opération'));
 await page.waitForTimeout(2400);
 assert.equal(backupReads,beforeUpdate,'known active update postpones backup reads');
 assert.equal(await page.isVisible('#backups-error'),false);
 workerStatus='succeeded';
 await page.waitForFunction(()=>document.getElementById('backups-list').children.length===1);
 assert.ok(backupReads>beforeUpdate,'backups reload immediately when update completes');
 assert.equal(await page.isVisible('#backups-error'),false);
 backupDelay=4000;
 const pending=page.waitForRequest(r=>r.url().endsWith('/api/v1/backups'));
 await page.click('#backups-refresh');await pending;
 workerStatus='running';
 await page.waitForFunction(()=>document.getElementById('backups-message').textContent.includes('après l’opération'));
 await page.waitForTimeout(4200);
 assert.equal(await page.locator('#backups-list li').count(),0,'a late response cannot restore stale downloads during an operation');
 backupDelay=0;workerStatus='succeeded';
 await page.waitForFunction(()=>document.getElementById('backups-list').children.length===1);
 core='4.6.4-beta.1';await page.waitForFunction(()=>document.getElementById('core-version').textContent==='4.6.4-beta.1');
 empty=true;await page.click('#backups-refresh');await page.waitForFunction(()=>document.getElementById('backups-message').textContent==='Aucune sauvegarde locale disponible.');
 assert.equal(await page.locator('#backups-list a').count(),0);
 unavailable=true;await page.click('#backups-refresh');await page.waitForFunction(()=>!document.getElementById('backups-error').hidden);
 assert.equal(await page.textContent('#backups-error'),'Volume Jeedom inaccessible');
 core='';await page.waitForFunction(()=>document.getElementById('core-version').textContent==='Indisponible');
 assert.deepEqual(errors,[]);console.log('Backups web: stopped Jeedom, installed Core updates, unavailable version, native download, escaped names, date/size, empty/error states and mobile layout passed.');
}finally{await browser.close();await new Promise(r=>server.close(r));}
