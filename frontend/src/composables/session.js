import {nextTick, reactive} from 'vue';

let resolveReady, expiryTimer, initialized = false;
const ready = new Promise(resolve => { resolveReady = resolve; });
export const session = reactive({
  authenticated: false, restricted: false, csrf: '', generation: 0, ready,
  password: '', error: '', message: '', loggingIn: false, loggingOut: false,
  recoveryAvailable: false, sshKeysAvailable: false,
  lock, call, copySecret
});
window.JeegoAuth = session;
export const passwordState = reactive({current: '', password: '', confirmation: '', error: '', busy: false});
function dispatch() {
  window.dispatchEvent(new CustomEvent('jeego-auth', {detail: session.authenticated}));
}
export function lock(message = '') {
  clearTimeout(expiryTimer);
  session.authenticated = false; session.restricted = false; session.csrf = ''; session.generation++;
  session.password = ''; session.message = message; session.error = '';
  clearPasswordForm();
  for (const dialog of document.querySelectorAll('dialog[open]')) dialog.close();
  for (const input of document.querySelectorAll('input[type="password"], #password-value')) input.value = '';
  dispatch();
}
async function accept(data) {
  session.recoveryAvailable = !!data.recovery_available;
  session.sshKeysAvailable = !!data.ssh_keys_available;
  if (!data.authenticated) { lock(); return; }
  session.restricted = !!data.must_change_password;
  session.authenticated = !session.restricted;
  session.csrf = data.csrf_token; session.generation++;
  session.error = ''; session.message = '';
  clearTimeout(expiryTimer);
  if (data.expires_at) expiryTimer = setTimeout(() => lock('Session expirée. Reconnectez-vous.'), Math.max(0, new Date(data.expires_at).getTime() - Date.now()));
  // Visibility is committed before native canvas/console workflows can start.
  await nextTick();
  dispatch();
  if (session.restricted) openPassword();
  if (session.authenticated) certificateInfo();
}
export async function call(path, body, headers = {}) {
  const response = await fetch(path, {
    method: body === undefined ? 'GET' : 'POST', cache: 'no-store', signal: AbortSignal.timeout(20000),
    headers: {...(body === undefined ? {} : {'Content-Type': 'application/json', 'X-Jeego-CSRF': session.csrf}), ...headers},
    body: body === undefined ? undefined : JSON.stringify(body)
  });
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || 'Requête impossible');
  return data;
}
export async function initializeSession() {
  if (initialized) return;
  initialized = true;
  try { await accept(await call('/api/v1/session')); }
  catch { lock(); session.error = 'Connexion à Jeego impossible. Réessayez.'; }
  resolveReady(session.authenticated);
}
export async function login() {
  if (session.loggingIn) return;
  session.loggingIn = true; session.error = '';
  try { await accept(await call('/api/v1/auth/login', {username: 'root', password: session.password})); }
  catch (error) { session.error = error.message; }
  finally { session.password = ''; session.loggingIn = false; }
}
export async function logout() {
  if (session.loggingOut) return;
  session.loggingOut = true;
  try { await call('/api/v1/auth/logout', {}); lock('Vous êtes déconnecté.'); }
  catch (error) {
    const node = document.getElementById('error');
    node.textContent = 'Déconnexion impossible : ' + error.message; node.hidden = false;
  } finally { session.loggingOut = false; }
}
export function clearPasswordForm() {
  passwordState.current = ''; passwordState.password = ''; passwordState.confirmation = ''; passwordState.error = '';
}
export function openPassword() {
  clearPasswordForm();
  const dialog = document.getElementById('root-password-dialog');
  if (!dialog.open) dialog.showModal();
}
export function closePassword() {
  if (!passwordState.busy) document.getElementById('root-password-dialog').close();
}
export async function changePassword() {
  if (passwordState.busy) return;
  passwordState.error = '';
  if (passwordState.password !== passwordState.confirmation) {
    passwordState.error = 'Les deux nouveaux mots de passe ne correspondent pas.'; return;
  }
  passwordState.busy = true;
  try {
    await call('/api/v1/auth/password', {current: passwordState.current, password: passwordState.password, confirmation: passwordState.confirmation});
    lock('Mot de passe root modifié. Reconnectez-vous avec le nouveau mot de passe.');
  } catch (error) {
    passwordState.error = error.message;
  } finally {
    passwordState.current = ''; passwordState.password = ''; passwordState.confirmation = ''; passwordState.busy = false;
  }
}
async function certificateInfo() {
  const generation = session.generation;
  try {
    const info = await call('/api/v1/tls');
    if (!session.authenticated || generation !== session.generation) return;
    document.getElementById('tls-fingerprint').textContent = info.fingerprint;
    document.getElementById('tls-kind').textContent = info.custom ? 'Certificat personnel' : 'Autorité locale propre à cette box';
    document.getElementById('tls-download').textContent = info.custom ? 'Télécharger le certificat' : 'Télécharger le certificat de confiance';
  } catch { document.getElementById('tls-fingerprint').textContent = 'Indisponible'; }
}
// Copy synchronously in the original user gesture, including on Safari. A
// resolved async fallback must never update an already-cleared secret.
export function copySecret(field, button) {
  const value = field.value;
  if (!value || button.disabled) return Promise.resolve(false);
  button.disabled = true;
  function select() { field.focus({preventScroll: true}); field.select(); field.setSelectionRange(0, value.length); }
  function finish(copied) {
    if (field.value === value) {
      if (!copied) select();
      button.textContent = copied ? 'Copié' : 'Copie impossible : copiez le texte';
    }
    button.disabled = false;
    return copied;
  }
  select();
  try { if (document.execCommand?.('copy')) return Promise.resolve(finish(true)); } catch { /* Try the modern API in the same click. */ }
  try {
    if (navigator.clipboard?.writeText) return Promise.resolve(navigator.clipboard.writeText(value)).then(() => finish(true), () => finish(false));
  } catch { /* Manual selection remains available. */ }
  return Promise.resolve(finish(false));
}
