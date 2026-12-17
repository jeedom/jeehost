import {session} from './session';
import {fetchJSON, HTTPError} from './http';
import type {TasksTask} from '../types/api';

export async function request<T>(path: string, options?: RequestInit): Promise<T> {
  try {
    return await fetchJSON<T>(path, {signal: AbortSignal.timeout(8000), ...options});
  } catch (error) {
    if (error instanceof HTTPError && error.status === 401) session.lock('Session expirée. Reconnectez-vous.');
    throw error;
  }
}
function waitForActionRetry(signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    const cleanup = () => { clearTimeout(timer); signal.removeEventListener('abort', abort); };
    const abort = () => { cleanup(); reject(signal.reason); };
    const timer = setTimeout(() => { cleanup(); resolve(); }, 3000);
    signal.addEventListener('abort', abort, {once:true});
    if (signal.aborted) abort();
  });
}
export async function post<T = TasksTask>(path: string, body: object = {}, options: RequestInit = {}): Promise<T> {
  const controller = new AbortController();
  const signal = options.signal ? AbortSignal.any([controller.signal, options.signal]) : controller.signal;
  const sessionChanged = () => controller.abort(new DOMException('Session modifiée ; action annulée.', 'AbortError'));
  // Freeze the confirmed input and cancel pending retries on logout/relogin.
  const payload = JSON.stringify(body);
  window.addEventListener('jeehost-auth', sessionChanged);
  try {
    for (let attempt = 0; ; attempt++) {
      signal.throwIfAborted();
      if (!session.authenticated) throw new DOMException('Session fermée ; action annulée.', 'AbortError');
      const csrf = (await request<{csrf_token: string}>('/api/v1/session', {signal:AbortSignal.any([signal, AbortSignal.timeout(8000)])})).csrf_token;
      signal.throwIfAborted();
      try {
        return await request<T>(path, {method:'POST', headers:{'Content-Type':'application/json','X-Jeehost-CSRF':csrf}, body:payload, ...options,
          signal:options.signal ? signal : AbortSignal.any([signal, AbortSignal.timeout(8000)])});
      } catch (error) {
        if (!(error instanceof HTTPError) || error.status !== 409 || error.code !== 'operation_busy' || attempt >= 2) throw error;
        await waitForActionRetry(signal);
      }
    }
  } finally {
    window.removeEventListener('jeehost-auth', sessionChanged);
  }
}
