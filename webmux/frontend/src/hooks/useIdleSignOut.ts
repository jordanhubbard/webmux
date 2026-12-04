import { useEffect, useRef } from 'react';

// Browser idle sign-out. This only decides when this browser drops its login
// token; it never touches terminal, agent or recovery state, which live on the
// server, and it does not change the login token's own lifetime.
export const IDLE_ACTIVITY_KEY = 'webmux_last_activity';
export const IDLE_NOTICE_KEY = 'webmux_idle_signout';
// Human input only. Terminal output, polling and timers are deliberately absent.
export const ACTIVITY_EVENTS = ['pointerdown', 'pointermove', 'keydown', 'wheel', 'touchstart'] as const;
const WRITE_THROTTLE_MS = 1000;
const MAX_TIMER_MS = 2 ** 31 - 1;

// Milliseconds until sign-out. A last-activity time in the future (the clock
// moved backwards) is treated as "now" so a skewed clock cannot defer sign-out.
export function idleRemainingMs(lastActivity: number, now: number, minutes: number): number {
  const last = Math.min(lastActivity, now);
  return last + minutes * 60_000 - now;
}

function readActivity(key: string): number | null {
  try {
    const value = Number(localStorage.getItem(key));
    return Number.isFinite(value) && value > 0 && value <= Date.now() ? value : null;
  } catch {
    return null;
  }
}

function writeActivity(key: string, value: number): void {
  try {
    localStorage.setItem(key, String(value));
  } catch {
    // Storage can be blocked; this tab still tracks its own activity.
  }
}

interface IdleOptions {
  enabled: boolean;
  minutes: number;
  owner: string | null;
  onIdle: () => void;
}

// Signs out after `minutes` of no human input in ANY tab of the same owner:
// activity is shared through localStorage, so a background tab cannot sign out
// an active one. The deadline is recomputed from wall-clock time at every check,
// so deferred or throttled timers and clock jumps cannot extend it.
export function useIdleSignOut({ enabled, minutes, owner, onIdle }: IdleOptions): void {
  const onIdleRef = useRef(onIdle);
  onIdleRef.current = onIdle;

  useEffect(() => {
    if (!enabled || !Number.isInteger(minutes) || minutes < 0 || minutes > 10080) return;
    const key = `${IDLE_ACTIVITY_KEY}:${owner ?? ''}`;
    let last = readActivity(key) ?? Date.now();
    let lastWrite = 0;
    let timer: number | undefined;
    let done = false;

    const schedule = () => {
      window.clearTimeout(timer);
      if (minutes === 0 || done) return;
      const shared = readActivity(key);
      if (shared !== null && shared > last) last = shared;
      const remaining = idleRemainingMs(last, Date.now(), minutes);
      if (remaining <= 0) {
        if (!done) {
          done = true;
          onIdleRef.current();
        }
        return;
      }
      timer = window.setTimeout(schedule, Math.min(remaining, MAX_TIMER_MS));
    };
    const activity = () => {
      const now = Date.now();
      // A suspended tab must enforce its elapsed deadline before accepting input.
      schedule();
      if (done || now - lastWrite < WRITE_THROTTLE_MS) return;
      lastWrite = now;
      last = now;
      writeActivity(key, now);
    };
    const visible = () => {
      if (document.visibilityState === 'visible') schedule();
    };
    const storage = (event: StorageEvent) => {
      if (event.key === key) schedule();
    };

    writeActivity(key, last);
    schedule();
    for (const name of ACTIVITY_EVENTS) window.addEventListener(name, activity, { capture: true, passive: true });
    window.addEventListener('storage', storage);
    document.addEventListener('visibilitychange', visible);
    window.addEventListener('focus', schedule);
    return () => {
      done = true;
      window.clearTimeout(timer);
      for (const name of ACTIVITY_EVENTS) window.removeEventListener(name, activity, { capture: true });
      window.removeEventListener('storage', storage);
      document.removeEventListener('visibilitychange', visible);
      window.removeEventListener('focus', schedule);
    };
  }, [enabled, minutes, owner]);

  // Signing out (idle or manual) ends this activity window: a stale stamp would
  // make the next sign-in look idle already. Changing the duration keeps the
  // stamp, and a page reload does not run this, so a reloaded stale session is
  // still signed out.
  useEffect(() => {
    if (!enabled) return;
    const key = `${IDLE_ACTIVITY_KEY}:${owner ?? ''}`;
    return () => {
      try { localStorage.removeItem(key); } catch { /* storage may be blocked */ }
    };
  }, [enabled, owner]);
}
