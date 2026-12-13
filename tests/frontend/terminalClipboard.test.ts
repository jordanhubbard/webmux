import { afterEach, describe, expect, it, vi } from 'vitest';
import { clipboardFiles, copyDesktopText, quoteTerminalPath, terminalKeyHandler } from '@frontend/utils/terminalClipboard';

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
