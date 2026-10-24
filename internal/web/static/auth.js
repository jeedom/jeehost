'use strict';
// The only browser credential is the HttpOnly session cookie. Password fields are
// cleared after every submission and never enter web storage or the app history.
window.JeegoAuth = (() => {
  const node = id => document.getElementById(id);
  const state = {authenticated:false, restricted:false, csrf:'', generation:0, ready:null};
  let expiryTimer;
  function message(id,text) { node(id).textContent = text; node(id).hidden = !text; }
  function lock(text = '') {
    clearTimeout(expiryTimer);
    state.authenticated = false; state.restricted = false; state.csrf = ''; state.generation++;
    node('factory-panel').hidden = true;
    node('app-content').hidden = true; node('session-actions').hidden = true; node('login-panel').hidden = false;
    for (const dialog of document.querySelectorAll('dialog[open]')) dialog.close();
    for (const input of document.querySelectorAll('input[type="password"], #password-value')) input.value = '';
    message('login-message',text);
    window.dispatchEvent(new CustomEvent('jeego-auth',{detail:false}));
  }
  function accept(session) {
    node('login-forgot').hidden = !session.recovery_available;
    if (!session.authenticated) { lock(); return; }
    state.restricted = !!session.must_change_password;
    state.authenticated = !state.restricted; state.csrf = session.csrf_token; state.generation++;
    node('factory-panel').hidden = !state.restricted;
    node('app-content').hidden = state.restricted; node('session-actions').hidden = false; node('login-panel').hidden = true;
    node('ssh-keys-open').hidden = state.restricted || !session.ssh_keys_available;
    message('login-error',''); message('login-message','');
    clearTimeout(expiryTimer);
    if (session.expires_at) expiryTimer = setTimeout(() => lock('Session expirée. Reconnectez-vous.'),Math.max(0,new Date(session.expires_at).getTime() - Date.now()));
    window.dispatchEvent(new CustomEvent('jeego-auth',{detail:state.authenticated}));
    if (state.restricted) openPassword();
  }
  async function call(path,body,headers = {}) {
    const response = await fetch(path,{method:body === undefined ? 'GET' : 'POST',cache:'no-store',signal:AbortSignal.timeout(20000),headers:{...(body === undefined ? {} : {'Content-Type':'application/json','X-Jeego-CSRF':state.csrf}),...headers},body:body === undefined ? undefined : JSON.stringify(body)});
    const data = await response.json();
    if (!response.ok) throw new Error(data.error || 'Requête impossible');
    return data;
  }
  state.ready = (async () => {
    try { accept(await call('/api/v1/session')); }
    catch { lock(); message('login-error','Connexion à Jeego impossible. Réessayez.'); }
    return state.authenticated;
  })();
  node('login-form').addEventListener('submit',async event => {
    event.preventDefault(); const button = node('login-submit'); button.disabled = true; message('login-error','');
    try { accept(await call('/api/v1/auth/login',{username:'root',password:node('login-password').value})); }
    catch (error) { message('login-error',error.message); }
    finally { node('login-password').value = ''; button.disabled = false; }
  });
  node('logout').addEventListener('click',async () => {
    node('logout').disabled = true;
    try { await call('/api/v1/auth/logout',{}); lock('Vous êtes déconnecté.'); }
    catch (error) { message('error','Déconnexion impossible : ' + error.message); }
    finally { node('logout').disabled = false; }
  });
  const passwordDialog = node('root-password-dialog');
  function openPassword() {
    node('root-password-form').reset();message('root-password-error','');
    node('root-password-title').textContent = state.restricted ? 'Remplacer le mot de passe usine' : 'Modifier le mot de passe root';
    if (!passwordDialog.open) passwordDialog.showModal();
  }
  node('root-password-open').addEventListener('click',openPassword);
  node('factory-password-open').addEventListener('click',openPassword);
  node('root-password-cancel').addEventListener('click',() => passwordDialog.close());
  passwordDialog.addEventListener('close',() => node('root-password-form').reset());
  passwordDialog.addEventListener('cancel',event => { if (node('root-password-submit').disabled) event.preventDefault(); });
  node('root-password-form').addEventListener('submit',async event => {
    event.preventDefault(); message('root-password-error','');
    if (node('root-password-new').value !== node('root-password-confirm').value) { message('root-password-error','Les deux nouveaux mots de passe ne correspondent pas.');return; }
    node('root-password-submit').disabled = true;node('root-password-cancel').disabled = true;
    try {
      await call('/api/v1/auth/password',{current:node('root-password-current').value,password:node('root-password-new').value,confirmation:node('root-password-confirm').value});
      lock('Mot de passe root modifié. Reconnectez-vous avec le nouveau mot de passe.');
    } catch (error) { message('root-password-error',error.message); }
    finally { node('root-password-form').reset();node('root-password-submit').disabled = false;node('root-password-cancel').disabled = false; }
  });
  async function certificateInfo() {
    if (!state.authenticated) return;
    try {
      const info = await call('/api/v1/tls');
      node('tls-fingerprint').textContent = info.fingerprint;
      node('tls-kind').textContent = info.custom ? 'Certificat personnel' : 'Autorité locale propre à cette box';
      node('tls-download').textContent = info.custom ? 'Télécharger le certificat' : 'Télécharger le certificat de confiance';
    } catch { node('tls-fingerprint').textContent = 'Indisponible'; }
  }
  // Keep copying inside the original click. Safari may expose writeText while
  // rejecting it, and an asynchronous rejection can lose the user gesture needed
  // by the selection-based copy. Try that synchronous path before the modern API.
  function copySecret(field, button) {
    const value = field.value;
    if (!value || button.disabled) return Promise.resolve(false);
    button.disabled = true;
    function select() {
      field.focus({preventScroll:true}); field.select();
      field.setSelectionRange(0,value.length);
    }
    function finish(copied) {
      if (field.value === value) {
        if (!copied) select();
        button.textContent = copied ? 'Copié' : 'Copie impossible : copiez le texte';
      }
      button.disabled = false;
      return copied;
    }
    select();
    try { if (document.execCommand?.('copy')) return Promise.resolve(finish(true)); }
    catch { /* Continue while the click's user activation is still available. */ }
    try {
      if (navigator.clipboard?.writeText) {
        return Promise.resolve(navigator.clipboard.writeText(value)).then(() => finish(true), () => finish(false));
      }
    } catch { /* A browser policy can also reject synchronously. */ }
    return Promise.resolve(finish(false));
  }
  window.addEventListener('jeego-auth',event => { if (event.detail) certificateInfo(); });
  return Object.assign(state,{lock,call,copySecret});
})();
