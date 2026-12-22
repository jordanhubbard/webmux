import fs from 'node:fs';
import path from 'node:path';
import { describe, it, expect, beforeAll } from 'vitest';
import {
  createGhosttyWasmFromBytes,
  GhosttyTerminalEngine,
  DEC_MODE_BRACKETED_PASTE,
  DEC_MODE_FOCUS_EVENT,
  STYLE_FLAG_BOLD,
  STYLE_FLAG_INVERSE,
  UNDERLINE_CURLY,
  GhosttyWasmRuntime,
} from '@frontend/terminal/ghosttyWasm';
import { domCodeToGhosttyKey, keyboardEventToGhosttyMods } from '@frontend/terminal/keyMapping';

const wasmPath = path.resolve(import.meta.dirname, '../../webmux/frontend/public/wasm/ghostty-vt.wasm');

describe('GhosttyTerminalEngine (libghostty-vt 1.0 WASM)', () => {
  let runtime: GhosttyWasmRuntime;

  beforeAll(() => {
    const bytes = fs.readFileSync(wasmPath);
    runtime = createGhosttyWasmFromBytes(bytes);
  });

  it('writes VT output, parses SGR styles, and renders cells cleanly', () => {
    const engine = new GhosttyTerminalEngine(runtime, 40, 10);
    try {
      const rang = engine.write('Plain \x1b[1;4:3;38;2;255;100;50mStyled\x1b[0m \x1b[7mInv\x1b[0m');
      expect(rang).toBe(false);

      const frame = engine.updateRenderState(true);
      expect(frame.cols).toBe(40);
      expect(frame.rows).toBe(10);
      expect(frame.changedRows.length).toBe(10);

      const row0 = frame.changedRows[0];
      const text = row0.cells.map(c => c.text || ' ').join('').trimEnd();
      expect(text).toBe('Plain Styled Inv');

      const styledCell = row0.cells[6]; // 'S'
      expect(styledCell.text).toBe('S');
      expect(styledCell.flags & STYLE_FLAG_BOLD).toBeTruthy();
      expect(styledCell.underline).toBe(UNDERLINE_CURLY);
      expect(styledCell.fgR).toBe(255);
      expect(styledCell.fgG).toBe(100);
      expect(styledCell.fgB).toBe(50);

      const invCell = row0.cells[13]; // 'I'
      expect(invCell.text).toBe('I');
      expect(invCell.flags & STYLE_FLAG_INVERSE).toBeTruthy();
      expect(invCell.bgR).toBe(frame.colors.foreground.r);
      expect(invCell.fgR).toBe(frame.colors.background.r);
    } finally {
      engine.dispose();
    }
  });

  it('distinguishes audible BEL from OSC terminator BEL', () => {
    const engine = new GhosttyTerminalEngine(runtime, 40, 10);
    try {
      expect(engine.write('\x1b]0;Window Title\x07')).toBe(false);
      expect(engine.getTitle()).toBe('Window Title');
      expect(engine.write('Alert!\x07')).toBe(true);
    } finally {
      engine.dispose();
    }
  });

  it('manages scrollback, viewport scrolling, and reflow on resize', () => {
    const engine = new GhosttyTerminalEngine(runtime, 40, 5);
    try {
      for (let i = 1; i <= 15; i++) {
        engine.write(`Line ${i}\r\n`);
      }
      const atBottom = engine.getScrollbar();
      expect(atBottom.total).toBeGreaterThan(5);
      expect(atBottom.atBottom).toBe(true);

      engine.scrollLines(-4);
      const scrolled = engine.getScrollbar();
      expect(scrolled.atBottom).toBe(false);
      expect(scrolled.offset).toBe(atBottom.offset - 4);

      engine.scrollToBottom();
      expect(engine.getScrollbar().atBottom).toBe(true);

      expect(engine.resize(20, 8, 8, 16)).toBe(true);
      expect(engine.getDimensions()).toEqual({ cols: 20, rows: 8 });
    } finally {
      engine.dispose();
    }
  });

  it('supports native selection gestures, soft-wrap unwrapping, and copy extraction', () => {
    const engine = new GhosttyTerminalEngine(runtime, 12, 6);
    try {
      // Soft-wrapped long token across two rows
      engine.write('abcdefghijklmnop\r\nhello world_token');
      // Double-click on 'world_token' (row 2, col 8)
      expect(engine.selectionPress(8, 2, 64, 40, 100, false)).toBe(false);
      engine.selectionRelease(8, 2);
      expect(engine.selectionPress(8, 2, 64, 40, 200, false)).toBe(true);
      engine.selectionRelease(8, 2);
      expect(engine.getSelectionText()).toBe('world_token');

      // Triple-click on row 0 selects the full soft-wrapped logical line
      engine.selectionPress(2, 0, 16, 4, 1000, false);
      engine.selectionRelease(2, 0);
      engine.selectionPress(2, 0, 16, 4, 1100, false);
      engine.selectionRelease(2, 0);
      expect(engine.selectionPress(2, 0, 16, 4, 1200, false)).toBe(true);
      engine.selectionRelease(2, 0);
      expect(engine.getSelectionText()).toBe('abcdefghijklmnop');

      engine.clearSelection();
      expect(engine.hasSelection()).toBe(false);
      expect(engine.getSelectionText()).toBe('');

      // Fractional cell widths (e.g. Windows Consolas 14px = 7.70px, rounding to 8)
      // must keep exact left/right cell-half boundaries without shifting by +1 column.
      const winCellW = 7.7;
      engine.reset();
      engine.write('WRAP_BEGIN\r\nREAL_NEWLINE');
      engine.selectionPress(0, 0, 1, 8, 2000, false, winCellW);
      engine.selectionDrag(4, 0, winCellW * 4 + 1, 8, winCellW, 200, false);
      engine.selectionRelease(4, 0);
      expect(engine.getSelectionText()).toBe('WRAP');

      engine.selectionPress(5, 0, winCellW * 5 + 1, 8, 3000, false, winCellW);
      engine.selectionDrag(4, 1, winCellW * 4 + 1, 24, winCellW, 200, false);
      engine.selectionRelease(4, 1);
      expect(engine.getSelectionText()).toBe('BEGIN\nREAL');
    } finally {
      engine.dispose();
    }
  });

  it('neutralizes clipboard control bytes and never falls back to raw input on an encoder error', () => {
    const failingRuntime = new GhosttyWasmRuntime({
      exports: { ...runtime.exports, ghostty_paste_encode: () => -1 },
    });
    const engine = new GhosttyTerminalEngine(runtime, 80, 24);
    const failingEngine = new GhosttyTerminalEngine(failingRuntime, 80, 24);
    try {
      const clipboard = 'α\x1b[201~β';
      expect(engine.encodePaste(clipboard)).toBe('α [201~β');
      engine.write('\x1b[?2004h');
      expect(engine.encodePaste(clipboard)).toBe('\x1b[200~α [201~β\x1b[201~');
      expect(engine.encodePaste('α\nβ')).toBe('\x1b[200~α\nβ\x1b[201~');
      expect(failingEngine.encodePaste(clipboard)).toBe('');
    } finally {
      engine.dispose();
      failingEngine.dispose();
    }
  });

  it('encodes keyboard, mouse, bracketed paste, and focus events according to terminal modes', () => {
    const engine = new GhosttyTerminalEngine(runtime, 80, 24);
    try {
      // Ctrl+C -> ETX (0x03)
      const ctrlC = engine.encodeKey(
        { key: 'c', code: 'KeyC', ctrlKey: true, shiftKey: false, altKey: false, metaKey: false },
        'press',
        true,
      );
      expect(ctrlC).toBe('\x03');

      // Application cursor mode (DECCKM) changes ArrowUp from ESC[A to ESCOA
      expect(
        engine.encodeKey(
          { key: 'ArrowUp', code: 'ArrowUp', ctrlKey: false, shiftKey: false, altKey: false, metaKey: false },
          'press',
          true,
        ),
      ).toBe('\x1b[A');
      engine.write('\x1b[?1h');
      expect(
        engine.encodeKey(
          { key: 'ArrowUp', code: 'ArrowUp', ctrlKey: false, shiftKey: false, altKey: false, metaKey: false },
          'press',
          true,
        ),
      ).toBe('\x1bOA');

      // Bracketed paste mode
      expect(engine.getMode(DEC_MODE_BRACKETED_PASTE)).toBe(false);
      expect(engine.encodePaste('abc')).toBe('abc');
      engine.write('\x1b[?2004h');
      expect(engine.getMode(DEC_MODE_BRACKETED_PASTE)).toBe(true);
      expect(engine.encodePaste('abc')).toBe('\x1b[200~abc\x1b[201~');

      // Focus reporting mode
      expect(engine.getMode(DEC_MODE_FOCUS_EVENT)).toBe(false);
      expect(engine.encodeFocus(true)).toBeNull();
      engine.write('\x1b[?1004h');
      expect(engine.encodeFocus(true)).toBe('\x1b[I');
      expect(engine.encodeFocus(false)).toBe('\x1b[O');

      // SGR Mouse reporting
      engine.write('\x1b[?1000h\x1b[?1006h');
      expect(engine.isMouseTracking()).toBe(true);
      const click = engine.encodeMouse('press', 1, 16, 32, 0, {
        screenWidth: 640,
        screenHeight: 384,
        cellWidth: 8,
        cellHeight: 16,
      });
      expect(click).toBe('\x1b[<0;3;3M');
    } finally {
      engine.dispose();
    }
  });

  it('reads OSC 8 hyperlinks and searches scrollback natively', () => {
    const engine = new GhosttyTerminalEngine(runtime, 60, 10);
    try {
      engine.write('\x1b]8;;https://ghostty.org\x07Ghostty\x1b]8;;\x07\r\n');
      engine.write('alpha needle beta\r\n');
      engine.write('gamma needle delta\r\n');

      expect(engine.getHyperlinkAt(2, 0)).toBe('https://ghostty.org');
      expect(engine.getHyperlinkAt(20, 0)).toBeNull();

      const res = engine.search('needle');
      expect(res.total).toBe(2);
      expect(res.index).toBe(0);
      const matches = engine.getViewportSearchMatches();
      expect(matches.length).toBe(2);
      expect(matches.some(m => m.isSelected)).toBe(true);

      const next = engine.searchNext();
      expect(next.index).toBe(1);
      engine.clearSearch();
      expect(engine.getViewportSearchMatches()).toEqual([]);
    } finally {
      engine.dispose();
    }
  });

  it('refreshes open search highlights when the terminal reflows', () => {
    const engine = new GhosttyTerminalEngine(runtime, 125, 36);
    try {
      // A wide line pushes earlier content into scrollback as it wraps.
      engine.write('needle first\r\n');
      for (let row = 1; row < 34; row++) engine.write('x'.repeat(39) + '\r\n');
      engine.write('needle second\r\n');

      expect(engine.search('needle')).toEqual({ total: 2, index: 0 });
      expect(engine.getViewportSearchMatches()).toHaveLength(2);

      expect(engine.resize(38, 36, 8, 16)).toBe(true);
      expect(engine.getSearchCounts()).toEqual({ total: 2, index: 0 });
      expect(engine.getViewportSearchMatches()).toEqual([
        { startRow: 34, endRow: 34, startCol: 0, endCol: 5, isSelected: true },
      ]);

      expect(engine.searchNext()).toEqual({ total: 2, index: 1 });
      expect(engine.getViewportSearchMatches().some(match => match.isSelected)).toBe(true);
      engine.clearSearch();
      engine.resize(125, 36, 8, 16);
      expect(engine.getViewportSearchMatches()).toEqual([]);
    } finally {
      engine.dispose();
    }
  });

  it('refreshes the open search after the PTY redraws at the new size', () => {
    const engine = new GhosttyTerminalEngine(runtime, 125, 36);
    try {
      engine.write('needle first\r\nneedle second\r\n');
      expect(engine.search('needle')).toEqual({ total: 2, index: 0 });
      expect(engine.getViewportSearchMatches()).toHaveLength(2);

      engine.resize(38, 36, 8, 16);
      // Render the reflow before the PTY's asynchronous response arrives.
      expect(engine.getViewportSearchMatches()).toHaveLength(2);
      engine.write('\x1b[2J\x1b[Hwaiting for redraw');
      expect(engine.getSearchCounts()).toEqual({ total: 0, index: -1 });
      expect(engine.getViewportSearchMatches()).toEqual([]);

      engine.write('\x1b[2J\x1b[Hstatus\r\n');
      engine.write('new needle\r\n');
      expect(engine.getViewportSearchMatches()).toEqual([
        { startRow: 1, endRow: 1, startCol: 4, endCol: 9, isSelected: true },
      ]);
      expect(engine.getSearchCounts()).toEqual({ total: 1, index: 0 });
    } finally {
      engine.dispose();
    }
  });

  it('maps DOM key codes and modifiers accurately', () => {
    expect(domCodeToGhosttyKey('KeyZ', 'z')).toBe(45);
    expect(domCodeToGhosttyKey('Enter', 'Enter')).toBe(58);
    expect(
      keyboardEventToGhosttyMods({
        key: 'a',
        code: 'KeyA',
        shiftKey: true,
        ctrlKey: true,
        altKey: false,
        metaKey: false,
      }),
    ).toBe(3);
  });
});
