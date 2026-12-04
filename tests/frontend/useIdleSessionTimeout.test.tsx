import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, renderHook } from '@testing-library/react';
import { useIdleSignOut } from '@frontend/hooks/useIdleSignOut';

describe('browser idle session timeout', () => {
  beforeEach(() => { vi.useFakeTimers(); vi.setSystemTime(new Date('2026-12-01T00:00:00Z')); localStorage.clear(); });
  afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); });
  it('Never and no-auth mode schedule no sign-out', () => {
    const expire = vi.fn();
    const { rerender } = renderHook(({ minutes, owner }) => useIdleSignOut({ minutes: minutes, owner: owner, enabled: owner !== null, onIdle: expire }), { initialProps: { minutes: 0, owner: 'owner' as string | null } });
    act(() => vi.advanceTimersByTime(24 * 60 * 60_000));
    rerender({ minutes: 1, owner: null });
    act(() => vi.advanceTimersByTime(60_000));
    expect(expire).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  });
  it('expires once at the configured boundary without session API effects', () => {
    const expire = vi.fn(); renderHook(() => useIdleSignOut({ minutes: 1, owner: 'owner', enabled: 'owner' !== null, onIdle: expire }));
    act(() => vi.advanceTimersByTime(59_999)); expect(expire).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(1)); expect(expire).toHaveBeenCalledTimes(1);
    act(() => { window.dispatchEvent(new Event('keydown')); vi.advanceTimersByTime(120_000); });
    expect(expire).toHaveBeenCalledTimes(1);
  });
  it('human interaction extends idle time, background output does not', () => {
    const expire = vi.fn(); renderHook(() => useIdleSignOut({ minutes: 1, owner: 'owner', enabled: 'owner' !== null, onIdle: expire }));
    act(() => { vi.advanceTimersByTime(40_000); window.dispatchEvent(new Event('keydown')); });
    act(() => { vi.advanceTimersByTime(40_000); window.dispatchEvent(new MessageEvent('message', { data: 'terminal output' })); });
    expect(expire).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(20_000)); expect(expire).toHaveBeenCalledTimes(1);
  });
  it('same-owner activity from another tab prevents premature sign-out', () => {
    const expire = vi.fn(); renderHook(() => useIdleSignOut({ minutes: 1, owner: 'owner', enabled: 'owner' !== null, onIdle: expire }));
    act(() => { vi.advanceTimersByTime(40_000); localStorage.setItem('webmux_last_activity:owner', String(Date.now())); window.dispatchEvent(new StorageEvent('storage', { key: 'webmux_last_activity:owner' })); });
    act(() => vi.advanceTimersByTime(40_000)); expect(expire).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(20_000)); expect(expire).toHaveBeenCalledTimes(1);
  });
  it('other owners and future or malformed activity cannot extend a deadline', () => {
    const expire = vi.fn(); renderHook(() => useIdleSignOut({ minutes: 1, owner: 'owner', enabled: 'owner' !== null, onIdle: expire }));
    act(() => { vi.advanceTimersByTime(40_000); localStorage.setItem('webmux_last_activity:other', String(Date.now())); window.dispatchEvent(new StorageEvent('storage', { key: 'webmux_last_activity:other' })); localStorage.setItem('webmux_last_activity:owner', String(Date.now() + 100_000)); window.dispatchEvent(new StorageEvent('storage', { key: 'webmux_last_activity:owner' })); localStorage.setItem('webmux_last_activity:owner', 'invalid'); });
    act(() => vi.advanceTimersByTime(20_000)); expect(expire).toHaveBeenCalledTimes(1);
  });
  it('checks elapsed time on wake before an event can revive an expired window', () => {
    const expire = vi.fn(); renderHook(() => useIdleSignOut({ minutes: 1, owner: 'owner', enabled: 'owner' !== null, onIdle: expire }));
    act(() => { vi.setSystemTime(Date.now() + 120_000); window.dispatchEvent(new Event('keydown')); });
    expect(expire).toHaveBeenCalledTimes(1);
  });
  it('shortening a duration preserves elapsed inactivity; Never cancels it', () => {
    const expire = vi.fn(); const { rerender } = renderHook(({ minutes }) => useIdleSignOut({ minutes: minutes, owner: 'owner', enabled: 'owner' !== null, onIdle: expire }), { initialProps: { minutes: 5 } });
    act(() => vi.advanceTimersByTime(90_000)); rerender({ minutes: 1 });
    expect(expire).toHaveBeenCalledTimes(1);
    rerender({ minutes: 0 }); act(() => vi.advanceTimersByTime(600_000));
    expect(expire).toHaveBeenCalledTimes(1); expect(vi.getTimerCount()).toBe(0);
  });
  it('continues local timeout enforcement if browser storage is unavailable', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('unavailable'); });
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('unavailable'); });
    const expire = vi.fn(); renderHook(() => useIdleSignOut({ minutes: 1, owner: 'owner', enabled: 'owner' !== null, onIdle: expire }));
    act(() => vi.advanceTimersByTime(60_000)); expect(expire).toHaveBeenCalledTimes(1);
  });
  it('removes timers and interaction listeners on unmount', () => {
    const expire = vi.fn(); const { unmount } = renderHook(() => useIdleSignOut({ minutes: 1, owner: 'owner', enabled: 'owner' !== null, onIdle: expire }));
    unmount(); localStorage.removeItem('webmux_last_activity:owner');
    act(() => { window.dispatchEvent(new Event('keydown')); vi.advanceTimersByTime(60_000); });
    expect(localStorage.getItem('webmux_last_activity:owner')).toBeNull();
    expect(expire).not.toHaveBeenCalled(); expect(vi.getTimerCount()).toBe(0);
  });
  it('a tab set to Never still reports activity to another timed tab', () => {
    const timed = vi.fn(); const never = vi.fn();
    renderHook(() => useIdleSignOut({ minutes: 1, owner: 'owner', enabled: 'owner' !== null, onIdle: timed }));
    renderHook(() => useIdleSignOut({ minutes: 0, owner: 'owner', enabled: 'owner' !== null, onIdle: never }));
    act(() => { vi.advanceTimersByTime(40_000); window.dispatchEvent(new Event('pointerdown')); });
    act(() => vi.advanceTimersByTime(40_000)); expect(timed).not.toHaveBeenCalled();
    act(() => vi.advanceTimersByTime(20_000)); expect(timed).toHaveBeenCalledTimes(1); expect(never).not.toHaveBeenCalled();
  });

});
