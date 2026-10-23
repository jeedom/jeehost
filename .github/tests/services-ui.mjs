import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {readFile} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
let status='not-installed', installed=false, ready=false;
const actions=[], errors=[];
const server=createServer(async(req,res)=>{
 const json=(value,code=200)=>{res.writeHead(code,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
 if(req.url==='/api/v1/session'){json({csrf_token:'test'});return;}
 if(req.url==='/api/v1/tasks'){json([]);return;}
 if(req.url==='/api/v1/backups'){json({backups:[]});return;}
 if(req.url==='/api/v1/status'){
  json({version:'0.7.0',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},host:{name:'Jeedom Luna',docker:{state:'available'},distribution:'Debian 11',architecture:'arm64',checked_at:new Date().toISOString()},network:{interfaces:[]},tasks:[],installation:{enabled:true,instance_status:'stopped',container_status:'exited',state:{id:'a'.repeat(32),phase:'ready',mode:'manual',desired:'stopped',recovery:{},pinned_image:'ghcr.io/jeedom/core@sha256:'+'a'.repeat(64)}},self_update:{enabled:false},services:[{name:'Mosquitto',image:'docker.io/library/eclipse-mosquitto:2.0',status,installed,config_ready:ready}]});return;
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
 await page.click('#mosquitto-logs-refresh');await page.waitForFunction(()=>!document.getElementById('mosquitto-logs').hidden);
 assert.match(await page.textContent('#mosquitto-logs'),/<script>test<\/script>/);
 assert.equal(await page.locator('#mosquitto-logs script').count(),0);
 await page.screenshot({path:'/tmp/jeego-ui/services-desktop.png',fullPage:true});
 await page.setViewportSize({width:375,height:900});
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth),true,'services and navigation fit mobile');
 await page.screenshot({path:'/tmp/jeego-ui/services-mobile.png',fullPage:true});
 await page.click('#mosquitto-stop');await page.waitForFunction(()=>document.getElementById('mosquitto-state').textContent==='Arrêté');
 await page.click('#mosquitto-start');await page.waitForFunction(()=>document.getElementById('mosquitto-state').textContent==='Actif');
 await page.locator('.service-maintenance summary').click();
 for(const action of ['restart','recreate','update']){await page.click('#mosquitto-'+action);await page.waitForFunction(()=>!document.getElementById('mosquitto-restart').disabled);}
 await page.click('#mosquitto-remove');await page.waitForFunction(()=>document.getElementById('mosquitto-state').textContent==='Conteneur absent');
 assert.equal(await page.isVisible('#mosquitto-install'),true);
 status='conflict';await page.waitForFunction(()=>document.getElementById('mosquitto-state').textContent==='À vérifier');
 assert.equal(await page.isDisabled('#mosquitto-start'),true);
 assert.deepEqual(actions,['install','stop','start','restart','recreate','update','remove']);
 assert.deepEqual(errors,[]);console.log('Services web: prepared configuration, broker lifecycle, confirmations, escaped logs, foreign resources and mobile layout passed.');
}finally{await browser.close();await new Promise(r=>server.close(r));}
