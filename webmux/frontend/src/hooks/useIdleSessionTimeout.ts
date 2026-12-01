import { useEffect, useRef } from 'react';

// Browser convenience timeout. It neither refreshes authentication nor controls
// a terminal/process lifetime; the server's token/account checks remain in force.
export function useIdleSessionTimeout(minutes: number, owner: string | null, onTimeout: () => void): void {
  const activity = useRef({ key: '', at: 0 });
  useEffect(() => {
    if (!owner) { activity.current = { key: '', at: 0 }; return; }
    if (!Number.isInteger(minutes) || minutes < 0 || minutes > 10080) return;
    const key = `webmux:idle-activity:${encodeURIComponent(owner)}`;
    const duration = minutes * 60_000;
    let timer: number;
    let retired = false;
    const readActivity = () => {
      try {
        const at = Number(localStorage.getItem(key));
        if (Number.isFinite(at) && at > activity.current.at && at <= Date.now()) activity.current.at = at;
      } catch { /* Local activity still works if storage is unavailable. */ }
      if (activity.current.at > Date.now()) activity.current.at = Date.now();
    };
    const check = () => {
      window.clearTimeout(timer);
      if (retired || minutes === 0) return;
      readActivity();
      const remaining = activity.current.at + duration - Date.now();
      if (remaining <= 0) { retired = true; onTimeout(); return; }
      timer = window.setTimeout(check, remaining);
    };
    const interact = () => {
      if (retired) return;
      // A delayed/background timer must expire before a new event can revive it.
      readActivity();
      if (duration > 0 && Date.now() - activity.current.at >= duration) { check(); return; }
      activity.current.at = Date.now();
      try { localStorage.setItem(key, String(activity.current.at)); } catch { /* Keep the local timer. */ }
      check();
    };
    if (activity.current.key !== key) {
      // Opening an authenticated window is activity; changing the duration is not.
      activity.current = { key, at: Date.now() };
      try { localStorage.setItem(key, String(activity.current.at)); } catch { /* Keep the local timer. */ }
    }
    const storage = (event: StorageEvent) => { if (event.key === key) check(); };
    const events = ['pointerdown', 'keydown', 'wheel', 'touchstart'] as const;
    events.forEach(event => window.addEventListener(event, interact, { passive: true, capture: true }));
    window.addEventListener('storage', storage);
    document.addEventListener('visibilitychange', check);
    check();
    return () => {
      retired = true;
      window.clearTimeout(timer);
      events.forEach(event => window.removeEventListener(event, interact, true));
      window.removeEventListener('storage', storage);
      document.removeEventListener('visibilitychange', check);
    };
  }, [minutes, owner, onTimeout]);
}
