import {serveBranding} from './branding.mjs';
import {observeConfirmations} from './confirmations.mjs';
// Manual browser qualification; intentionally excluded from the short CI path.
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile,mkdir} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const requests=[],errors=[];
let firmware=null,tasks=[];
const now=new Date().toISOString();
const server=createServer(async(req,res)=>{
  if (await serveBranding(req, res)) return;
 const json=(value,status=200)=>{res.writeHead(status,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
 if(req.url==='/api/v1/session'){json({authenticated:true,csrf_token:'test'});return;}
 if(req.url==='/api/v1/tasks'){json(tasks);return;}
 if(req.url==='/api/v1/backups'){json({backups:[]});return;}
 if(req.url.startsWith('/api/v1/host/time')&&req.method==='GET'){json({current_time:now,timezone:'UTC',chrony_installed:false,needs_setup:true,other_services:[]});return;}
 if(req.url==='/api/v1/status'){json({version:'0.27.1',started_at:now,config:{web:{port:81}},host:{name:'raspberrypi',systemd:true,docker:{state:'available'},architecture:'arm64',checked_at:now},network:{interfaces:[]},tasks,installation:{enabled:true},self_update:{enabled:false},eeprom:firmware});return;}
 if(req.method==='POST'){
  assert.equal(req.headers['x-jeehost-csrf'],'test');let data='';for await(const chunk of req)data+=chunk;const body=JSON.parse(data);requests.push([req.url,body]);
  if(req.url.endsWith('/eeprom/update')){assert.equal(body.confirm,true);firmware={...firmware,status:'reboot_required',reboot_required:true,plan:{target:1800000000}};}
  json({id:'eeprom-task'},202);return;
 }
 const files={'/':'index.html','/app.js':'app.js','/style.css':'style.css','/theme.js':'theme.js','/auth.js':'auth.js','/console.js':'console.js','/xterm.js':'xterm.js','/xterm-fit.js':'xterm-fit.js','/xterm.css':'xterm.css','/jeedom-logo.png':'jeedom-logo.png','/jeedom-symbol.png':'jeedom-symbol.png'};
 if(!files[req.url]){res.writeHead(404);res.end();return;}
 res.writeHead(200,{'Content-Type':req.url.endsWith('.js')?'text/javascript':req.url.endsWith('.css')?'text/css':req.url.endsWith('.png')?'image/png':'text/html'});res.end(await readFile('internal/web/static/'+files[req.url]));
});
await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try{
 const page=await browser.newPage({viewport:{width:1280,height:1000}});const confirmations=await observeConfirmations(page);page.on('pageerror',error=>errors.push(error.message));confirmations.on(dialog=>dialog.accept());
 const url='http://127.0.0.1:'+server.address().port+'/#hote';
 const reload=async()=>{if(page.url()===url)await page.reload();else await page.goto(url);await page.waitForFunction(()=>document.getElementById('manager-state').textContent!=='Connexion…');};
 await reload();assert.equal(await page.isHidden('#eeprom-card'),true,'hidden on non-Pi');
 const base={model:'Raspberry Pi 5 Model B',status:'available',current:1700000000,available:1800000000,channel:'default',checked_at:now,package:{installed:'1',candidate:'2',available:true}};
 firmware={...base};await reload();await page.waitForSelector('#eeprom-card:visible');
 await page.waitForFunction(()=>!document.getElementById('eeprom-update').disabled);assert.equal(await page.isHidden('#eeprom-indicator'),false);
 assert.match(await page.textContent('#eeprom-package'),/rpi-eeprom/);
 await Promise.all([page.waitForResponse(r=>new URL(r.url()).pathname==='/api/v1/host/eeprom/check'),page.click('#eeprom-check')]);assert.deepEqual(requests.at(-1),['/api/v1/host/eeprom/check',{}]);
 await page.click('#eeprom-update');await page.waitForFunction(()=>document.getElementById('eeprom-message').textContent==='Redémarrage requis.');
 assert.equal(await page.isDisabled('#eeprom-update'),true);assert.equal(await page.isDisabled('#host-reboot'),false,'reuse host reboot');
 await Promise.all([page.waitForResponse(r=>new URL(r.url()).pathname==='/api/v1/host/power'),page.click('#host-reboot')]);assert.deepEqual(requests.at(-1),['/api/v1/host/power',{action:'reboot',confirm:true}]);
 firmware={...base,status:'verified',current:1800000000,reboot_required:false};await reload();await page.waitForFunction(()=>document.getElementById('eeprom-message').textContent.includes('vérifiée'));
 for(const status of ['tool_missing','unsupported','unknown','failed','protected']){firmware={...base,status,error:'Diagnostic '+status};await reload();await page.waitForFunction(()=>document.getElementById('eeprom-error').textContent.startsWith('Diagnostic'));assert.equal(await page.isDisabled('#eeprom-update'),true);assert.doesNotMatch(await page.textContent('#eeprom-message'),/^EEPROM à jour/);}
 firmware={...base,package:{error:'Dépôts inaccessibles'},stale:true};await reload();assert.equal(await page.isDisabled('#eeprom-update'),true);assert.match(await page.textContent('#eeprom-package'),/périmées/);
 firmware={...base};tasks=[{id:'running',kind:'eeprom-check',status:'running',started_at:now,step:'Vérification EEPROM',logs:[]}];await reload();assert.equal(await page.isDisabled('#eeprom-check'),true);assert.equal(await page.isDisabled('#eeprom-update'),true);
 tasks=[];await reload();await page.setViewportSize({width:375,height:1000});assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'mobile width');
 await mkdir('/tmp/jeehost-ui',{recursive:true});await page.screenshot({path:'/tmp/jeehost-ui/eeprom-mobile.png',fullPage:true});
 await page.setViewportSize({width:1280,height:1000});await page.screenshot({path:'/tmp/jeehost-ui/eeprom-desktop.png',fullPage:true});
 assert.deepEqual(errors,[]);console.log('EEPROM UI desktop/mobile passed');
}finally{await browser.close();server.close();}
