import type {session} from './composables/session';

declare global {
  const Terminal: typeof import('@xterm/xterm').Terminal;
  const FitAddon: {FitAddon: typeof import('@xterm/addon-fit').FitAddon};
  interface Window {
    JeehostAuth: typeof session;
    JeehostConsole: {activate(tab: string, focus?: boolean): void};
  }
  interface WindowEventMap {
    'jeehost-auth': CustomEvent<boolean>;
    'jeehost-theme': Event;
  }
}
export {};
