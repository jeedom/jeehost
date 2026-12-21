import {serveBranding} from './branding.mjs';
import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {mkdir,readFile} from 'node:fs/promises';
import {createRequire} from 'node:module';
const {chromium}=createRequire(import.meta.url)(process.env.PLAYWRIGHT_MODULE);
const errors=[], actions=[];
const state={id:'a'.repeat(32),container_id:'b'.repeat(64),phase:'ready',mode:'auto',desired:'running',recovery:{suspended:true}};
const backup={name:'backup-<test>.tar.gz',size:2048,modified_at:new Date().toISOString(),revision:'c'.repeat(64)};
let task,report,stopped=false,archiveAvailable=true;
const server=createServer(async(req,res)=>{
  if (await serveBranding(req,res)) return;
  const json=value=>{res.writeHead(200,{'Content-Type':'application/json'});res.end(JSON.stringify(value));};
  if(req.url==='/api/v1/session') return json({authenticated:true,csrf_token:'token'});
  if(req.url==='/api/v1/tasks') return json(task?[task]:[]);
  if(req.url==='/api/v1/backups') return json({backups:archiveAvailable?[backup]:[]});
  if(req.url==='/api/v1/status') return json({version:'1.0',started_at:new Date().toISOString(),config:{web:{address:'0.0.0.0',port:81}},
    host:{docker:{state:'available'},distribution:'Debian 13',architecture:'arm64',checked_at:new Date().toISOString()},
    network:{interfaces:[]},tasks:task?[task]:[],installation:{enabled:true,core_version:'4.6.2',instance_status:'unhealthy',
    container_status:stopped?'exited':'running',state},self_update:{enabled:false}});
  if(req.url==='/api/v1/jeedom/rescue'){
    if(req.method==='GET') return json(report||null);
    assert.equal(req.headers['x-jeehost-csrf'],'token');
    let body=''; for await (const part of req) body+=part;
    const input=JSON.parse(body);
    assert.equal(input.instance_id,state.id);
    assert.equal(input.container_id,state.container_id);
    actions.push(input);
    task={kind:'jeedom-rescue-'+input.action,id:String(actions.length),status:'succeeded',step:'Opération terminée',started_at:new Date().toISOString(),logs:[]};
    report={instance_id:state.id,container_id:state.container_id,task:task.id,checked_at:task.started_at,free_mib:4231,checks:{core:'ok',vendor:'error',image:'ok',secret:'private'}};
    return json({...task,status:'running'});
  }
  const file=req.url==='/'?'index.html':req.url.slice(1);
  if(!['index.html','app.js','style.css','xterm.js','xterm.css','xterm-fit.js','theme.js'].includes(file)){res.writeHead(404);res.end();return;}
  res.writeHead(200,{'Content-Type':file.endsWith('html')?'text/html':file.endsWith('css')?'text/css':'text/javascript'});
  res.end(await readFile('internal/web/static/'+file));
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const browser=await chromium.launch({executablePath:process.env.CHROME_PATH,headless:true,args:['--no-sandbox']});
try {
  const page=await browser.newPage({viewport:{width:1280,height:1040}});
  page.setDefaultTimeout(10000);
  page.on('pageerror',e=>errors.push(e.message));
  await page.goto('http://127.0.0.1:'+server.address().port);
  await page.click('#rescue-shortcut');
  await page.click('#rescue-diagnose');
  await page.locator('.rescue-row').first().waitFor();
  assert.match(await page.textContent('#panel-depannage'),/Réparer les dépendances PHP/);
  const download=page.waitForEvent('download');
  await page.getByText('Télécharger le rapport').click();
  const content=await readFile(await (await download).path(),'utf8');
  assert.match(content,/Dépendances PHP — À vérifier/);
  assert(!content.includes(state.id) && !content.includes('private'));
  await page.click('#rescue-vendor');
  await page.click('#action-confirm-cancel');
  assert.equal(actions.length,1);
  await mkdir('/tmp/jeehost-ui',{recursive:true});
  await page.screenshot({path:'/tmp/jeehost-ui/rescue.png',fullPage:true});
  await page.setViewportSize({width:375,height:840});
  await page.selectOption('#rescue-backup',backup.revision);
  assert.equal(await page.locator('#rescue-backup test').count(),0);
  assert(await page.isDisabled('#rescue-restore'));
  await page.fill('#rescue-confirm','RESTAURER');
  assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
  await page.screenshot({path:'/tmp/jeehost-ui/rescue-mobile.png',fullPage:true});
  archiveAvailable=false;
  await page.locator('.rescue-restore').getByText('Actualiser').click();
  await page.waitForFunction(()=>!document.querySelector('#rescue-confirm') && document.querySelector('#rescue-backup')?.disabled);
  assert.equal(actions.length,1);
  archiveAvailable=true;
  await page.locator('.rescue-restore').getByText('Actualiser').click();
  await page.selectOption('#rescue-backup',backup.revision);
  assert.equal(await page.inputValue('#rescue-confirm'),'');
  await page.fill('#rescue-confirm','RESTAURER');
  await page.click('#rescue-restore');
  assert.match(await page.textContent('#action-confirm-message'),/backup-<test>/);
  await page.click('#action-confirm-submit');
  await page.waitForFunction(()=>document.querySelector('#rescue-confirm')?.value==='');
  assert.equal(actions[1].revision,backup.revision);
  assert.equal(actions[1].confirm,'RESTAURER');
  stopped=true;
  await page.waitForFunction(()=>document.querySelector('#rescue-safe')?.disabled && !document.querySelector('#rescue-cache')?.disabled);
  state.host_change={repair:{action:'core'}};
  await page.locator('#panel-depannage').getByText('Reprendre le retour arrière').waitFor();
  assert.deepEqual(errors,[]);
  console.log('Rescue UI: diagnosis, export, confirmation, stopped Core, rollback and mobile passed.');
} finally { await browser.close();server.close(); }
