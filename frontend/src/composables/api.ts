import {session} from './session';

export async function request<T>(path: string, options?: RequestInit): Promise<T> {
  const response = await fetch(path, { cache: 'no-store', signal: AbortSignal.timeout(8000), ...options });
  const body = await response.json();
  if (response.status === 401) session.lock('Session expirée. Reconnectez-vous.');
  if (!response.ok) throw Object.assign(new Error(body.error || 'Requête impossible'), {status:response.status, code:body.code});
  return body;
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
export async function post<T = import('../types/api').TasksTask>(path: string, body: object = {}, options: RequestInit = {}): Promise<T> {
  const controller = new AbortController();
  const signal = options.signal ? AbortSignal.any([controller.signal, options.signal]) : controller.signal;
  const sessionChanged = () => controller.abort(new DOMException('Session modifiée ; action annulée.', 'AbortError'));
  // Freeze the confirmed input and cancel pending retries on logout/relogin.
  const payload = JSON.stringify(body);
  window.addEventListener('jeego-auth', sessionChanged);
  try {
    for (let attempt = 0; ; attempt++) {
      signal.throwIfAborted();
      if (!session.authenticated) throw new DOMException('Session fermée ; action annulée.', 'AbortError');
      const csrf = (await request<{csrf_token: string}>('/api/v1/session', {signal:AbortSignal.any([signal, AbortSignal.timeout(8000)])})).csrf_token;
      signal.throwIfAborted();
      try {
        return await request<T>(path, {method:'POST', headers:{'Content-Type':'application/json','X-Jeego-CSRF':csrf}, body:payload, ...options,
          signal:options.signal ? signal : AbortSignal.any([signal, AbortSignal.timeout(8000)])});
      } catch (caught) { const error = caught as Error & {status?: number; code?: string};
        if (error.status !== 409 || error.code !== 'operation_busy' || attempt >= 2) throw error;
        await waitForActionRetry(signal);
      }
    }
  } finally {
    window.removeEventListener('jeego-auth', sessionChanged);
  }
}
