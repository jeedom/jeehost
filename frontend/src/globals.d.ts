import type {session} from './composables/session';

declare global {
  const Terminal: typeof import('@xterm/xterm').Terminal;
  const FitAddon: {FitAddon: typeof import('@xterm/addon-fit').FitAddon};
  interface Window {
    JeegoAuth: typeof session;
    JeegoConsole: {activate(tab: string, focus?: boolean): void};
  }
  interface WindowEventMap {
    'jeego-auth': CustomEvent<boolean>;
    'jeego-theme': Event;
  }
}
export {};
