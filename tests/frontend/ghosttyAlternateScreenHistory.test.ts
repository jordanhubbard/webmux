import { readFileSync } from 'node:fs';
import path from 'node:path';
import { expect, it, vi } from 'vitest';
import { AlternateScreenHistory } from '@frontend/terminal/alternateScreenHistory';
import { createGhosttyWasmFromBytes, GhosttyTerminalEngine } from '@frontend/terminal/ghosttyWasm';

it('retains split alternate output across a screen erase and discards it on explicit history erase or exit', () => {
  const runtime = createGhosttyWasmFromBytes(readFileSync(path.resolve(import.meta.dirname,
    '../../webmux/frontend/public/wasm/ghostty-vt.wasm')));
  const createEngine = vi.fn(() => new GhosttyTerminalEngine(runtime, 48, 8));
  const capture = new AlternateScreenHistory(createEngine);
  try {
    capture.write('\x1b]0;title [?1049h\x07');
    expect(capture.engine).toBeNull();
    capture.write('\x1b[?10');
    expect(capture.engine).toBeNull();
    expect(createEngine).not.toHaveBeenCalled();
    capture.write('49h\x1b[31mOLD_HISTORY\x1b[0m\r\n' + 'more rows\r\n'.repeat(40));
    expect(createEngine).toHaveBeenCalledTimes(1);
    const engine = capture.engine;
    if (!engine) throw new Error('Expected an alternate history buffer');
    const dispose = vi.spyOn(engine, 'dispose');
    engine.scrollToTop();
    const first = engine.updateRenderState(true).changedRows[0].cells;
    expect(first.map(c => c.text).join('')).toContain('OLD_HISTORY');
    expect(first[0].fgR).toBeGreaterThan(first[0].fgG);
    capture.write('\x1b[2');
    capture.write('J\x1b[HREDRAW');
    engine.scrollToTop();
    expect(engine.getScrollbar().total).toBeGreaterThan(engine.rows);
    expect(engine.updateRenderState(true).changedRows[0].cells.map(c => c.text).join('')).toContain('OLD_HISTORY');
    capture.write('\x1b[3J');
    engine.scrollToTop();
    expect(engine.getScrollbar().total).toBe(engine.rows);
    expect(engine.updateRenderState(true).changedRows[0].cells.map(c => c.text).join('')).toContain('REDRAW');
    capture.write('\x1b[?1049l');
    expect(capture.engine).toBeNull();
    capture.write('\x1b[?47h');
    expect(capture.engine === engine).toBe(true);
    capture.write('\x1b[?1047l');
    expect(dispose).toHaveBeenCalledTimes(1);
    expect(capture.engine).toBeNull();
  } finally {
    capture.reset();
  }
});


const controls = [
  ['legacy reuse', ['\x1b[?47h', 'ALT', '\x1b[?47l', '\x1b[?47h']],
  ['1047 clear on exit', ['\x1b[?47h', 'ALT', '\x1b[?1047l', '\x1b[?47h']],
  ['1047 reset while primary', ['\x1b[?47h', 'ALT', '\x1b[?47l', '\x1b[?1047l', '\x1b[?47h']],
  ['1049 repeat clears', ['\x1b[?1049h', 'ALT', '\x1b[?1049h']],
  ['padded parameter with C0 and DEL', ['\x1b[?0\x07', '10\x7f49h', 'ALT', '\x1b[?01049l']],
  ['ESC cancels OSC before a redundant set', ['\x1b[?47h', '\x1b]0;label\x1b', '[?47hALT']],
  ['ESC cancels DCS before a redundant set', ['\x1b[?47h', '\x1bPqhello\x1b', '[?47hALT']],
  ['CAN cancels OSC', ['\x1b]0;label\x1b', '\x18\x1b[?1049h', 'ALT']],
] as const;

it.each(controls)('matches the native alternate viewport for %s', (_, chunks) => {
  const runtime = createGhosttyWasmFromBytes(readFileSync(path.resolve(import.meta.dirname,
    '../../webmux/frontend/public/wasm/ghostty-vt.wasm')));
  const create = () => new GhosttyTerminalEngine(runtime, 30, 5, 100);
  const live = create();
  const history = new AlternateScreenHistory(create);
  const visibleText = (engine: GhosttyTerminalEngine) => engine.updateRenderState(true).changedRows
    .map(row => row.cells.map(cell => cell.text).join('').trimEnd());
  try {
    live.write('PRIMARY');
    history.write('PRIMARY');
    for (const chunk of chunks) {
      live.write(chunk);
      history.write(chunk);
      expect(Boolean(history.engine)).toBe(live.isAlternateScreen());
      if (history.engine) expect(visibleText(history.engine)).toEqual(visibleText(live));
    }
  } finally {
    history.reset();
    live.dispose();
  }
});
