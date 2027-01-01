import { afterEach, describe, expect, it, vi } from 'vitest';
import { clipboardFiles, readDesktopClipboard, copyDesktopText, quoteTerminalPath, terminalKeyHandler } from '@frontend/utils/terminalClipboard';

afterEach(() => {
  vi.restoreAllMocks();
  Reflect.deleteProperty(navigator, 'clipboard');
  Reflect.deleteProperty(document, 'execCommand');
});

describe('desktop terminal input', () => {
  it('waits for the Clipboard API write instead of trusting a legacy copy success flag', async () => {
    let finish!: () => void;
    const writeText = vi.fn(() => new Promise<void>(resolve => { finish = resolve; }));
    const execCommand = vi.fn(() => true);
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText } });
    Object.defineProperty(document, 'execCommand', { configurable: true, value: execCommand });
    let finished = false;
    const copying = copyDesktopText('host text 😀').then(result => { finished = true; return result; });
    await Promise.resolve();
    expect(finished).toBe(false);
    expect(writeText).toHaveBeenCalledExactlyOnceWith('host text 😀');
    expect(execCommand).not.toHaveBeenCalled();
    finish();
    expect(await copying).toBe(true);
  });

  it('reports failure when API access is denied and the fallback cannot receive focus', async () => {
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: vi.fn().mockRejectedValue(new Error('denied')) } });
    const execCommand = vi.fn(() => true);
    Object.defineProperty(document, 'execCommand', { configurable: true, value: execCommand });
    vi.spyOn(HTMLElement.prototype, 'focus').mockImplementation(() => {});
    expect(await copyDesktopText('blocked text')).toBe(false);
    expect(execCommand).not.toHaveBeenCalled();
  });

  it('leaves desktop shortcuts to the browser and preserves terminal interrupts', () => {
    expect(terminalKeyHandler(new KeyboardEvent('keydown', { key: 'v', ctrlKey: true }), false, false)).toBe(false);
    expect(terminalKeyHandler(new KeyboardEvent('keydown', { key: 'c', ctrlKey: true }), true, false)).toBe(false);
    expect(terminalKeyHandler(new KeyboardEvent('keydown', { key: 'c', ctrlKey: true }), false, false)).toBe(true);
    expect(terminalKeyHandler(new KeyboardEvent('keydown', { key: 'v', metaKey: true }), false, true)).toBe(false);
    expect(terminalKeyHandler(new KeyboardEvent('keydown', { key: 'C', ctrlKey: true, shiftKey: true }), false, false)).toBe(false);
  });

  it('quotes filenames without injecting shell syntax', () => {
    expect(quoteTerminalPath("/tmp/a'b $(touch unsafe).png")).toBe("'/tmp/a'\\''b $(touch unsafe).png'");
    expect(() => quoteTerminalPath('/tmp/file\nescape')).toThrow();
  });

  it('extracts pasted screenshots from clipboard items when files is empty', () => {
    const file = new File(['image'], 'screenshot.png', { type: 'image/png' });
    const data = { files: [], items: [{ kind: 'file', getAsFile: () => file }] } as unknown as DataTransfer;
    expect(clipboardFiles(data)).toEqual([file]);
  });
});


describe('desktop clipboard decoding', () => {
  const clipboard = (value: object) => Object.defineProperty(navigator, 'clipboard', { configurable: true, value });
  const textItem = (text: string) => ({
    types: ['text/plain'],
    getType: vi.fn(async () => ({ text: async () => text })),
  });

  it('prefers images across mixed clipboard items and does not decode the image item as text', async () => {
    vi.spyOn(Date, 'now').mockReturnValue(123);
    const image = new Blob(['image bytes'], { type: 'image/jpeg' });
    const mixed = { types: ['text/plain', 'image/jpeg', 'image/png'], getType: vi.fn(async () => image) };
    const plain = textItem('accompanying text');
    clipboard({ read: vi.fn().mockResolvedValue([plain, mixed]) });
    const result = await readDesktopClipboard();
    expect(result.kind).toBe('files');
    if (result.kind !== 'files') throw new Error('Expected image files');
    expect(result.files).toHaveLength(1);
    expect(result.files[0]).toMatchObject({ name: 'clipboard-123.jpg', type: 'image/jpeg', size: image.size });
    expect(mixed.getType).toHaveBeenCalledExactlyOnceWith('image/jpeg');
  });

  it('concatenates plain text in order and leaves renderer-specific limits and encoding to the consumer', async () => {
    const large = 'é'.repeat(128 * 1024);
    clipboard({ read: vi.fn().mockResolvedValue([textItem('line one\n'), textItem(large)]) });
    expect(await readDesktopClipboard()).toEqual({ kind: 'text', text: 'line one\n' + large });
  });

  it('uses readText only when the richer API is unavailable', async () => {
    const readText = vi.fn().mockResolvedValue('desktop text');
    clipboard({ readText });
    expect(await readDesktopClipboard()).toEqual({ kind: 'text', text: 'desktop text' });
    expect(readText).toHaveBeenCalledOnce();
    clipboard({ read: vi.fn().mockRejectedValue(new Error('access denied')), readText });
    await expect(readDesktopClipboard()).rejects.toThrow('access denied');
    expect(readText).toHaveBeenCalledTimes(1);
  });

  it('returns empty text for unsupported item types and reports unavailable browser APIs', async () => {
    clipboard({ read: vi.fn().mockResolvedValue([{ types: ['text/html'] }]) });
    expect(await readDesktopClipboard()).toEqual({ kind: 'text', text: '' });
    Reflect.deleteProperty(navigator, 'clipboard');
    await expect(readDesktopClipboard()).rejects.toThrow('Clipboard API unavailable');
  });
});
