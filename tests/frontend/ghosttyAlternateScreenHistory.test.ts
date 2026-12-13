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
    capture.write('\x1b]0;title \x1b[?1049h\x07');
    expect(capture.engine).toBeNull();
    capture.write('\x1b[?10');
    expect(capture.engine).toBeNull();
    expect(createEngine).not.toHaveBeenCalled();
    capture.write('49h\x1b[31mOLD_HISTORY\x1b[0m\r\n' + 'more rows\r\n'.repeat(40));
    expect(createEngine).toHaveBeenCalledTimes(1);
    const engine = createEngine.mock.results[0].value;
    expect(capture.engine).toBe(engine);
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
    expect(dispose).toHaveBeenCalledTimes(1);
    expect(capture.engine).toBeNull();
  } finally {
    capture.reset();
  }
});
