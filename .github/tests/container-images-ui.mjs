import {serveBranding} from './branding.mjs';
import {observeConfirmations} from './confirmations.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile,mkdir} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const redis=JSON.parse(await readFile('internal/deploy/services/redis.json','utf8'));
const calls=[],errors=[],policies={};let failed=false;
const checks={jeedom:{status:'available',checked_at:new Date().toISOString()},'service:redis':{name:'Redis',status:'available',first_seen_at:'2026-10-25T12:00:00Z',checked_at:new Date().toISOString(),fingerprint:'candidate'}};
const server=createServer(async(req,res)=>{
  if (await serveBranding(req, res)) return;
 const json=(value,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
 if(req.url==='/api/v1/session')return json({authenticated:true,csrf_token:'test'});
 if(req.url==='/api/v1/backups')return json({backups:[]});
 if(req.url==='/api/v1/tasks')return json([]);
 if(req.url.startsWith('/api/v1/host/time'))return json({current_time:new Date().toISOString(),timezone:'Europe/Paris',servers:[]});
 if(req.url==='/api/v1/status')return json({version:'0.26.1',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeedom Luna',docker:{state:'available'},distribution:'Debian 12',architecture:'arm64',checked_at:new Date().toISOString()},network:{interfaces:[]},tasks:[],installation:{enabled:true,instance_status:'healthy',container_status:'running',state:{id:'a'.repeat(32),phase:'ready',mode:'auto',desired:'running',recovery:{},settings:{image:'ghcr.io/jeedom/core:latest'}}},self_update:{enabled:false},image_update:{status:checks.jeedom.status,error:checks.jeedom.error},service_catalog:[{id:redis.id,name:redis.name,definition:redis,actions:['start','stop','restart','recreate','update','remove','configure']}],services:[{id:'redis',name:'Redis',status:'running',installed:true,config_ready:true,containers:redis.containers.map(c=>({id:c.id,image:c.image,status:'running',network:'host'}))}],container_images:{policies,targets:checks,next_check_at:'2026-10-30T06:00:00Z',timezone:'Europe/Paris'},docker_services:{containers:[],projects:[]}});
 if(req.method==='POST'){
  assert.equal(req.headers['x-jeehost-csrf'],'test');let raw='';for await(const c of req)raw+=c;const body=JSON.parse(raw);calls.push([req.url,body]);
  if(failed)return json({error:'Registre indisponible'},409);
  if(req.url==='/api/v1/images/automatic'){const {target,...policy}=body;policies[target]=policy;}
  if(req.url==='/api/v1/services/redis/update'){checks['service:redis']={...checks['service:redis'],status:'current',error:'',blocked:''};}
  return json({id:'task'},202);
 }
 const paths={'/':'index.html'};const file=paths[req.url]||req.url.slice(1);
 if(!/^(index.html|app.js|style.css|auth.js|access.js|theme.js|console.js|xterm.js|xterm-fit.js|xterm.css|jeedom-logo.png|jeedom-symbol.png)$/.test(file)){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':file.endsWith('.js')?'text/javascript':file.endsWith('.css')?'text/css':file.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+file));
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try {
 const page=await browser.newPage({viewport:{width:1280,height:1000}});const confirmations=await observeConfirmations(page);page.on('pageerror',e=>errors.push(e.message));confirmations.on(dialog=>dialog.accept());
 const base='http://127.0.0.1:'+server.address().port;
 const save=()=>Promise.all([page.waitForResponse(r=>r.url().endsWith('/api/v1/images/automatic')),page.click('#image-policy-save')]);
 await page.goto(base);await page.waitForFunction(()=>!document.querySelector('[data-image-policy="jeedom"] button')?.disabled);
 const core=page.locator('[data-image-policy="jeedom"]');
 assert.equal(await core.locator('input').count(),0,'cards only show a compact summary');assert.match(await core.textContent(),/Désactivée/);
 await core.locator('button').click();
 assert.equal(await page.isChecked('#image-policy-enabled'),false);assert.equal(await page.inputValue('#image-policy-time'),'03:00');assert.equal(await page.inputValue('#image-policy-delay'),'48');
 assert.equal(await page.isDisabled('#image-policy-time'),true);assert.match(await page.textContent('#image-policy-hint'),/sans sauvegarde ni réinitialisation/);
 await page.check('#image-policy-enabled');await page.fill('#image-policy-time','04:15');await page.fill('#image-policy-delay','72');
 await page.waitForTimeout(2600);assert.equal(await page.inputValue('#image-policy-delay'),'72','polling preserves dialog edits');
 await page.click('#image-policy-cancel');assert.equal(calls.length,0,'cancel does not save');
 await core.locator('button').click();assert.equal(await page.inputValue('#image-policy-delay'),'48','cancel discards edits');
 await page.check('#image-policy-enabled');await page.fill('#image-policy-time','04:15');await page.fill('#image-policy-delay','72');await save();
 await page.waitForFunction(()=>!document.getElementById('image-policy-dialog').open);
 assert.deepEqual(calls.at(-1),['/api/v1/images/automatic',{target:'jeedom',enabled:true,time:'04:15',stable_hours:72}]);
 assert.match(await core.textContent(),/04:15.*72 h/);
 await page.goto(base+'/#services');await page.waitForFunction(()=>!document.getElementById('images-check').disabled);
 await page.locator('#service-redis .service-maintenance summary').click();
 const service=page.locator('[data-image-policy="service:redis"]');assert.equal(await service.locator('input').count(),0);
 assert.match(await service.textContent(),/Désactivée/,'services keep their own opt-in');
 assert.match(await page.locator('#service-redis .service-image-check').textContent(),/Nouvelle image disponible/);
 await service.locator('button').click();assert.equal(await page.textContent('#image-policy-target'),'Redis');
 await page.check('#image-policy-enabled');await page.fill('#image-policy-time','02:30');await save();
 await page.waitForFunction(()=>!document.getElementById('image-policy-dialog').open);
 assert.deepEqual(calls.at(-1),['/api/v1/images/automatic',{target:'service:redis',enabled:true,time:'02:30',stable_hours:48}]);
 await service.locator('button').click();failed=true;await page.fill('#image-policy-delay','96');await page.click('#image-policy-save');
 await page.waitForFunction(()=>document.getElementById('image-policy-error').textContent.includes('Registre indisponible'));
 assert.equal(await page.locator('#image-policy-dialog').evaluate(d=>d.open),true,'failed save keeps dialog open');
 await page.click('#image-policy-cancel');failed=false;
 await service.locator('button').click();assert.equal(await page.inputValue('#image-policy-delay'),'48','failed changes were not saved');await page.click('#image-policy-cancel');
 await service.locator('button').click();await page.fill('#image-policy-time','');await page.fill('#image-policy-delay','');await page.uncheck('#image-policy-enabled');await save();await page.waitForFunction(()=>!document.getElementById('image-policy-dialog').open);
 assert.deepEqual(calls.at(-1),['/api/v1/images/automatic',{target:'service:redis',enabled:false,time:'02:30',stable_hours:48}],'disabling keeps saved schedule even after invalid unsaved input');
 await service.locator('button').click();assert.equal(await page.inputValue('#image-policy-time'),'02:30');await page.check('#image-policy-enabled');await save();await page.waitForFunction(()=>!document.getElementById('image-policy-dialog').open);
 await Promise.all([page.waitForResponse(r=>r.url().endsWith('/api/v1/images/check')),page.click('#images-check')]);assert.deepEqual(calls.at(-1),['/api/v1/images/check',{}]);
 await page.click('#redis-update');await page.waitForFunction(()=>document.querySelector('#service-redis .service-image-check').textContent==='Images à jour');
 assert.equal(await page.locator('#service-redis .image-check-failed').count(),0,'manual update has no false verification error');
 checks['service:redis']={...checks['service:redis'],status:'stale',error:''};await page.waitForFunction(()=>document.querySelector('#service-redis .service-image-check').textContent==='Vérification à actualiser');
 assert.equal(await page.locator('#service-redis .image-check-failed').count(),0,'stale observation is neutral');
 checks['service:redis']={...checks['service:redis'],status:'available',blocked:'candidate'};await page.waitForFunction(()=>document.querySelector('#service-redis .service-image-check').textContent.includes('suspendue'));
 checks['service:redis']={...checks['service:redis'],status:'current',blocked:''};
 await page.setViewportSize({width:390,height:844});await page.waitForTimeout(150);
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>window.innerWidth),false,'mobile card does not overflow');
 await mkdir('/tmp/jeehost-container-images-0261',{recursive:true});await page.screenshot({path:'/tmp/jeehost-container-images-0261/services-mobile.png',fullPage:true});
 await service.locator('button').click();assert.equal(await page.inputValue('#image-policy-time'),'02:30');
 assert.equal(await page.locator('#image-policy-dialog').evaluate(d=>d.scrollWidth>d.clientWidth),false,'mobile dialog does not overflow');
 await page.screenshot({path:'/tmp/jeehost-container-images-0261/settings-mobile.png'});
 await page.evaluate(()=>document.documentElement.dataset.theme='dark');await page.screenshot({path:'/tmp/jeehost-container-images-0261/settings-dark.png'});
 await page.click('#image-policy-cancel');await page.evaluate(()=>delete document.documentElement.dataset.theme);
 checks.jeedom.status='stale';checks.jeedom.error='';await page.goto(base);await page.waitForFunction(()=>document.getElementById('image-message').textContent==='Vérification à actualiser.');
 assert.equal(await page.isVisible('#image-error'),false,'Jeedom replacement has no false verification error');
 await page.screenshot({path:'/tmp/jeehost-container-images-0261/jeedom-mobile.png',fullPage:true});
 await page.setViewportSize({width:1280,height:1000});await page.locator('[data-image-policy="jeedom"] button').click();await page.screenshot({path:'/tmp/jeehost-container-images-0261/settings-desktop.png'});
 await page.evaluate(()=>window.dispatchEvent(new CustomEvent('jeehost-auth',{detail:false})));assert.equal(await page.locator('#image-policy-dialog').evaluate(d=>d.open),false,'session change closes settings');
 assert.deepEqual(errors,[]);console.log('Container images UI: compact summaries, shared dialog, independent policies, cancelled/failed edits, no false post-update error, real failure, mobile and dark theme passed.');
} finally {await browser.close();await new Promise(r=>server.close(r));}
