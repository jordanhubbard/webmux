import { act, renderHook } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { useTerminalFileTransfer } from '@frontend/hooks/useTerminalFileTransfer';
import { MAX_TERMINAL_FILE_BYTES } from '@frontend/utils/terminalClipboard';
import { api } from '@frontend/utils/api';

vi.mock('@frontend/utils/api', () => ({ api: { uploadTerminalFile: vi.fn() } }));

const uploaded = (path: string) => ({ path, name: 'image.png', size: 1 });
const file = (name = 'image.png') => new File(['x'], name, { type: 'image/png' });
const deferred = <T,>() => {
  let resolve!: (value: T) => void;
  let reject!: (reason: unknown) => void;
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
};

const options = () => ({
  sessionId: 'terminal-a',
  connected: vi.fn(() => true),
  getInputTarget: vi.fn(() => '1:0'),
  pasteLocal: vi.fn(),
  onError: vi.fn(),
});

beforeEach(() => { vi.resetAllMocks(); });

describe('terminal file transfer', () => {
  it('uploads sequentially, quotes each delivered path for only its local renderer, and reports progress', async () => {
    const config = options();
    const first = deferred<ReturnType<typeof uploaded>>();
    const second = deferred<ReturnType<typeof uploaded>>();
    vi.mocked(api.uploadTerminalFile).mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
    const { result } = renderHook(() => useTerminalFileTransfer(config));
    const files = [file('one.png'), file('two.png')];
    let transfer!: Promise<void>;
    act(() => { transfer = result.current.transferFiles(files); });
    expect(api.uploadTerminalFile).toHaveBeenCalledExactlyOnceWith('terminal-a', files[0], expect.any(AbortSignal));
    expect(result.current.uploadNotice).toBe('Transferring 1/2: one.png…');
    await act(async () => { first.resolve(uploaded("/tmp/one's file.png")); await first.promise; });
    expect(api.uploadTerminalFile).toHaveBeenNthCalledWith(2, 'terminal-a', files[1], expect.any(AbortSignal));
    expect(config.pasteLocal).toHaveBeenCalledExactlyOnceWith("'/tmp/one'\\''s file.png' ", '1:0', true);
    expect(result.current.uploadedPaths).toEqual(["/tmp/one's file.png"]);
    expect(result.current.uploadNotice).toBe('Transferring 2/2: two.png…');
    await act(async () => { second.resolve(uploaded('/tmp/two.png')); await transfer; });
    expect(config.pasteLocal).toHaveBeenLastCalledWith("'/tmp/two.png' ", '1:0', true);
    expect(result.current.uploadNotice).toBe('Delivered 2/2 to this terminal’s host.');
    expect(result.current.uploadedPaths).toEqual(["/tmp/one's file.png", '/tmp/two.png']);
    act(() => result.current.dismissTransfers());
    expect(result.current.uploadNotice).toBe('');
    expect(result.current.uploadedPaths).toEqual([]);
  });

  it.each([
    ['remote viewer', (config: ReturnType<typeof options>) => { config.sessionId = '@server/terminal'; }, [file()], 'File transfer is available in the owning server’s focused workspace.'],
    ['disconnected', (config: ReturnType<typeof options>) => { config.connected.mockReturnValue(false); }, [file()], 'Reconnect the terminal before transferring files.'],
    ['too many files', () => {}, Array.from({ length: 17 }, () => file()), 'Drop or paste at most 16 files at a time.'],
    ['oversized file', () => {}, [Object.defineProperty(file(), 'size', { value: MAX_TERMINAL_FILE_BYTES + 1 })], 'Each file must be at most 10 MiB.'],
  ] as const)('rejects %s before any upload', async (_name, configure, files, message) => {
    const config = options();
    configure(config);
    const { result } = renderHook(() => useTerminalFileTransfer(config));
    await act(() => result.current.transferFiles([...files]));
    expect(config.onError).toHaveBeenCalledExactlyOnceWith(message);
    expect(api.uploadTerminalFile).not.toHaveBeenCalled();
    expect(config.pasteLocal).not.toHaveBeenCalled();
  });

  it('accepts the inclusive file-size and count limits', async () => {
    vi.mocked(api.uploadTerminalFile).mockResolvedValue(uploaded('/tmp/at-limit.png'));
    const config = options();
    const { result } = renderHook(() => useTerminalFileTransfer(config));
    const files = Array.from({ length: 16 }, () => Object.defineProperty(file(), 'size', { value: MAX_TERMINAL_FILE_BYTES }));
    await act(() => result.current.transferFiles(files));
    expect(api.uploadTerminalFile).toHaveBeenCalledTimes(16);
    expect(config.pasteLocal).toHaveBeenCalledTimes(16);
    expect(config.onError.mock.calls).toEqual([['']]);
  });

  it('keeps successful paths after a partial failure and permits a retry', async () => {
    vi.mocked(api.uploadTerminalFile)
      .mockResolvedValueOnce(uploaded('/tmp/first.png'))
      .mockRejectedValueOnce(new Error('host storage is full'))
      .mockResolvedValueOnce(uploaded('/tmp/retry.png'));
    const config = options();
    const { result } = renderHook(() => useTerminalFileTransfer(config));
    await act(() => result.current.transferFiles([file(), file(), file()]));
    expect(api.uploadTerminalFile).toHaveBeenCalledTimes(2);
    expect(config.onError).toHaveBeenLastCalledWith('host storage is full');
    expect(result.current.uploadNotice).toBe('');
    expect(result.current.uploadedPaths).toEqual(['/tmp/first.png']);
    expect(config.pasteLocal).toHaveBeenCalledTimes(1);
    await act(() => result.current.transferFiles([file()]));
    expect(result.current.uploadedPaths).toEqual(['/tmp/retry.png']);
  });

  it('retains delivered paths when the renderer disconnects before insertion', async () => {
    vi.mocked(api.uploadTerminalFile).mockResolvedValue(uploaded('/tmp/delivered.png'));
    const config = options();
    config.pasteLocal.mockImplementation(() => { throw new Error('terminal disconnected'); });
    const { result } = renderHook(() => useTerminalFileTransfer(config));
    await act(() => result.current.transferFiles([file()]));
    expect(result.current.uploadedPaths).toEqual(['/tmp/delivered.png']);
    expect(config.onError).toHaveBeenLastCalledWith('terminal disconnected');
    expect(result.current.uploadNotice).toBe('');
  });

  it('keeps the delivered path and stops the batch when the pane changes under the same session', async () => {
    const pending = deferred<ReturnType<typeof uploaded>>();
    vi.mocked(api.uploadTerminalFile).mockReturnValueOnce(pending.promise);
    const config = options();
    const { result } = renderHook(() => useTerminalFileTransfer(config));
    let transfer!: Promise<void>;
    act(() => { transfer = result.current.transferFiles([file(), file()]); });
    config.getInputTarget.mockReturnValue('1:1');
    await act(async () => { pending.resolve(uploaded('/tmp/old-pane.png')); await transfer; });
    expect(config.pasteLocal).not.toHaveBeenCalled();
    expect(api.uploadTerminalFile).toHaveBeenCalledTimes(1);
    expect(result.current.uploadedPaths).toEqual(['/tmp/old-pane.png']);
    expect(config.onError).toHaveBeenLastCalledWith('File delivered, but the terminal changed. Paste the displayed path manually.');
  });

  it('refuses concurrent transfers and aborts on unmount without inserting late replies', async () => {
    const pending = deferred<ReturnType<typeof uploaded>>();
    vi.mocked(api.uploadTerminalFile).mockReturnValue(pending.promise);
    const config = options();
    const { result, unmount } = renderHook(() => useTerminalFileTransfer(config));
    let transfer!: Promise<void>;
    act(() => { transfer = result.current.transferFiles([file(), file()]); });
    await act(() => result.current.transferFiles([file()]));
    expect(api.uploadTerminalFile).toHaveBeenCalledTimes(1);
    expect(config.onError).toHaveBeenLastCalledWith('A file transfer is already running. Wait for it to finish, then retry.');
    const signal = vi.mocked(api.uploadTerminalFile).mock.calls[0][2]!;
    unmount();
    expect(signal.aborted).toBe(true);
    pending.resolve(uploaded('/tmp/late.png'));
    await transfer;
    expect(config.pasteLocal).not.toHaveBeenCalled();
  });

  it('isolates session changes even when an aborted request ignores cancellation and settles after a new upload starts', async () => {
    const oldUpload = deferred<ReturnType<typeof uploaded>>();
    const newUpload = deferred<ReturnType<typeof uploaded>>();
    vi.mocked(api.uploadTerminalFile)
      .mockResolvedValueOnce(uploaded('/tmp/first.png'))
      .mockReturnValueOnce(oldUpload.promise)
      .mockReturnValueOnce(newUpload.promise);
    const oldConfig = options();
    const { result, rerender } = renderHook(config => useTerminalFileTransfer(config), { initialProps: oldConfig });
    let oldTransfer!: Promise<void>, newTransfer!: Promise<void>;
    await act(async () => { oldTransfer = result.current.transferFiles([file(), file(), file()]); });
    expect(result.current.uploadedPaths).toEqual(['/tmp/first.png']);
    expect(result.current.uploadNotice).toBe('Transferring 2/3: image.png…');
    const oldSignal = vi.mocked(api.uploadTerminalFile).mock.calls[1][2]!;
    const newConfig = { ...options(), sessionId: 'terminal-b' };
    rerender(newConfig);
    expect(oldSignal.aborted).toBe(true);
    expect(result.current.uploadedPaths).toEqual([]);
    expect(result.current.uploadNotice).toBe('');
    act(() => { newTransfer = result.current.transferFiles([file()]); });
    await act(async () => { oldUpload.resolve(uploaded('/tmp/old.png')); await oldTransfer; });
    expect(oldConfig.pasteLocal).toHaveBeenCalledExactlyOnceWith("'/tmp/first.png' ", '1:0', true);
    expect(newConfig.pasteLocal).not.toHaveBeenCalled();
    await act(() => result.current.transferFiles([file()]));
    expect(api.uploadTerminalFile).toHaveBeenCalledTimes(3);
    expect(newConfig.onError).toHaveBeenLastCalledWith('A file transfer is already running. Wait for it to finish, then retry.');
    await act(async () => { newUpload.resolve(uploaded('/tmp/new.png')); await newTransfer; });
    expect(newConfig.pasteLocal).toHaveBeenCalledExactlyOnceWith("'/tmp/new.png' ", '1:0', true);
    expect(result.current.uploadedPaths).toEqual(['/tmp/new.png']);
  });
});
