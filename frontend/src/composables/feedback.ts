import {ref, shallowRef} from 'vue';

export const confirmation = shallowRef<{message: string; trigger: Element | null} | null>(null);
export const toasts = ref<{id: number; message: string}[]>([]);
let complete: ((accepted: boolean) => void) | null = null;
let sequence = 0;
export function confirmAction(message: string): Promise<boolean> {
  // Only one operation can be confirmed. Superseded/session-invalidated
  // confirmations always cancel instead of authorizing a stale request.
  finishConfirmation(false);
  return new Promise<boolean>(resolve => {
    complete = resolve;
    confirmation.value = {message: String(message), trigger: document.activeElement};
  });
}
export function finishConfirmation(accepted: boolean) {
  const resolve = complete;
  complete = null;
  confirmation.value = null;
  resolve?.(accepted);
}
export function dismissToast(id: number) { toasts.value = toasts.value.filter(item => item.id !== id); }
export function notify(message: string) {
  const id = ++sequence;
  toasts.value = [...toasts.value.slice(-2), {id, message}];
  setTimeout(() => dismissToast(id), 4000);
}
window.addEventListener('jeehost-auth', () => { finishConfirmation(false); toasts.value = []; });
window.addEventListener('pagehide', () => finishConfirmation(false));
