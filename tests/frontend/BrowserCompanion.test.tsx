import { it, expect, vi } from 'vitest';
import { render, act, screen, fireEvent } from '@testing-library/react';
import { BrowserCompanion } from '@frontend/components/BrowserCompanion';
import { panGridWheel } from '@frontend/utils/gridWheel';
import type { Session } from '@frontend/types';
const fixture = vi.hoisted(() => ({ action: vi.fn() }));
vi.mock('@frontend/utils/api', () => ({ api: { browserAction: fixture.action, getBrowserProfiles: vi.fn().mockResolvedValue([]), endBrowser: vi.fn().mockResolvedValue(undefined), createBrowserProfile: vi.fn().mockResolvedValue({ id: 'saved', name: 'Work' }), releaseBrowser: vi.fn().mockResolvedValue(undefined) } }));

it('routes portalled Shift gestures only to the owning grid and disposes its native listener', async () => {
 const grids = [document.createElement('div'), document.createElement('div')];
 for (const grid of grids) Object.defineProperties(grid, { scrollWidth: { value: 500 }, scrollHeight: { value: 500 } });
 const routes = grids.map(grid => vi.fn((event: WheelEvent) => panGridWheel(grid, event)));
 const frame = { protocol: 3, control: { owned: true, available: false }, image: 'fixture', width: 800, height: 600, url: 'about:blank', tabs: [], target: 'one' };
 fixture.action.mockReset().mockResolvedValue(frame);
 const view = render(<>
  <BrowserCompanion session={{ id: 'left', title: 'left', transport: 'local' } as Session} onHide={vi.fn()} onGridWheel={routes[0]} />
  <BrowserCompanion session={{ id: 'right', title: 'right', transport: 'local' } as Session} onHide={vi.fn()} onGridWheel={routes[1]} />
 </>);
 let mounted = true;
 try {
  await act(async () => { await Promise.resolve(); });
  const left = screen.getByRole('complementary', { name: 'Browser for left' }).querySelector('img')!;
  const right = screen.getByRole('complementary', { name: 'Browser for right' }).querySelector('img')!;
  const layer = left.closest('.browser-companion-layer')!;
  fixture.action.mockClear();
  const gesture = new WheelEvent('wheel', { bubbles: true, cancelable: true, shiftKey: true, deltaX: 12, deltaY: 24 });
  fireEvent(left, gesture);
  expect(gesture.defaultPrevented).toBe(true);
  expect([grids[0].scrollLeft, grids[0].scrollTop]).toEqual([12, 24]);
  expect([grids[1].scrollLeft, grids[1].scrollTop]).toEqual([0, 0]);
  expect(routes[1]).not.toHaveBeenCalled();
  fireEvent.wheel(right, { shiftKey: true, deltaX: 5, deltaY: 10 });
  await act(async () => { await Promise.resolve(); });
  expect([grids[0].scrollLeft, grids[0].scrollTop]).toEqual([12, 24]);
  expect([grids[1].scrollLeft, grids[1].scrollTop]).toEqual([5, 10]);
  expect(fixture.action.mock.calls.some(([, action]) => action.action === 'scroll')).toBe(false);
  fireEvent.wheel(left, { deltaY: 40 });
  await act(async () => { await Promise.resolve(); });
  expect(fixture.action).toHaveBeenCalledWith('left', expect.objectContaining({ action: 'scroll', deltaY: 40, modifiers: 0 }));
  expect([grids[0].scrollLeft, grids[0].scrollTop]).toEqual([12, 24]);
  const calls = routes[0].mock.calls.length;
  view.unmount(); mounted = false;
  fireEvent.wheel(layer, { shiftKey: true, deltaY: 40 });
  expect(routes[0]).toHaveBeenCalledTimes(calls);
 } finally { if (mounted) view.unmount(); }
});

it.each(['about:blank', 'https://example.com/previous'])('keeps a URL draft when a delayed %s frame arrives between blur and Go', async previous => {
 vi.useFakeTimers();
 const frame = { protocol: 3, control: { owned: true, available: false }, image: 'fixture', url: previous, tabs: [], target: 'one' };
 const destination = 'http://localhost:3000/authorize';
 const redirect = 'https://provider.example/redirect';
 let resolveFrame!: (value: typeof frame) => void;
 fixture.action.mockReset().mockResolvedValueOnce(frame)
  .mockImplementationOnce(() => new Promise(resolve => { resolveFrame = resolve; }))
  .mockResolvedValue({ ...frame, url: redirect });
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  await act(async () => { vi.advanceTimersByTime(500); });
  expect(fixture.action).toHaveBeenLastCalledWith('test', { action: 'frame' });
  const address = screen.getByLabelText('Remote browser URL');
  fireEvent.focus(address);
  fireEvent.change(address, { target: { value: destination } });
  // Clicking Go blurs the address before the form submits. A completed poll
  // in that interval must not replace the URL that the user is submitting.
  fireEvent.blur(address);
  await act(async () => { resolveFrame(frame); });
  expect(address).toHaveValue(destination);
  fireEvent.click(screen.getByRole('button', { name: 'Go' }));
  await act(async () => { await Promise.resolve(); });
  expect(fixture.action).toHaveBeenCalledWith('test', { action: 'navigate', url: destination });
  expect(address).toHaveValue(redirect);
 } finally { view.unmount(); vi.useRealTimers(); }
});

it('releases the address draft when the user explicitly navigates back', async () => {
 const frame = { protocol: 3, control: { owned: true, available: false }, image: 'fixture', url: 'https://example.com/work', canBack: true, tabs: [], target: 'one' };
 fixture.action.mockReset().mockResolvedValueOnce(frame).mockResolvedValue({ ...frame, url: 'https://example.com/previous' });
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  const address = screen.getByLabelText('Remote browser URL');
  fireEvent.focus(address);
  fireEvent.change(address, { target: { value: 'https://typed.example/draft' } });
  fireEvent.blur(address);
  fireEvent.click(screen.getByRole('button', { name: 'Browser back' }));
  await act(async () => { await Promise.resolve(); });
  expect(address).toHaveValue('https://example.com/previous');
  expect(fixture.action).toHaveBeenCalledWith('test', { action: 'back' });
 } finally { view.unmount(); }
});

it.each(['about:blank', 'https://example.com/work'])('Escape cancels a URL draft and resumes address updates for %s', async url => {
 vi.useFakeTimers();
 const frame = { protocol: 3, control: { owned: true, available: false }, image: 'fixture', url, tabs: [], target: 'one' };
 fixture.action.mockReset().mockResolvedValueOnce(frame).mockResolvedValue({ ...frame, url: 'https://example.com/redirect' });
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  const address = screen.getByLabelText('Remote browser URL');
  fireEvent.focus(address);
  fireEvent.change(address, { target: { value: 'https://typed.example/draft' } });
  fireEvent.keyDown(address, { key: 'Escape' });
  expect(address).toHaveValue(url === 'about:blank' ? '' : url);
  expect(fixture.action).toHaveBeenCalledTimes(1);
  await act(async () => { vi.advanceTimersByTime(500); });
  expect(address).toHaveValue('https://example.com/redirect');
 } finally { view.unmount(); vi.useRealTimers(); }
});

it('does not navigate when Go is pressed with an empty address', async () => {
 fixture.action.mockReset().mockResolvedValue({ protocol: 3, control: { owned: true, available: false }, image: 'fixture', url: 'about:blank', tabs: [], target: 'one' });
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  fireEvent.click(screen.getByRole('button', { name: 'Go' }));
  await act(async () => { await Promise.resolve(); });
  expect(fixture.action.mock.calls.map(call => call[1].action)).toEqual(['start']);
 } finally { view.unmount(); }
});

it.each(['frame', 'request'])('keeps polling after a transient %s failure during navigation', async failure => {
  vi.useFakeTimers();
  try {
    const frame = { protocol: 3, control: { owned: true, available: false }, image: 'fixture', url: 'https://example.com/start', tabs: [], target: 'one' };
    fixture.action.mockReset().mockResolvedValueOnce(frame);
    if (failure === 'frame') fixture.action.mockResolvedValueOnce({ error: 'Navigation interrupted screenshot' });
    else fixture.action.mockRejectedValueOnce(new Error('Navigation interrupted request'));
    fixture.action.mockResolvedValue({ ...frame, url: 'https://example.com/callback' });
    const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
    await act(async () => { await Promise.resolve(); });
    await act(async () => { vi.advanceTimersByTime(1000); });
    expect(screen.getByRole('alert').textContent).toContain('Navigation');
    await act(async () => { vi.advanceTimersByTime(1000); });
    expect(screen.getByLabelText('Remote browser URL')).toHaveValue('https://example.com/callback');
    expect(screen.queryByRole('alert')).toBeNull();
    view.unmount();
  } finally { vi.useRealTimers(); }
});

it.each([
 ['https://example.com/work', true],
 ['http://localhost:3000/callback', false],
 ['https://example.com/auth?redirect_uri=http%3A%2F%2Flocalhost%3A3000%2Fcallback&state=opaque', false],
])('offers the correct device-browser path for %s', async (url, direct) => {
 const handoff = vi.fn();
 fixture.action.mockReset().mockResolvedValue({ protocol: 3, control: { owned: true, available: false }, image: 'fixture', url, tabs: [{ id: 'one', title: 'Page' }], target: 'one' });
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} onAuthentication={handoff} />);
 try {
  await act(async () => { await Promise.resolve(); });
  const link = screen.queryByRole('link', { name: 'Open in your browser' });
  if (direct) { expect(link).toHaveAttribute('href', url); expect(link).toHaveAttribute('rel', 'noopener noreferrer'); }
  else expect(link).toBeNull();
  const { fireEvent } = await import('@testing-library/react');
  fireEvent.click(screen.getByRole('button', { name: 'Sign-in handoff' }));
  expect(handoff).toHaveBeenCalledWith(url);
 } finally { view.unmount(); }
});

it('sends composed text once rather than forwarding intermediate IME keystrokes', async () => {
 fixture.action.mockReset().mockResolvedValue({ protocol: 3, control: { owned: true, available: false }, image: 'fixture', url: 'https://example.com', tabs: [], target: 'one' });
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  const { fireEvent } = await import('@testing-library/react');
  const input = screen.getByLabelText('Type into remote page');
  await act(async () => {
   fireEvent.compositionStart(input);
   fireEvent.keyDown(input, { key: 'Process', isComposing: true });
   fireEvent.input(input, { target: { value: '日本語' } });
   fireEvent.compositionEnd(input, { data: '日本語' });
   fireEvent.input(input);
   await Promise.resolve();
  });
  const sent = fixture.action.mock.calls.map(call => call[1]).filter(action => action.action === 'text' || action.action === 'key');
  expect(sent).toEqual([{ action: 'text', text: '日本語' }]);
 } finally { view.unmount(); }
});

it('reports an older terminal-host worker instead of silently sending unsupported controls', async () => {
 fixture.action.mockReset().mockResolvedValue({ image: 'fixture', url: 'https://example.com', tabs: [], target: 'one' });
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'ssh' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  expect(screen.getByRole('alert')).toHaveTextContent('Update WebMux on the terminal host');
  expect(screen.queryByAltText('Interactive remote browser viewport')).toBeNull();
 } finally { view.unmount(); }
});

it('recovers an interrupted first frame without replaying its authentication navigation', async () => {
 vi.useFakeTimers();
 const url = 'http://localhost:3000/authorize?state=fixture';
 const frame = { protocol: 3, control: { owned: true, available: false }, url, tabs: [], target: 'one' };
 fixture.action.mockReset().mockImplementation((_id, action: { action: string }) => Promise.resolve(
  action.action === 'frame' ? { ...frame, image: 'recovered-frame' } : { ...frame, error: 'Page rendering was interrupted; retry or open the site in your browser' }
 ));
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} navigation={{ url }} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  expect(screen.queryByAltText('Interactive remote browser viewport')).not.toBeInTheDocument();
  await act(async () => { vi.advanceTimersByTime(500); });
  expect(screen.getByAltText('Interactive remote browser viewport')).toBeVisible();
  expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  const actions = fixture.action.mock.calls.map(call => call[1]);
  expect(actions.filter(action => action.action === 'start')).toHaveLength(1);
  expect(actions.filter(action => action.action === 'navigate')).toEqual([{ action: 'navigate', url }]);
  expect(actions.filter(action => action.action === 'frame')).toHaveLength(1);
 } finally { view.unmount(); vi.useRealTimers(); }
});

it('does not poll or relaunch a worker that failed before becoming available', async () => {
 vi.useFakeTimers();
 fixture.action.mockReset().mockResolvedValue({ protocol: 0, error: 'Cannot start Chromium.' });
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  await act(async () => { vi.advanceTimersByTime(5000); });
  expect(screen.getByRole('alert')).toHaveTextContent('Cannot start Chromium.');
  expect(fixture.action).toHaveBeenCalledTimes(1);
  expect(screen.queryByAltText('Interactive remote browser viewport')).not.toBeInTheDocument();
 } finally { view.unmount(); vi.useRealTimers(); }
});

it('cancels a pending viewport resize when the drawer returns to its last requested size', async () => {
 vi.useFakeTimers();
 let resize!: (width: number, height: number) => void;
 vi.stubGlobal('ResizeObserver', class {
  constructor(callback: ResizeObserverCallback) {
   resize = (width, height) => callback([{ contentRect: { width, height } } as ResizeObserverEntry], {} as ResizeObserver);
  }
  observe() {} disconnect() {}
 });
 fixture.action.mockReset().mockResolvedValue({ protocol: 3, control: { owned: true, available: false }, image: 'fixture', url: 'about:blank', width: 800, height: 500, tabs: [], target: 'one' });
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  await act(async () => { resize(800, 500); vi.advanceTimersByTime(120); });
  await act(async () => { resize(600, 400); vi.advanceTimersByTime(60); resize(800, 500); vi.advanceTimersByTime(120); });
  const requests = () => fixture.action.mock.calls.map(call => call[1]).filter(value => value.action === 'resize');
  expect(requests()).toEqual([{ action: 'resize', width: 800, height: 500 }]);
  await act(async () => { resize(900, 550); vi.advanceTimersByTime(120); });
  expect(requests()).toEqual([{ action: 'resize', width: 800, height: 500 }, { action: 'resize', width: 900, height: 550 }]);
 } finally { view.unmount(); vi.unstubAllGlobals(); vi.useRealTimers(); }
});

it('cancels queued resizes while a browser dialog is open and resumes observation after closing it', async () => {
 vi.useFakeTimers();
 let resize!: (width: number, height: number) => void;
 vi.stubGlobal('ResizeObserver', class {
  constructor(callback: ResizeObserverCallback) {
   resize = (width, height) => callback([{ contentRect: { width, height } } as ResizeObserverEntry], {} as ResizeObserver);
  }
  observe() {} disconnect() {}
 });
 const frame = { protocol: 3, control: { owned: true, available: false }, image: 'fixture', url: 'about:blank', tabs: [], target: 'one' };
 fixture.action.mockReset().mockImplementation(async (_id, request) => request.action === 'read_page' ? { ...frame, dialog: { type: 'confirm', message: 'Continue?', prompt: '' } } : frame);
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  await act(async () => { resize(800, 500); vi.advanceTimersByTime(60); });
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Read page text' })); });
  await act(async () => { vi.advanceTimersByTime(120); });
  const requests = () => fixture.action.mock.calls.map(call => call[1]).filter(value => value.action === 'resize');
  expect(requests()).toEqual([]);
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Cancel' })); });
  await act(async () => { resize(900, 550); vi.advanceTimersByTime(120); });
  expect(requests()).toEqual([{ action: 'resize', width: 900, height: 550 }]);
 } finally { view.unmount(); vi.unstubAllGlobals(); vi.useRealTimers(); }
});

it('keeps an observer read-only until an explicit control claim', async () => {
 const frame = { protocol: 3, control: { owned: false, available: true }, url: 'https://example.com', tabs: [], target: 'one' };
 fixture.action.mockReset().mockResolvedValue(frame);
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  expect(screen.getByText('View only')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Go' })).toBeDisabled();
  expect(screen.getByRole('button', { name: 'End browser' })).toBeDisabled();
  expect(screen.getByLabelText('Type into remote page')).toBeDisabled();
  fixture.action.mockResolvedValue({ ...frame, control: { owned: true, available: false } });
  fireEvent.click(screen.getByRole('button', { name: 'Take control' }));
  await act(async () => { await Promise.resolve(); });
  expect(fixture.action).toHaveBeenCalledWith('test', { action: 'claim', force: true });
  expect(screen.getByText('You control this browser')).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Go' })).toBeEnabled();
 } finally { view.unmount(); }
});

it('releases a claimed controller when its drawer unmounts', async () => {
 const frame = { protocol: 3, control: { owned: true, available: false }, url: '', tabs: [], target: 'one' };
 fixture.action.mockReset().mockResolvedValue(frame);
 const view = render(<BrowserCompanion session={{ id: 'release', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 await act(async () => { await Promise.resolve(); });
 view.unmount();
 await act(async () => { await Promise.resolve(); });
 // The API wrapper retains the private token. The component never embeds it in the DOM.
 const { api } = await import('@frontend/utils/api');
 expect(api.releaseBrowser).toHaveBeenCalledWith('release');
});

it('opens a saved profile only after explicit selection and worker replacement', async () => {
 const frame = { protocol: 3, control: { owned: true, available: false }, url: '', tabs: [], target: 'one' };
 fixture.action.mockReset().mockResolvedValue(frame);
 const view = render(<BrowserCompanion session={{ id: 'profiles', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  expect(fixture.action).toHaveBeenCalledWith('profiles', { action: 'start' });
  fireEvent.change(screen.getByLabelText('New browser profile name'), { target: { value: 'Work' } });
  fireEvent.click(screen.getByRole('button', { name: 'Create saved profile' }));
  await act(async () => { await Promise.resolve(); });
  expect(screen.getByLabelText('Browser profile')).toHaveValue('saved');
  expect(fixture.action).not.toHaveBeenCalledWith('profiles', { action: 'start', profileId: 'saved' });
  fireEvent.click(screen.getByRole('button', { name: 'Open selected profile' }));
  await act(async () => { await Promise.resolve(); });
  const { api } = await import('@frontend/utils/api');
  expect(api.endBrowser).toHaveBeenCalledWith('profiles');
  expect(fixture.action).toHaveBeenLastCalledWith('profiles', { action: 'start', profileId: 'saved' });
 } finally { view.unmount(); }
});

it('keeps reconnect available after startup fails before a controller grant', async () => {
 fixture.action.mockReset().mockRejectedValueOnce(new Error('Worker unavailable')).mockResolvedValue({ protocol: 3, control: { owned: true, available: false }, url: '', tabs: [], target: 'one' });
 const view = render(<BrowserCompanion session={{ id: 'retry', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  const retry = screen.getByRole('button', { name: 'Reconnect browser' });
  expect(retry).toBeEnabled();
  fireEvent.click(retry);
  await act(async () => { await Promise.resolve(); });
  expect(screen.getByText('You control this browser')).toBeInTheDocument();
 } finally { view.unmount(); }
});

it('reconnects the displayed saved profile after a worker error', async () => {
 const frame = { protocol: 3, control: { owned: true, available: false }, profileId: 'retained', profileName: 'Work', error: 'Interrupted page', url: '', tabs: [], target: 'one' };
 fixture.action.mockReset().mockResolvedValue(frame);
 const view = render(<BrowserCompanion session={{ id: 'saved-retry', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  fireEvent.click(screen.getByRole('button', { name: 'Reconnect browser' }));
  await act(async () => { await Promise.resolve(); });
  expect(fixture.action).toHaveBeenLastCalledWith('saved-retry', { action: 'start', profileId: 'retained' });
 } finally { view.unmount(); }
});


it('reads accessible text on demand, escapes page markup and clears it on navigation', async () => {
 const frame = { protocol: 3, control: { owned: true, available: false }, image: 'fixture', url: 'https://example.com/work', canBack: true, tabs: [], target: 'one' };
 fixture.action.mockReset().mockImplementation(async (_id, request) => request.action === 'read_page' ? { ...frame, pageText: { nodes: [{ role: 'heading', name: '<img src=x onerror=alert(1)>', depth: 0 }], truncated: true } } : frame);
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  expect(fixture.action.mock.calls.map(call => call[1].action)).toEqual(['start']);
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Read page text' })); });
  const region = screen.getByRole('region', { name: 'Remote page text' });
  expect(region).toHaveFocus();
  expect(region).toHaveTextContent('heading: <img src=x onerror=alert(1)>');
  expect(region.querySelector('img')).toBeNull();
  expect(region).toHaveTextContent('Only part');
  expect(fixture.action).toHaveBeenCalledWith('test', { action: 'read_page', target: 'one' });
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Browser back' })); });
  expect(screen.queryByRole('region', { name: 'Remote page text' })).toBeNull();
 } finally { view.unmount(); }
});

it('focuses and activates named page controls with opaque references and clears each snapshot', async () => {
 const frame = { protocol: 3, control: { owned: true, available: false }, image: 'fixture', url: 'https://example.com/work', tabs: [], target: 'one' };
 const nodes = [
  { role: 'textbox', name: 'Search', depth: 1, element: 'opaque-search', canFocus: true },
  { role: 'button', name: 'Continue', depth: 1, element: 'opaque-button', canFocus: true, canActivate: true },
 ];
 fixture.action.mockReset().mockImplementation(async (_id, request) => request.action === 'read_page' ? { ...frame, pageText: { nodes, truncated: false } } : frame);
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Read page text' })); });
  expect(screen.queryByRole('button', { name: 'Activate Search' })).toBeNull();
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Focus Search' })); });
  expect(fixture.action).toHaveBeenCalledWith('test', { action: 'focus_element', target: 'one', element: 'opaque-search' });
  expect(screen.getByRole('textbox', { name: 'Type into remote page' })).toHaveFocus();
  expect(screen.queryByRole('region', { name: 'Remote page text' })).toBeNull();
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Read page text' })); });
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Activate Continue' })); });
  expect(fixture.action).toHaveBeenCalledWith('test', { action: 'activate_element', target: 'one', element: 'opaque-button' });
  expect(screen.queryByRole('region', { name: 'Remote page text' })).toBeNull();
  expect(screen.getByText('Remote control activated. Read page text again for updated controls.')).toHaveAttribute('role', 'status');
 } finally { view.unmount(); }
});

it.each([false, true])('retires accessible controls while a replacement snapshot is pending (queued: %s)', async queued => {
 const frame = { protocol: 3, control: { owned: true, available: false }, image: 'fixture', url: 'https://example.com/work', tabs: [], target: 'one' };
 const snapshot = (element: string) => ({ ...frame, pageText: { nodes: [{ role: 'textbox', name: 'Search', depth: 1, element, canFocus: true }], truncated: false } });
 let completeRefresh!: (value: ReturnType<typeof snapshot>) => void;
 let completeQueued!: (value: ReturnType<typeof snapshot>) => void;
 let reads = 0;
 fixture.action.mockReset().mockImplementation(async (_id, request) => {
  if (request.action !== 'read_page') return frame;
  if (++reads === 1) return snapshot('old-reference');
  return new Promise<ReturnType<typeof snapshot>>(resolve => { if (reads === 2) completeRefresh = resolve; else completeQueued = resolve; });
 });
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Read page text' })); });
  expect(screen.getByRole('button', { name: 'Focus Search' })).toBeEnabled();
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Read page text' })); });
  expect(reads).toBe(2);
  expect(screen.queryByRole('region', { name: 'Remote page text' })).toBeNull();
  expect(fixture.action.mock.calls.filter(call => call[1].action === 'focus_element')).toHaveLength(0);
  if (queued) {
   await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Read page text' })); });
   await act(async () => { completeRefresh(snapshot('superseded-reference')); });
   expect(reads).toBe(3);
   expect(screen.queryByRole('region', { name: 'Remote page text' })).toBeNull();
   await act(async () => { completeQueued(snapshot('fresh-reference')); });
  } else {
   await act(async () => { completeRefresh(snapshot('fresh-reference')); });
  }
  await act(async () => { fireEvent.click(screen.getByRole('button', { name: 'Focus Search' })); });
  expect(fixture.action).toHaveBeenCalledWith('test', { action: 'focus_element', target: 'one', element: 'fresh-reference' });
  expect(screen.getByRole('textbox', { name: 'Type into remote page' })).toHaveFocus();
 } finally { view.unmount(); }
});

it('keeps drag and wheel coordinates on the displayed screenshot while resize metadata leads decoding', async () => {
 const frame = { protocol: 3, control: { owned: true, available: false }, image: 'new-image-still-decoding', width: 1262, height: 373, url: 'about:blank', tabs: [], target: 'one' };
 fixture.action.mockReset().mockResolvedValue(frame);
 vi.stubGlobal('PointerEvent', MouseEvent);
 const view = render(<BrowserCompanion session={{ id: 'test', title: 'test', transport: 'local' } as Session} onHide={vi.fn()} />);
 try {
  await act(async () => { await Promise.resolve(); });
  const image = screen.getByAltText('Interactive remote browser viewport') as HTMLImageElement;
  // The browser still displays the decoded 240px-high screenshot while the
  // latest reply describes a resized 373px viewport. Visible (50,40) must keep
  // addressing page (50,40), inside the drag handle at y=20..60.
  Object.defineProperties(image, { naturalWidth: { configurable: true, value: 1262 }, naturalHeight: { configurable: true, value: 240 }, setPointerCapture: { configurable: true, value: vi.fn() }, releasePointerCapture: { configurable: true, value: vi.fn() } });
  vi.spyOn(image, 'getBoundingClientRect').mockReturnValue({ x: 0, y: 0, left: 0, top: 0, right: 1262, bottom: 240, width: 1262, height: 240, toJSON: () => ({}) });
  fixture.action.mockClear();
  await act(async () => {
   fireEvent.pointerDown(image, { clientX: 50, clientY: 40, button: 0, buttons: 1 });
   fireEvent.pointerUp(image, { clientX: 150, clientY: 50, button: 0, buttons: 0 });
   fireEvent.wheel(image, { clientX: 70, clientY: 45, deltaY: 20 });
  });
  expect(fixture.action).toHaveBeenCalledWith('test', expect.objectContaining({ action: 'mouse_down', x: 50, y: 40 }));
  expect(fixture.action).toHaveBeenCalledWith('test', expect.objectContaining({ action: 'mouse_up', x: 150, y: 50 }));
  expect(fixture.action).toHaveBeenCalledWith('test', expect.objectContaining({ action: 'scroll', x: 70, y: 45 }));
 } finally { view.unmount(); vi.unstubAllGlobals(); }
});
