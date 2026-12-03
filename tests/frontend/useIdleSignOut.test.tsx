import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { idleRemainingMs, IDLE_ACTIVITY_KEY, useIdleSignOut } from '@frontend/hooks/useIdleSignOut';

const KEY = `${IDLE_ACTIVITY_KEY}:owner`;
const MIN = 60_000;

describe('idleRemainingMs', () => {
  it('counts down from the last activity and treats a future stamp as now', () => {
    expect(idleRemainingMs(1000, 1000 + 5 * MIN, 30)).toBe(25 * MIN);
    expect(idleRemainingMs(1000, 1000 + 30 * MIN, 30)).toBe(0);
    // Clock moved backwards: a stamp in the future must not extend the deadline.
    expect(idleRemainingMs(1000 + 99 * MIN, 1000, 30)).toBe(30 * MIN);
  });
});

describe('useIdleSignOut', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-01-01T00:00:00Z'));
    localStorage.clear();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  const mount = (onIdle: () => void, minutes = 10, enabled = true) =>
    renderHook((props: { minutes: number; enabled: boolean }) => useIdleSignOut({ ...props, owner: 'owner', onIdle }), {
      initialProps: { minutes, enabled },
    });

  it('signs out exactly after the idle interval with no activity', () => {
    const onIdle = vi.fn();
    mount(onIdle, 10);
    act(() => { vi.advanceTimersByTime(10 * MIN - 1000); });
    expect(onIdle).not.toHaveBeenCalled();
    act(() => { vi.advanceTimersByTime(2000); });
    expect(onIdle).toHaveBeenCalledTimes(1);
    act(() => { vi.advanceTimersByTime(60 * MIN); });
    expect(onIdle).toHaveBeenCalledTimes(1);
  });

  it('signing in again after an idle sign-out starts a fresh window instead of re-expiring', () => {
    const onIdle = vi.fn();
    const first = mount(onIdle, 10);
    act(() => { vi.advanceTimersByTime(11 * MIN); });
    expect(onIdle).toHaveBeenCalledTimes(1);
    // The app drops auth, which disables the hook; later the user signs in again.
    first.rerender({ minutes: 10, enabled: false });
    expect(localStorage.getItem(KEY)).toBeNull();
    act(() => { vi.advanceTimersByTime(3 * 60 * MIN); });
    first.rerender({ minutes: 10, enabled: true });
    act(() => { vi.advanceTimersByTime(9 * MIN); });
    expect(onIdle).toHaveBeenCalledTimes(1);
    act(() => { vi.advanceTimersByTime(2 * MIN); });
    expect(onIdle).toHaveBeenCalledTimes(2);
  });

  it('human input defers sign-out; output-like events and timers do not', () => {
    const onIdle = vi.fn();
    mount(onIdle, 10);
    act(() => { vi.advanceTimersByTime(9 * MIN); });
    act(() => { window.dispatchEvent(new KeyboardEvent('keydown', { key: 'a' })); });
    act(() => { vi.advanceTimersByTime(9 * MIN); });
    expect(onIdle).not.toHaveBeenCalled();
    // Events that are not human input (e.g. a message or custom output event) never count.
    act(() => { window.dispatchEvent(new Event('message')); window.dispatchEvent(new CustomEvent('terminal-output')); });
    act(() => { vi.advanceTimersByTime(2 * MIN); });
    expect(onIdle).toHaveBeenCalledTimes(1);
  });

  it('activity in another tab of the same owner defers this tab', () => {
    const onIdle = vi.fn();
    mount(onIdle, 10);
    act(() => { vi.advanceTimersByTime(9 * MIN); });
    // Another tab records activity and the storage event reaches this one.
    act(() => {
      localStorage.setItem(KEY, String(Date.now()));
      window.dispatchEvent(new StorageEvent('storage', { key: KEY }));
    });
    act(() => { vi.advanceTimersByTime(9 * MIN); });
    expect(onIdle).not.toHaveBeenCalled();
    act(() => { vi.advanceTimersByTime(2 * MIN); });
    expect(onIdle).toHaveBeenCalledTimes(1);
  });

  it('a late-firing timer (background throttling) still signs out from wall-clock time', () => {
    const onIdle = vi.fn();
    mount(onIdle, 10);
    // The tab was suspended: the clock jumps past the deadline before any timer runs.
    act(() => { vi.setSystemTime(Date.now() + 3 * 60 * MIN); window.dispatchEvent(new Event('focus')); });
    expect(onIdle).toHaveBeenCalledTimes(1);
  });

  it('does nothing when disabled, Never (0) or invalid', () => {
    for (const [minutes, enabled] of [[0, true], [-5, true], [1.5, true], [10, false]] as const) {
      const onIdle = vi.fn();
      const { unmount } = mount(onIdle, minutes, enabled);
      act(() => { vi.advanceTimersByTime(24 * 60 * MIN); });
      expect(onIdle).not.toHaveBeenCalled();
      unmount();
    }
  });

  it('applies a changed duration and cleans up timers and listeners on unmount', () => {
    const onIdle = vi.fn();
    const add = vi.spyOn(window, 'addEventListener');
    const remove = vi.spyOn(window, 'removeEventListener');
    const { rerender, unmount } = mount(onIdle, 60);
    act(() => { vi.advanceTimersByTime(20 * MIN); });
    rerender({ minutes: 10, enabled: true });
    expect(onIdle).toHaveBeenCalledTimes(1);
    rerender({ minutes: 0, enabled: true });
    unmount();
    expect(vi.getTimerCount()).toBe(0);
    const added = add.mock.calls.map(call => call[0]).filter(name => ['keydown', 'pointerdown', 'storage'].includes(String(name)));
    const removed = remove.mock.calls.map(call => call[0]);
    for (const name of added) expect(removed).toContain(name);
  });

  it('survives blocked storage', () => {
    const onIdle = vi.fn();
    const get = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('blocked'); });
    const set = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('blocked'); });
    mount(onIdle, 10);
    act(() => { vi.advanceTimersByTime(11 * MIN); });
    expect(onIdle).toHaveBeenCalledTimes(1);
    get.mockRestore();
    set.mockRestore();
  });
});
