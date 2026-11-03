import {ref, shallowRef} from 'vue';

export const confirmation = shallowRef(null);
export const toasts = ref([]);
let complete, sequence = 0;
export function confirmAction(message) {
  // Only one operation can be confirmed. Superseded/session-invalidated
  // confirmations always cancel instead of authorizing a stale request.
  finishConfirmation(false);
  return new Promise(resolve => {
    complete = resolve;
    confirmation.value = {message: String(message), trigger: document.activeElement};
  });
}
export function finishConfirmation(accepted) {
  const resolve = complete;
  complete = null;
  confirmation.value = null;
  resolve?.(accepted);
}
export function dismissToast(id) { toasts.value = toasts.value.filter(item => item.id !== id); }
export function notify(message) {
  const id = ++sequence;
  toasts.value = [...toasts.value.slice(-2), {id, message}];
  setTimeout(() => dismissToast(id), 4000);
}
window.addEventListener('jeego-auth', () => { finishConfirmation(false); toasts.value = []; });
window.addEventListener('pagehide', () => finishConfirmation(false));
