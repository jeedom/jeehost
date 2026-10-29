import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile,mkdir} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const redis=JSON.parse(await readFile('internal/deploy/services/redis.json','utf8'));
const calls=[],errors=[],policies={};let failed=false;
const checks={jeedom:{status:'available',checked_at:new Date().toISOString()},'service:redis':{name:'Redis',status:'available',first_seen_at:'2026-10-25T12:00:00Z',checked_at:new Date().toISOString(),fingerprint:'candidate'}};
const server=createServer(async(req,res)=>{
 const json=(value,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
 if(req.url==='/api/v1/session')return json({authenticated:true,csrf_token:'test'});
 if(req.url==='/api/v1/backups')return json({backups:[]});
 if(req.url==='/api/v1/tasks')return json([]);
 if(req.url.startsWith('/api/v1/host/time'))return json({current_time:new Date().toISOString(),timezone:'Europe/Paris',servers:[]});
 if(req.url==='/api/v1/status')return json({version:'0.26.0',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeedom Luna',docker:{state:'available'},distribution:'Debian 12',architecture:'arm64',checked_at:new Date().toISOString()},network:{interfaces:[]},tasks:[],installation:{enabled:true,instance_status:'healthy',container_status:'running',state:{id:'a'.repeat(32),phase:'ready',mode:'auto',desired:'running',recovery:{},settings:{image:'ghcr.io/jeedom/core:latest'}}},self_update:{enabled:false},service_catalog:[{id:redis.id,name:redis.name,definition:redis,actions:['start','stop','restart','recreate','update','remove','configure']}],services:[{id:'redis',name:'Redis',status:'running',installed:true,config_ready:true,containers:redis.containers.map(c=>({id:c.id,image:c.image,status:'running',network:'host'}))}],container_images:{policies,targets:checks,next_check_at:'2026-10-30T06:00:00Z',timezone:'Europe/Paris'},docker_services:{containers:[],projects:[]}});
 if(req.method==='POST'){
  assert.equal(req.headers['x-jeego-csrf'],'test');let raw='';for await(const c of req)raw+=c;const body=JSON.parse(raw);calls.push([req.url,body]);
  if(failed)return json({error:'Registre indisponible'},409);
  if(req.url==='/api/v1/images/automatic'){const {target,...policy}=body;policies[target]=policy;}
  return json({id:'task'},202);
 }
 const paths={'/':'index.html'};const file=paths[req.url]||req.url.slice(1);
 if(!/^(index.html|app.js|style.css|auth.js|access.js|theme.js|console.js|xterm.js|xterm-fit.js|xterm.css|jeedom-logo.png|jeedom-symbol.png)$/.test(file)){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':file.endsWith('.js')?'text/javascript':file.endsWith('.css')?'text/css':file.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+file));
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try {
 const page=await browser.newPage({viewport:{width:1280,height:1000}});page.on('pageerror',e=>errors.push(e.message));
 await page.goto('http://127.0.0.1:'+server.address().port);await page.waitForFunction(()=>document.querySelector('[data-image-policy="jeedom"] input[type=number]')?.value==='48');
 const core=page.locator('[data-image-policy="jeedom"]');
 assert.equal(await core.locator('input[type=checkbox]').isChecked(),false);assert.equal(await core.locator('input[type=time]').inputValue(),'03:00');
 assert.match(await core.textContent(),/sans sauvegarde ni réinitialisation/);
 await core.locator('input[type=checkbox]').check();await core.locator('input[type=time]').fill('04:15');await core.locator('input[type=number]').fill('72');
 await page.waitForTimeout(2600);assert.equal(await core.locator('input[type=number]').inputValue(),'72','polling preserves unsaved policy');
 await core.locator('button').click();await page.waitForTimeout(250);
 assert.deepEqual(calls.at(-1),['/api/v1/images/automatic',{target:'jeedom',enabled:true,time:'04:15',stable_hours:72}]);
 await page.goto('http://127.0.0.1:'+server.address().port+'/#services');await page.waitForFunction(()=>!document.getElementById('images-check').disabled);
 await page.locator('#service-redis .service-maintenance summary').click();
 const service=page.locator('[data-image-policy="service:redis"]');
 assert.equal(await service.locator('input[type=checkbox]').isChecked(),false,'each service has independent opt-in');
 assert.match(await page.locator('#service-redis .service-image-check').textContent(),/Nouvelle image disponible/);
 await service.locator('input[type=checkbox]').check();await service.locator('input[type=time]').fill('02:30');await service.locator('button').click();await page.waitForTimeout(250);
 assert.deepEqual(calls.at(-1),['/api/v1/images/automatic',{target:'service:redis',enabled:true,time:'02:30',stable_hours:48}]);
 await Promise.all([page.waitForResponse(r=>r.url().endsWith('/api/v1/images/check')),page.click('#images-check')]);assert.deepEqual(calls.at(-1),['/api/v1/images/check',{}]);
 checks['service:redis'].blocked='candidate';await page.waitForTimeout(2600);assert.match(await page.locator('#service-redis .service-image-check').textContent(),/suspendue/);
 failed=true;await page.click('#images-check');await page.waitForFunction(()=>document.getElementById('images-check-error').textContent.includes('Registre indisponible'));assert.match(await page.textContent('#images-check-error'),/Registre indisponible/);failed=false;
 await page.setViewportSize({width:390,height:844});await page.waitForTimeout(150);
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>window.innerWidth),false,'mobile does not overflow');
 assert.equal(await service.locator('input[type=time]').inputValue(),'02:30');
 await mkdir('/tmp/jeego-container-images',{recursive:true});await page.screenshot({path:'/tmp/jeego-container-images/services-mobile.png',fullPage:true});
 await page.goto('http://127.0.0.1:'+server.address().port);await page.waitForFunction(()=>document.querySelector('[data-image-policy="jeedom"] input[type=checkbox]')?.checked);
 await page.screenshot({path:'/tmp/jeego-container-images/jeedom-mobile.png',fullPage:true});
 assert.deepEqual(errors,[]);console.log('Container images UI: global check, independent schedules, default opt-in/48h, direct Jeedom hint, input preservation, errors, failed version and mobile passed.');
} finally {await browser.close();await new Promise(r=>server.close(r));}
