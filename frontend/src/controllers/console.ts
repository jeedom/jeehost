import {element as node} from './dom';
import {session} from '../composables/session';
import {post} from '../composables/api';
import {navigation} from '../composables/navigation';
import {confirmAction} from '../composables/feedback';

export function mountConsole() {
'use strict';
window.JeegoConsole = (() => {
  let terminal: import('@xterm/xterm').Terminal | null = null;
  let fit: import('@xterm/addon-fit').FitAddon | null = null;
  let observer: ResizeObserver | null = null;
  let socket: WebSocket | null = null;
  let opening = false, attempted = false, generation = 0;
  function status(text: string) { node('console-status').textContent = text; }
  function error(text: string) { node('console-error').textContent = text; node('console-error').hidden = !text; }
  function send(message: object) { if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify(message)); }
  function resize() {
    if (!terminal || node('panel-console').hidden || node('app-content').hidden) return;
    fit?.fit();
    send({type:'resize',cols:Math.max(2,Math.min(500,terminal.cols)),rows:Math.max(2,Math.min(200,terminal.rows))});
  }
  function createTerminal() {
    if (terminal) return;
    terminal = new Terminal({cursorBlink:true,scrollback:2000,fontSize:14,fontFamily:'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',theme:{background:'#111914',foreground:'#e1efe6',cursor:'#86d4a0'},allowProposedApi:false});
    fit = new FitAddon.FitAddon(); terminal.loadAddon(fit);terminal.open(node('terminal'));
    terminal.onData(data => { for(let i=0;i<data.length;){let end=Math.min(data.length,i+1024);const last=data.charCodeAt(end-1);if(last>=0xD800&&last<=0xDBFF&&end<data.length)end++;send({type:'input',data:data.slice(i,end)});i=end;} });
    observer=new ResizeObserver(resize);observer.observe(node('terminal'));
  }
  function disconnect(clear = false) {
    generation++; const previous=socket;socket=null;opening=false;
    previous?.close(1000,'Déconnexion');
    if (clear && terminal) { observer?.disconnect();observer=null;terminal.dispose(); terminal=null;fit=null;node('terminal').replaceChildren(); }
    node('console-disconnect').disabled=true;node('console-connect').disabled=false;
    status('Déconnectée');
  }
  async function connect(focus = true) {
    if (!session.authenticated || opening || socket) return;
    attempted=true;opening=true;const current=++generation;
    node('console-connect').disabled=true;error('');status('Connexion…');
    try {
      createTerminal();resize();
      const ticket = await post<{ticket: string}>('/api/v1/console/ticket');
      if (current!==generation || !session.authenticated) return;
      const url=new URL('/api/v1/console/ws',location.href);url.protocol=location.protocol === 'https:' ? 'wss:' : 'ws:';
      const connection=new WebSocket(url,['jeego-console',ticket.ticket]);connection.binaryType='arraybuffer';socket=connection;
      connection.onopen=()=>{ if (current!==generation){connection.close();return;}opening=false;node('console-disconnect').disabled=false;status('Connectée · root');terminal!.reset();resize();if(focus)terminal!.focus(); };
      connection.onmessage=event=>{
        if (current!==generation || !terminal) return;
        const output=event.data instanceof ArrayBuffer ? new Uint8Array(event.data) : event.data;
        terminal.write(output,()=>{if(current===generation)send({type:'ack'});});
      };
      connection.onclose=()=>{ if(current!==generation)return;socket=null;opening=false;node('console-disconnect').disabled=true;node('console-connect').disabled=false;status('Déconnectée'); };
      connection.onerror=()=>{ if(current===generation)error('Connexion au terminal impossible. Cliquez sur Connecter pour réessayer.'); };
    } catch (caught) { const failure = caught as Error & {status?: number; code?: string};
      if(current!==generation)return;opening=false;node('console-connect').disabled=false;status('Déconnectée');error(failure.message);
    }
  }
  function activate(tab: string,focus = true) {
    if (tab!=='console'||!session.authenticated) return;
    if(!attempted)connect(focus);else {resize();if(focus)terminal?.focus();}
  }
  node('console-connect').addEventListener('click',()=>connect());
  node('console-disconnect').addEventListener('click',()=>disconnect());
  node('console-fullscreen').addEventListener('click',async()=>{
    try { if(document.fullscreenElement)await document.exitFullscreen();else await node('console-panel').requestFullscreen(); }
    catch { error('Le plein écran n’est pas disponible dans ce navigateur.'); }
    resize();
  });
  window.addEventListener('resize',resize);document.addEventListener('fullscreenchange',resize);
  window.addEventListener('pagehide',()=>disconnect(true));
  window.addEventListener('jeego-auth',event=>{if(!event.detail){disconnect(true);attempted=false;}else activate(navigation.active.value);});
  session.ready.then(()=>activate(navigation.active.value));
  return {activate};
})();

}
