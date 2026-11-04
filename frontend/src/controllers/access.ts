import {element as node} from './dom';
import type {AuthRecoveryStatus, SSHKey} from '../types/api';
import {session} from '../composables/session';
import {confirmAction} from '../composables/feedback';

export function mountAccess() {
'use strict';
(() => {
  const api = session.call;
  const message = (id: string, text: string) => {
    if (id === 'login-error') { session.error = text; return; }
    node(id).textContent = text; node(id).hidden = !text;
  };
  const recovery = node('root-recovery-dialog');
  let timer: ReturnType<typeof setTimeout> | undefined;
  let recoveryCSRF = '', recoveryGeneration = 0, finishing = false;
  function stopRecovery() { clearTimeout(timer); recoveryGeneration++; }
  async function pollRecovery(generation: number) {
    if (generation !== recoveryGeneration || !recovery.open) return;
    try {
      const status = await api<AuthRecoveryStatus>('/api/v1/auth/recovery/status');
      if (generation !== recoveryGeneration || !recovery.open) return;
      const remaining = Math.max(0,Math.ceil((new Date(status.expires_at).getTime()-Date.now())/1000));
      node('root-recovery-status').textContent = `En attente de l’appui · ${remaining} s`;
      if (status.approved) {
        finishing = true; node('root-recovery-close').disabled = true;
        node('root-recovery-status').textContent = 'Appui confirmé. Création du nouveau mot de passe…';
        const result = await api<{password: string}>('/api/v1/auth/recovery/finish',{}, {'X-Jeego-Recovery':recoveryCSRF});
        if (generation !== recoveryGeneration || !recovery.open) return;
        recoveryCSRF = '';
        node('root-recovery-wait').hidden = true; node('root-recovery-result').hidden = false;
        node('root-recovery-password').value = result.password; result.password = '';
        node('root-recovery-close').textContent = 'J’ai conservé le mot de passe';
        node('root-recovery-close').dataset.icon = 'check';
        node('root-recovery-password').focus(); node('root-recovery-password').select();
      } else timer = setTimeout(() => pollRecovery(generation),1000);
    } catch (caught) { const error = caught as Error & {status?: number; code?: string};
      if (generation === recoveryGeneration && recovery.open) message('root-recovery-error',error.message + (finishing ? ' Fermez puis relancez la récupération si nécessaire.' : ''));
    } finally { finishing = false; node('root-recovery-close').disabled = false; }
  }
  node('login-forgot').addEventListener('click',async () => {
    node('login-forgot').disabled = true; message('login-error','');
    try {
      const status = await api<AuthRecoveryStatus>('/api/v1/auth/recovery/start',{});
      stopRecovery(); recoveryCSRF = status.csrf_token || '';
      node('root-recovery-wait').hidden = false; node('root-recovery-result').hidden = true;
      node('root-recovery-password').value = ''; node('root-recovery-copy').textContent = 'Copier';
      node('root-recovery-close').textContent = 'Annuler'; node('root-recovery-close').dataset.icon = 'close'; message('root-recovery-error','');
      recovery.showModal(); pollRecovery(recoveryGeneration);
    } catch (caught) { const error = caught as Error & {status?: number; code?: string}; message('login-error',error.message); }
    finally { node('login-forgot').disabled = false; }
  });
  node('root-recovery-close').addEventListener('click',() => { if (!finishing) { node('root-recovery-password').value = ''; recovery.close(); } });
  recovery.addEventListener('cancel',event => { if (finishing) event.preventDefault(); else node('root-recovery-password').value = ''; });
  recovery.addEventListener('close',() => {
    const csrf = recoveryCSRF; recoveryCSRF = ''; stopRecovery();
    node('root-recovery-password').value = '';
    if (csrf) api('/api/v1/auth/recovery/cancel',{}, {'X-Jeego-Recovery':csrf}).catch(() => {});
    node('login-password').focus();
  });
  node('root-recovery-copy').addEventListener('click',() => session.copySecret(node('root-recovery-password'),node('root-recovery-copy')));

  const keysDialog = node('ssh-keys-dialog');
  let keysBusy = false, keysGeneration = 0;
  const downloads = new Set<string>();
  function keyMode() {
    const generate = node('ssh-key-mode').value === 'generate';
    node('ssh-key-import').hidden = generate; node('ssh-key-generate').hidden = !generate;
    node('ssh-key-public').required = !generate; node('ssh-key-passphrase').disabled = !generate;
    node('ssh-key-submit').textContent = generate ? 'Générer et télécharger' : 'Ajouter la clé publique';
    node('ssh-key-submit').dataset.icon = generate ? 'download' : 'plus';
  }
  function busy(value: boolean) {
    keysBusy = value;
    for (const button of keysDialog.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('button')) button.disabled = value;
    for (const field of keysDialog.querySelectorAll<HTMLInputElement | HTMLSelectElement | HTMLButtonElement | HTMLTextAreaElement>('input, select, textarea')) field.disabled = value;
    if (!value) keyMode();
  }
  async function loadKeys() {
    const generation = keysGeneration;
    const result = await api<{keys: SSHKey[]}>('/api/v1/ssh/keys');
    if (generation !== keysGeneration || !keysDialog.open || !session.authenticated) return;
    const rows: HTMLElement[] = [];
    for (const key of result.keys) {
      const row = document.createElement('div'); row.className = 'ssh-key-row';
      const title = document.createElement('strong'); title.textContent = key.name || 'Clé sans nom';
      const fingerprint = document.createElement('code'); fingerprint.textContent = key.fingerprint;
      const type = document.createElement('span'); type.className = 'hint'; type.textContent = key.type + (key.managed ? '' : ' · Gérée hors Jeego');
      row.append(title,fingerprint,type);
      if (key.managed) {
        const remove = document.createElement('button'); remove.type = 'button'; remove.className = 'secondary'; remove.dataset.icon = 'remove'; remove.textContent = 'Supprimer';
        remove.addEventListener('click',async () => {
          if (keysBusy) return;
          if (!node('ssh-key-current').value) { message('ssh-keys-error','Saisissez le mot de passe root actuel pour supprimer cette clé.'); node('ssh-key-current').focus(); return; }
          if (!await confirmAction(`Supprimer l’accès SSH « ${key.name} » ?`)) return;
          busy(true); message('ssh-keys-error',''); message('ssh-keys-message','');
          try {
            await api('/api/v1/ssh/keys/delete',{current:node('ssh-key-current').value,fingerprint:key.fingerprint});
            if (generation === keysGeneration && keysDialog.open) { await loadKeys(); message('ssh-keys-message','Clé supprimée.'); }
          } catch (caught) { const error = caught as Error & {status?: number; code?: string}; if (generation === keysGeneration && keysDialog.open) message('ssh-keys-error',error.message); }
          finally { node('ssh-key-current').value = ''; busy(false); }
        });
        remove.disabled = keysBusy; row.append(remove);
      }
      rows.push(row);
    }
    if (!rows.length) { const empty = document.createElement('p'); empty.className = 'hint'; empty.textContent = 'Aucune clé SSH autorisée.'; rows.push(empty); }
    node('ssh-keys-list').replaceChildren(...rows);
  }
  node('ssh-key-mode').addEventListener('change',keyMode);
  node('ssh-keys-open').addEventListener('click',async () => {
    keysGeneration++; node('ssh-keys-form').reset(); keyMode();
    message('ssh-keys-error',''); message('ssh-keys-message',''); node('ssh-keys-list').replaceChildren();
    keysDialog.showModal();
    try { await loadKeys(); } catch (caught) { const error = caught as Error & {status?: number; code?: string}; if (keysDialog.open) message('ssh-keys-error',error.message); }
  });
  node('ssh-keys-close').addEventListener('click',() => { if (!keysBusy) keysDialog.close(); });
  keysDialog.addEventListener('cancel',event => { if (keysBusy) event.preventDefault(); });
  keysDialog.addEventListener('close',() => { keysGeneration++; node('ssh-keys-form').reset(); node('ssh-keys-list').replaceChildren(); });
  node('ssh-keys-form').addEventListener('submit',async event => {
    event.preventDefault(); if (keysBusy) return;
    const generation = keysGeneration;
    const generate = node('ssh-key-mode').value === 'generate';
    const body: {current: string; name: string; passphrase?: string; public_key?: string} = {current:node('ssh-key-current').value,name:node('ssh-key-name').value};
    if (generate) body.passphrase = node('ssh-key-passphrase').value; else body.public_key = node('ssh-key-public').value;
    busy(true); message('ssh-keys-error',''); message('ssh-keys-message','');
    try {
      const result = await api<{private_key: string}>('/api/v1/ssh/keys'+(generate ? '/generate' : ''),body);
      if (generation !== keysGeneration || !keysDialog.open || !session.authenticated) { result.private_key = ''; return; }
      if (generate) {
        const url = URL.createObjectURL(new Blob([result.private_key],{type:'application/octet-stream'})); result.private_key = '';
        downloads.add(url);
        const link = document.createElement('a'); link.href = url; link.download = 'jeego-root-ed25519'; document.body.append(link); link.click(); link.remove();
        setTimeout(() => { URL.revokeObjectURL(url); downloads.delete(url); },10000);
      }
      await loadKeys(); message('ssh-keys-message',generate ? 'Clé ajoutée. Conservez le fichier privé téléchargé.' : 'Clé publique ajoutée.');
      node('ssh-key-public').value = ''; node('ssh-key-name').value = '';
    } catch (caught) { const error = caught as Error & {status?: number; code?: string}; if (generation === keysGeneration && keysDialog.open) message('ssh-keys-error',error.message); }
    finally { body.current = ''; body.passphrase = ''; node('ssh-key-current').value = ''; node('ssh-key-passphrase').value = ''; busy(false); }
  });
  function clearSecrets() {
    node('root-recovery-password').value = ''; node('ssh-keys-form').reset();
    for (const url of downloads) URL.revokeObjectURL(url); downloads.clear();
    keysGeneration++;
  }
  window.addEventListener('jeego-auth',event => { if (!event.detail) clearSecrets(); });
  window.addEventListener('pagehide',() => { clearSecrets(); stopRecovery(); });
})();

}
