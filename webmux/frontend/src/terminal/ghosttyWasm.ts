// Direct WebAssembly binding to official libghostty-vt 1.0.2 (ghostty-vt.wasm).
// Zero external dependencies; all ABI offsets verified against ghostty_type_json().

import type { TerminalTheme } from '../types';
import {
  domCodeToGhosttyKey,
  keyEventUnshiftedCodepoint,
  keyEventUtf8,
  keyboardEventToGhosttyMods,
  type KeyEventLike,
} from './keyMapping';

// --- Ghostty C ABI Enum Constants (verified via ghostty_type_json schema 1) ---

const TERM_OPT_COLOR_FOREGROUND = 12;
const TERM_OPT_COLOR_BACKGROUND = 13;
const TERM_OPT_COLOR_CURSOR = 14;
const TERM_OPT_COLOR_PALETTE = 15;
const TERM_OPT_SELECTION = 22;
const TERM_OPT_DEFAULT_CURSOR_STYLE = 23;
const TERM_OPT_DEFAULT_CURSOR_BLINK = 24;
const TERM_OPT_SCROLLBACK_MAX_LINES = 29;

const TERM_DATA_COLS = 1;
const TERM_DATA_ROWS = 2;
const TERM_DATA_ACTIVE_SCREEN = 6;
const TERM_DATA_SCROLLBAR = 9;
const TERM_DATA_MOUSE_TRACKING = 11;
const TERM_DATA_TITLE = 12;
const TERM_DATA_SCROLLBACK_ROWS = 15;
const TERM_DATA_MODE = 37;
const TERM_DATA_MOUSE_SHAPE = 41;

const SCROLL_TAG_TOP = 0;
const SCROLL_TAG_BOTTOM = 1;
const SCROLL_TAG_DELTA = 2;
const SCROLL_TAG_ROW = 3;

const RS_DATA_COLS = 1;
const RS_DATA_ROWS = 2;
const RS_DATA_DIRTY = 3;
const RS_DATA_ROW_ITERATOR = 4;
const RS_DATA_CURSOR = 18;
const RS_DATA_COLORS = 19;

const RS_ROW_DATA_DIRTY = 1;
const RS_ROW_DATA_CELLS = 3;
const RS_ROW_DATA_SELECTION = 4;

const RS_CELL_DATA_RAW = 1;
const RS_CELL_DATA_STYLE = 2;
const RS_CELL_DATA_BG_COLOR = 5;
const RS_CELL_DATA_FG_COLOR = 6;
const RS_CELL_DATA_SELECTED = 7;
const RS_CELL_DATA_GRAPHEMES_UTF8 = 9;

const KEY_ENCODER_OPT_MACOS_OPTION_AS_ALT = 7;
const MOUSE_ENCODER_OPT_SIZE = 3;

const FMT_OPT_EMIT = 1;
const FMT_OPT_UNWRAP = 2;
const FMT_OPT_TRIM = 3;
const FMT_OPT_SELECTION = 4;

const GESTURE_EVENT_PRESS = 0;
const GESTURE_EVENT_RELEASE = 1;
const GESTURE_EVENT_DRAG = 2;
const GESTURE_EVENT_AUTOSCROLL_TICK = 3;

const GESTURE_OPT_REF = 1;
const GESTURE_OPT_POSITION = 2;
const GESTURE_OPT_REPEAT_DISTANCE = 3;
const GESTURE_OPT_TIME_NS = 4;
const GESTURE_OPT_REPEAT_INTERVAL_NS = 5;
const GESTURE_OPT_RECTANGLE = 8;
const GESTURE_OPT_GEOMETRY = 9;
const GESTURE_OPT_VIEWPORT = 10;

const GESTURE_DATA_AUTOSCROLL = 3;

const SEARCH_OPT_NEEDLE = 1;
const SEARCH_OPT_SELECT_SCROLL = 4;
const SEARCH_SCROLL_IF_NEEDED = 0;
const SEARCH_SCROLL_NONE = 1;
const SEARCH_DATA_TOTAL_MATCHES = 3;
const SEARCH_DATA_SELECTED_INDEX = 4;
const SEARCH_DATA_SELECTED_MATCH = 5;
const SEARCH_DATA_VIEWPORT_MATCHES = 7;

export const DEC_MODE_MOUSE_X10 = 9;
export const DEC_MODE_MOUSE_NORMAL = 1000;
export const DEC_MODE_MOUSE_BUTTON = 1002;
export const DEC_MODE_MOUSE_ANY = 1003;
export const DEC_MODE_FOCUS_EVENT = 1004;
export const DEC_MODE_ALT_SCROLL = 1007;
export const DEC_MODE_BRACKETED_PASTE = 2004;

export const STYLE_FLAG_BOLD = 1 << 0;
export const STYLE_FLAG_ITALIC = 1 << 1;
export const STYLE_FLAG_FAINT = 1 << 2;
export const STYLE_FLAG_BLINK = 1 << 3;
export const STYLE_FLAG_INVERSE = 1 << 4;
export const STYLE_FLAG_INVISIBLE = 1 << 5;
export const STYLE_FLAG_STRIKETHROUGH = 1 << 6;
export const STYLE_FLAG_OVERLINE = 1 << 7;

export const UNDERLINE_NONE = 0;
export const UNDERLINE_SINGLE = 1;
export const UNDERLINE_DOUBLE = 2;
export const UNDERLINE_CURLY = 3;
export const UNDERLINE_DOTTED = 4;
export const UNDERLINE_DASHED = 5;

export const CELL_WIDE_NARROW = 0;
export const CELL_WIDE_WIDE = 1;
export const CELL_WIDE_SPACER_TAIL = 2;
export const CELL_WIDE_SPACER_HEAD = 3;

export const CURSOR_STYLE_BAR = 0;
export const CURSOR_STYLE_BLOCK = 1;
export const CURSOR_STYLE_UNDERLINE = 2;
export const CURSOR_STYLE_BLOCK_HOLLOW = 3;

export const DIRTY_FALSE = 0;
export const DIRTY_PARTIAL = 1;
export const DIRTY_FULL = 2;

export const AUTOSCROLL_NONE = 0;
export const AUTOSCROLL_UP = 1;
export const AUTOSCROLL_DOWN = 2;

export interface RgbColor {
  r: number;
  g: number;
  b: number;
}

export interface ScrollbarState {
  total: number;
  offset: number;
  len: number;
  atBottom: boolean;
}

export interface RenderCursorState {
  viewportHasValue: boolean;
  x: number;
  y: number;
  wideTail: boolean;
  visible: boolean;
  blinking: boolean;
  passwordInput: boolean;
  style: number;
}

export interface RenderColorsState {
  background: RgbColor;
  foreground: RgbColor;
  cursor: RgbColor;
  cursorHasValue: boolean;
  palette: Uint8Array; // 768 bytes (256 * RGB)
}

export interface RenderCell {
  col: number;
  text: string;
  fgR: number;
  fgG: number;
  fgB: number;
  bgR: number;
  bgG: number;
  bgB: number;
  flags: number;
  underline: number;
  underlineColor: RgbColor | null;
  wide: number;
  hyperlink: boolean;
  selected: boolean;
}

export interface RenderRow {
  y: number;
  dirty: boolean;
  selectionStart: number; // -1 if none
  selectionEnd: number;
  cells: RenderCell[];
}

export interface RenderFrame {
  dirty: number;
  cols: number;
  rows: number;
  colors: RenderColorsState;
  cursor: RenderCursorState;
  changedRows: RenderRow[];
}

export interface MouseSurfaceMetrics {
  screenWidth: number;
  screenHeight: number;
  cellWidth: number;
  cellHeight: number;
  paddingLeft?: number;
  paddingTop?: number;
  paddingRight?: number;
  paddingBottom?: number;
}

export interface SearchMatchSpan {
  startRow: number;
  startCol: number;
  endRow: number;
  endCol: number;
  isSelected: boolean;
}

interface GhosttyWasmExports extends WebAssembly.Exports {
  memory: WebAssembly.Memory;
  ghostty_free(alloc: number, ptr: number, len: number): void;
  ghostty_wasm_alloc(len: number): number;
  ghostty_wasm_free(ptr: number, len: number): void;
  ghostty_wasm_alloc_opaque(): number;
  ghostty_wasm_free_opaque(slot: number): void;
  ghostty_wasm_take_opaque(slot: number): number;
  ghostty_color_palette_default(out: number): void;

  ghostty_terminal_new(alloc: number, outTerm: number, cols: number, rows: number): number;
  ghostty_terminal_free(term: number): void;
  ghostty_terminal_reset(term: number): void;
  ghostty_terminal_resize(term: number, cols: number, rows: number, cellW: number, cellH: number): number;
  ghostty_terminal_set(term: number, opt: number, val: number): number;
  ghostty_terminal_get(term: number, data: number, out: number): number;
  ghostty_terminal_vt_write(term: number, ptr: number, len: number): void;
  ghostty_terminal_scroll_viewport(term: number, behavior: number): number;
  ghostty_terminal_grid_ref(term: number, point: number, outRef: number): number;
  ghostty_terminal_point_from_grid_ref(term: number, ref: number, tag: number, outCoord: number): number;
  ghostty_terminal_select_all(term: number, outSel: number): number;

  ghostty_grid_ref_hyperlink_uri(ref: number, buf: number, bufLen: number, outLen: number): number;

  ghostty_render_state_new(alloc: number, outState: number): number;
  ghostty_render_state_free(state: number): void;
  ghostty_render_state_update(state: number, term: number): number;
  ghostty_render_state_clean(state: number): number;
  ghostty_render_state_get(state: number, data: number, out: number): number;
  ghostty_render_state_row_iterator_new(alloc: number, outIter: number): number;
  ghostty_render_state_row_iterator_free(iter: number): void;
  ghostty_render_state_row_iterator_next(iter: number): number;
  ghostty_render_state_row_get(iter: number, data: number, out: number): number;
  ghostty_render_state_row_cells_new(alloc: number, outCells: number): number;
  ghostty_render_state_row_cells_free(cells: number): void;
  ghostty_render_state_row_cells_next(cells: number): number;
  ghostty_render_state_row_cells_get(cells: number, data: number, out: number): number;

  ghostty_key_encoder_new(alloc: number, outEnc: number): number;
  ghostty_key_encoder_free(enc: number): void;
  ghostty_key_encoder_set(enc: number, opt: number, val: number): number;
  ghostty_key_encoder_set_from_terminal(enc: number, term: number): number;
  ghostty_key_encoder_encode(enc: number, ev: number, buf: number, bufLen: number, outLen: number): number;
  ghostty_key_event_new(alloc: number, outEv: number): number;
  ghostty_key_event_free(ev: number): void;
  ghostty_key_event_set_action(ev: number, action: number): number;
  ghostty_key_event_set_key(ev: number, key: number): number;
  ghostty_key_event_set_mods(ev: number, mods: number): number;
  ghostty_key_event_set_consumed_mods(ev: number, mods: number): number;
  ghostty_key_event_set_composing(ev: number, composing: number): number;
  ghostty_key_event_set_utf8(ev: number, strPtr: number): number;
  ghostty_key_event_set_unshifted_codepoint(ev: number, cp: number): number;

  ghostty_mouse_encoder_new(alloc: number, outEnc: number): number;
  ghostty_mouse_encoder_free(enc: number): void;
  ghostty_mouse_encoder_set(enc: number, opt: number, val: number): number;
  ghostty_mouse_encoder_set_from_terminal(enc: number, term: number): number;
  ghostty_mouse_encoder_reset(enc: number): void;
  ghostty_mouse_encoder_encode(enc: number, ev: number, buf: number, bufLen: number, outLen: number): number;
  ghostty_mouse_event_new(alloc: number, outEv: number): number;
  ghostty_mouse_event_free(ev: number): void;
  ghostty_mouse_event_set_action(ev: number, action: number): number;
  ghostty_mouse_event_set_button(ev: number, button: number): number;
  ghostty_mouse_event_clear_button(ev: number): number;
  ghostty_mouse_event_set_mods(ev: number, mods: number): number;
  ghostty_mouse_event_set_position(ev: number, posPtr: number): number;

  ghostty_paste_encode(data: number, dataLen: number, bracketed: number, buf: number, bufLen: number, outLen: number): number;
  ghostty_focus_encode(ev: number, buf: number, bufLen: number, outLen: number): number;

  ghostty_formatter_terminal_new(alloc: number, outFmt: number, term: number): number;
  ghostty_formatter_set(fmt: number, opt: number, val: number): number;
  ghostty_formatter_format_alloc(fmt: number, alloc: number, outPtr: number, outLen: number): number;
  ghostty_formatter_free(fmt: number): void;

  ghostty_selection_gesture_new(alloc: number, outGest: number): number;
  ghostty_selection_gesture_free(gest: number, term: number): void;
  ghostty_selection_gesture_reset(gest: number, term: number): void;
  ghostty_selection_gesture_event_new(alloc: number, outEv: number, type: number): number;
  ghostty_selection_gesture_event_free(ev: number): void;
  ghostty_selection_gesture_event_set(ev: number, opt: number, val: number): number;
  ghostty_selection_gesture_event(gest: number, term: number, ev: number, outSel: number): number;
  ghostty_selection_gesture_get(gest: number, term: number, data: number, out: number): number;

  ghostty_search_new(alloc: number, outSearch: number, term: number): number;
  ghostty_search_free(search: number): void;
  ghostty_search_set(search: number, opt: number, val: number): number;
  ghostty_search_get(search: number, data: number, out: number): number;
  ghostty_search_run(search: number): number;
  ghostty_search_select_next(search: number): number;
  ghostty_search_select_prev(search: number): number;
}

export class GhosttyWasmRuntime {
  readonly exports: GhosttyWasmExports;
  private cachedBuffer: ArrayBufferLike | null = null;
  private cachedU8: Uint8Array | null = null;
  private cachedDv: DataView | null = null;

  constructor(instance: WebAssembly.Instance) {
    this.exports = instance.exports as GhosttyWasmExports;
  }

  u8(): Uint8Array {
    const buf = this.exports.memory.buffer;
    if (buf !== this.cachedBuffer) {
      this.cachedBuffer = buf;
      this.cachedU8 = new Uint8Array(buf);
      this.cachedDv = new DataView(buf);
    }
    return this.cachedU8!;
  }

  dv(): DataView {
    const buf = this.exports.memory.buffer;
    if (buf !== this.cachedBuffer) {
      this.cachedBuffer = buf;
      this.cachedU8 = new Uint8Array(buf);
      this.cachedDv = new DataView(buf);
    }
    return this.cachedDv!;
  }

  alloc(len: number): number {
    const ptr = this.exports.ghostty_wasm_alloc(len);
    if (ptr === 0 && len > 0) throw new Error(`libghostty-vt wasm out of memory (${len} bytes)`);
    return ptr;
  }

  free(ptr: number, len: number): void {
    if (ptr !== 0 && len > 0) this.exports.ghostty_wasm_free(ptr, len);
  }
}

let defaultRuntimePromise: Promise<GhosttyWasmRuntime> | null = null;

/** Load and cache a shared libghostty-vt WASM runtime instance. */
export function loadGhosttyWasm(url = '/wasm/ghostty-vt.wasm'): Promise<GhosttyWasmRuntime> {
  if (defaultRuntimePromise) return defaultRuntimePromise;
  defaultRuntimePromise = (async () => {
    const response = await fetch(url);
    if (!response.ok) {
      throw new Error(`Failed to load ${url}: HTTP ${response.status}`);
    }
    if (typeof WebAssembly.instantiateStreaming === 'function') {
      try {
        const { instance } = await WebAssembly.instantiateStreaming(response.clone());
        return new GhosttyWasmRuntime(instance);
      } catch {
        // Fall back to arrayBuffer instantiation if streaming is rejected by a proxy MIME header.
      }
    }
    const bytes = await response.arrayBuffer();
    const { instance } = await WebAssembly.instantiate(bytes);
    return new GhosttyWasmRuntime(instance);
  })().catch(err => {
    defaultRuntimePromise = null;
    throw err;
  });
  return defaultRuntimePromise;
}

/** Create a runtime synchronously from raw WASM bytes (ideal for Node/Vitest tests). */
export function createGhosttyWasmFromBytes(bytes: BufferSource): GhosttyWasmRuntime {
  const mod = new WebAssembly.Module(bytes);
  const instance = new WebAssembly.Instance(mod);
  return new GhosttyWasmRuntime(instance);
}

/** Parse CSS hex (#rgb, #rrggbb, #rrggbbaa) or rgb()/rgba() string into RgbColor. */
export function parseCssRgb(value?: string | null): RgbColor | null {
  if (!value) return null;
  const trimmed = value.trim();
  if (trimmed.startsWith('#')) {
    const hex = trimmed.slice(1);
    if (hex.length === 3 || hex.length === 4) {
      const r = parseInt(hex[0] + hex[0], 16);
      const g = parseInt(hex[1] + hex[1], 16);
      const b = parseInt(hex[2] + hex[2], 16);
      if (Number.isFinite(r) && Number.isFinite(g) && Number.isFinite(b)) return { r, g, b };
    } else if (hex.length === 6 || hex.length === 8) {
      const r = parseInt(hex.slice(0, 2), 16);
      const g = parseInt(hex.slice(2, 4), 16);
      const b = parseInt(hex.slice(4, 6), 16);
      if (Number.isFinite(r) && Number.isFinite(g) && Number.isFinite(b)) return { r, g, b };
    }
    return null;
  }
  const m = /^rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)/i.exec(trimmed);
  if (m) {
    return {
      r: Math.min(255, Number(m[1])),
      g: Math.min(255, Number(m[2])),
      b: Math.min(255, Number(m[3])),
    };
  }
  return null;
}

function check(rc: number, op: string): void {
  if (rc < 0) throw new Error(`libghostty-vt ${op} failed with code ${rc}`);
}

const textEncoder = new TextEncoder();
const textDecoder = new TextDecoder('utf-8', { fatal: false });

const THEME_PALETTE_KEYS: (keyof TerminalTheme)[] = [
  'black', 'red', 'green', 'yellow', 'blue', 'magenta', 'cyan', 'white',
  'brightBlack', 'brightRed', 'brightGreen', 'brightYellow', 'brightBlue', 'brightMagenta', 'brightCyan', 'brightWhite',
];

/**
 * High-level stateful terminal emulator backed directly by libghostty-vt 1.0 WASM.
 * Owns terminal grid, scrollback, render state, keyboard/mouse/paste encoders,
 * native Ghostty selection gestures, and scrollback search.
 */
export class GhosttyTerminalEngine {
  private readonly rt: GhosttyWasmRuntime;
  private readonly e: GhosttyWasmExports;
  private readonly slot: number;
  private readonly term: number;
  private readonly renderState: number;
  private readonly rowIter: number;
  private readonly rowCells: number;
  private readonly keyEncoder: number;
  private readonly keyEvent: number;
  private readonly mouseEncoder: number;
  private readonly mouseEvent: number;
  private readonly gesture: number;
  private searchHandle = 0;
  private searchDirty = false;

  // Reusable scratch allocations (freed on dispose)
  private readonly scratch: number; // 1024 bytes general scratch
  private readonly utf8Scratch: number; // 256 bytes cell grapheme UTF-8 scratch
  private readonly encodeBuf: number; // 256 bytes key/mouse encode output
  private readonly activeSelectionBuf: number; // 20 bytes GhosttySelection

  private hasActiveSelection = false;
  private disposed = false;
  private oscScanState: 'normal' | 'esc' | 'osc' = 'normal';

  cols: number;
  rows: number;

  constructor(runtime: GhosttyWasmRuntime, cols = 80, rows = 24, scrollbackLines = 10_000) {
    this.rt = runtime;
    this.e = runtime.exports;
    this.cols = Math.max(1, Math.min(500, cols));
    this.rows = Math.max(1, Math.min(200, rows));

    this.slot = this.e.ghostty_wasm_alloc_opaque();
    if (!this.slot) throw new Error('Failed to allocate opaque handle slot');

    check(this.e.ghostty_terminal_new(0, this.slot, this.cols, this.rows), 'terminal_new');
    this.term = this.e.ghostty_wasm_take_opaque(this.slot);

    check(this.e.ghostty_render_state_new(0, this.slot), 'render_state_new');
    this.renderState = this.e.ghostty_wasm_take_opaque(this.slot);

    check(this.e.ghostty_render_state_row_iterator_new(0, this.slot), 'row_iterator_new');
    this.rowIter = this.e.ghostty_wasm_take_opaque(this.slot);

    check(this.e.ghostty_render_state_row_cells_new(0, this.slot), 'row_cells_new');
    this.rowCells = this.e.ghostty_wasm_take_opaque(this.slot);

    check(this.e.ghostty_key_encoder_new(0, this.slot), 'key_encoder_new');
    this.keyEncoder = this.e.ghostty_wasm_take_opaque(this.slot);

    check(this.e.ghostty_key_event_new(0, this.slot), 'key_event_new');
    this.keyEvent = this.e.ghostty_wasm_take_opaque(this.slot);

    check(this.e.ghostty_mouse_encoder_new(0, this.slot), 'mouse_encoder_new');
    this.mouseEncoder = this.e.ghostty_wasm_take_opaque(this.slot);

    check(this.e.ghostty_mouse_event_new(0, this.slot), 'mouse_event_new');
    this.mouseEvent = this.e.ghostty_wasm_take_opaque(this.slot);

    check(this.e.ghostty_selection_gesture_new(0, this.slot), 'selection_gesture_new');
    this.gesture = this.e.ghostty_wasm_take_opaque(this.slot);

    this.scratch = this.rt.alloc(1024);
    this.utf8Scratch = this.rt.alloc(256);
    this.encodeBuf = this.rt.alloc(256);
    this.activeSelectionBuf = this.rt.alloc(20);

    this.setScrollbackLimit(scrollbackLines);
    this.setDefaultCursor(CURSOR_STYLE_BLOCK, true);
  }

  dispose(): void {
    if (this.disposed) return;
    this.disposed = true;
    if (this.searchHandle) {
      this.e.ghostty_search_free(this.searchHandle);
      this.searchHandle = 0;
    }
    this.e.ghostty_selection_gesture_free(this.gesture, this.term);
    this.e.ghostty_mouse_event_free(this.mouseEvent);
    this.e.ghostty_mouse_encoder_free(this.mouseEncoder);
    this.e.ghostty_key_event_free(this.keyEvent);
    this.e.ghostty_key_encoder_free(this.keyEncoder);
    this.e.ghostty_render_state_row_cells_free(this.rowCells);
    this.e.ghostty_render_state_row_iterator_free(this.rowIter);
    this.e.ghostty_render_state_free(this.renderState);
    this.e.ghostty_terminal_free(this.term);
    this.rt.free(this.activeSelectionBuf, 20);
    this.rt.free(this.encodeBuf, 256);
    this.rt.free(this.utf8Scratch, 256);
    this.rt.free(this.scratch, 1024);
    this.e.ghostty_wasm_free_opaque(this.slot);
  }

  setScrollbackLimit(lines: number): void {
    if (this.disposed) return;
    this.rt.dv().setUint32(this.scratch, Math.max(0, Math.floor(lines)), true);
    this.e.ghostty_terminal_set(this.term, TERM_OPT_SCROLLBACK_MAX_LINES, this.scratch);
    this.searchDirty = this.searchHandle !== 0;
  }

  setDefaultCursor(style: number, blink: boolean): void {
    if (this.disposed) return;
    this.rt.dv().setInt32(this.scratch, style, true);
    this.e.ghostty_terminal_set(this.term, TERM_OPT_DEFAULT_CURSOR_STYLE, this.scratch);
    this.rt.u8()[this.scratch] = blink ? 1 : 0;
    this.e.ghostty_terminal_set(this.term, TERM_OPT_DEFAULT_CURSOR_BLINK, this.scratch);
  }

  setTheme(theme: TerminalTheme): void {
    if (this.disposed) return;
    const setRgb = (opt: number, css?: string) => {
      const rgb = parseCssRgb(css);
      if (!rgb) return;
      const u8 = this.rt.u8();
      u8[this.scratch] = rgb.r;
      u8[this.scratch + 1] = rgb.g;
      u8[this.scratch + 2] = rgb.b;
      this.e.ghostty_terminal_set(this.term, opt, this.scratch);
    };
    setRgb(TERM_OPT_COLOR_FOREGROUND, theme.foreground);
    setRgb(TERM_OPT_COLOR_BACKGROUND, theme.background);
    setRgb(TERM_OPT_COLOR_CURSOR, theme.cursor);

    // Start from Ghostty's default 256-color palette and override ANSI 0..15.
    this.e.ghostty_color_palette_default(this.scratch);
    const u8 = this.rt.u8();
    for (let i = 0; i < THEME_PALETTE_KEYS.length; i++) {
      const rgb = parseCssRgb(theme[THEME_PALETTE_KEYS[i]]);
      if (!rgb) continue;
      const off = this.scratch + i * 3;
      u8[off] = rgb.r;
      u8[off + 1] = rgb.g;
      u8[off + 2] = rgb.b;
    }
    this.e.ghostty_terminal_set(this.term, TERM_OPT_COLOR_PALETTE, this.scratch);
  }

  /** Write raw VT/UTF-8 bytes into the terminal. Returns true if an audible BEL occurred. */
  write(data: string | Uint8Array): boolean {
    if (this.disposed) return false;
    const bytes = typeof data === 'string' ? textEncoder.encode(data) : data;
    if (bytes.length === 0) return false;

    let rangBell = false;
    for (let i = 0; i < bytes.length; i++) {
      const b = bytes[i];
      if (this.oscScanState === 'normal') {
        if (b === 0x1b) this.oscScanState = 'esc';
        else if (b === 0x07) rangBell = true;
      } else if (this.oscScanState === 'esc') {
        if (b === 0x5d) this.oscScanState = 'osc'; // ESC ] starts OSC
        else if (b !== 0x1b) this.oscScanState = 'normal';
      } else {
        // Inside OSC string: BEL (0x07) or ST (ESC \) terminates it without ringing bell.
        if (b === 0x07) this.oscScanState = 'normal';
        else if (b === 0x1b) this.oscScanState = 'esc';
      }
    }

    const ptr = this.rt.alloc(bytes.length);
    try {
      this.rt.u8().set(bytes, ptr);
      this.e.ghostty_terminal_vt_write(this.term, ptr, bytes.length);
      this.searchDirty = this.searchHandle !== 0;
    } finally {
      this.rt.free(ptr, bytes.length);
    }
    return rangBell;
  }

  reset(): void {
    if (this.disposed) return;
    this.oscScanState = 'normal';
    this.clearSelection();
    this.e.ghostty_terminal_reset(this.term);
    this.searchDirty = this.searchHandle !== 0;
    this.e.ghostty_mouse_encoder_reset(this.mouseEncoder);
  }

  resize(cols: number, rows: number, cellWidthPx: number, cellHeightPx: number): boolean {
    if (this.disposed) return false;
    const c = Math.max(2, Math.min(500, Math.floor(cols)));
    const r = Math.max(1, Math.min(200, Math.floor(rows)));
    const cw = Math.max(1, Math.round(cellWidthPx));
    const ch = Math.max(1, Math.round(cellHeightPx));
    if (c === this.cols && r === this.rows) return false;
    check(this.e.ghostty_terminal_resize(this.term, c, r, cw, ch), 'terminal_resize');
    this.cols = c;
    this.rows = r;
    this.searchDirty = this.searchHandle !== 0;
    return true;
  }

  getScrollbar(): ScrollbarState {
    if (this.disposed) return { total: 0, offset: 0, len: 0, atBottom: true };
    const rc = this.e.ghostty_terminal_get(this.term, TERM_DATA_SCROLLBAR, this.scratch);
    if (rc < 0) return { total: this.rows, offset: 0, len: this.rows, atBottom: true };
    const dv = this.rt.dv();
    const total = Number(dv.getBigUint64(this.scratch, true));
    const offset = Number(dv.getBigUint64(this.scratch + 8, true));
    const len = Number(dv.getBigUint64(this.scratch + 16, true));
    return { total, offset, len, atBottom: offset + len >= total };
  }

  scrollLines(delta: number): void {
    if (this.disposed || delta === 0) return;
    this.rt.u8().fill(0, this.scratch, this.scratch + 24);
    const dv = this.rt.dv();
    dv.setInt32(this.scratch, SCROLL_TAG_DELTA, true);
    dv.setInt32(this.scratch + 8, Math.trunc(delta), true);
    this.e.ghostty_terminal_scroll_viewport(this.term, this.scratch);
  }

  scrollToTop(): void {
    if (this.disposed) return;
    this.rt.u8().fill(0, this.scratch, this.scratch + 24);
    this.rt.dv().setInt32(this.scratch, SCROLL_TAG_TOP, true);
    this.e.ghostty_terminal_scroll_viewport(this.term, this.scratch);
  }

  scrollToBottom(): void {
    if (this.disposed) return;
    this.rt.u8().fill(0, this.scratch, this.scratch + 24);
    this.rt.dv().setInt32(this.scratch, SCROLL_TAG_BOTTOM, true);
    this.e.ghostty_terminal_scroll_viewport(this.term, this.scratch);
  }

  scrollToRow(row: number): void {
    if (this.disposed) return;
    this.rt.u8().fill(0, this.scratch, this.scratch + 24);
    const dv = this.rt.dv();
    dv.setInt32(this.scratch, SCROLL_TAG_ROW, true);
    dv.setUint32(this.scratch + 8, Math.max(0, Math.floor(row)), true);
    this.e.ghostty_terminal_scroll_viewport(this.term, this.scratch);
  }

  getMode(modeNumber: number, ansi = false): boolean {
    if (this.disposed) return false;
    const packed = (modeNumber & 0x7fff) | (ansi ? 0x8000 : 0);
    this.rt.dv().setUint16(this.scratch, packed, true);
    this.rt.u8()[this.scratch + 2] = 0;
    const rc = this.e.ghostty_terminal_get(this.term, TERM_DATA_MODE, this.scratch);
    if (rc < 0) return false;
    return this.rt.u8()[this.scratch + 2] !== 0;
  }

  isAlternateScreen(): boolean {
    if (this.disposed) return false;
    const rc = this.e.ghostty_terminal_get(this.term, TERM_DATA_ACTIVE_SCREEN, this.scratch);
    return rc === 0 && this.rt.dv().getInt32(this.scratch, true) === 1;
  }

  isMouseTracking(): boolean {
    if (this.disposed) return false;
    const rc = this.e.ghostty_terminal_get(this.term, TERM_DATA_MOUSE_TRACKING, this.scratch);
    return rc === 0 && this.rt.u8()[this.scratch] !== 0;
  }

  getMouseShape(): number {
    if (this.disposed) return 0;
    const rc = this.e.ghostty_terminal_get(this.term, TERM_DATA_MOUSE_SHAPE, this.scratch);
    return rc === 0 ? this.rt.dv().getInt32(this.scratch, true) : 0;
  }

  getTitle(): string {
    if (this.disposed) return '';
    const rc = this.e.ghostty_terminal_get(this.term, TERM_DATA_TITLE, this.scratch);
    if (rc < 0) return '';
    const dv = this.rt.dv();
    const ptr = dv.getUint32(this.scratch, true);
    const len = dv.getUint32(this.scratch + 4, true);
    if (!ptr || !len) return '';
    return textDecoder.decode(this.rt.u8().subarray(ptr, ptr + len));
  }

  getScrollbackRows(): number {
    if (this.disposed) return 0;
    const rc = this.e.ghostty_terminal_get(this.term, TERM_DATA_SCROLLBACK_ROWS, this.scratch);
    return rc === 0 ? this.rt.dv().getUint32(this.scratch, true) : 0;
  }

  getDimensions(): { cols: number; rows: number } {
    if (this.disposed) return { cols: this.cols, rows: this.rows };
    this.e.ghostty_terminal_get(this.term, TERM_DATA_COLS, this.scratch);
    const cols = this.rt.dv().getUint16(this.scratch, true);
    this.e.ghostty_terminal_get(this.term, TERM_DATA_ROWS, this.scratch);
    const rows = this.rt.dv().getUint16(this.scratch, true);
    return { cols, rows };
  }

  // --- Input Encoding ---

  encodeKey(
    event: KeyEventLike,
    action: 'press' | 'release' | 'repeat',
    macOptionAsAlt: boolean,
  ): string | null {
    if (this.disposed) return null;
    this.e.ghostty_key_encoder_set_from_terminal(this.keyEncoder, this.term);
    this.rt.dv().setInt32(this.scratch, macOptionAsAlt ? 1 : 0, true);
    this.e.ghostty_key_encoder_set(this.keyEncoder, KEY_ENCODER_OPT_MACOS_OPTION_AS_ALT, this.scratch);

    const actionCode = action === 'release' ? 0 : action === 'repeat' ? 2 : 1;
    const keyCode = domCodeToGhosttyKey(event.code, event.key);
    const mods = keyboardEventToGhosttyMods(event);
    const utf8 = keyEventUtf8(event);
    const unshifted = keyEventUnshiftedCodepoint(event);

    this.e.ghostty_key_event_set_action(this.keyEvent, actionCode);
    this.e.ghostty_key_event_set_key(this.keyEvent, keyCode);
    this.e.ghostty_key_event_set_mods(this.keyEvent, mods);
    // Shift is consumed when producing printable shifted characters (e.g. 'A', '!')
    const consumedMods = utf8 && event.shiftKey && !event.ctrlKey && !event.altKey && !event.metaKey
      ? 1 /* GHOSTTY_MODS_SHIFT */
      : 0;
    this.e.ghostty_key_event_set_consumed_mods(this.keyEvent, consumedMods);
    this.e.ghostty_key_event_set_composing(this.keyEvent, 0);
    this.e.ghostty_key_event_set_unshifted_codepoint(this.keyEvent, unshifted);

    let utf8Ptr = 0;
    let utf8Len = 0;
    if (utf8) {
      const encoded = textEncoder.encode(utf8);
      utf8Len = encoded.length;
      utf8Ptr = this.rt.alloc(utf8Len);
      this.rt.u8().set(encoded, utf8Ptr);
    }
    try {
      const dv = this.rt.dv();
      dv.setUint32(this.scratch, utf8Ptr, true);
      dv.setUint32(this.scratch + 4, utf8Len, true);
      this.e.ghostty_key_event_set_utf8(this.keyEvent, this.scratch);

      const lenPtr = this.scratch + 16;
      const rc = this.e.ghostty_key_encoder_encode(this.keyEncoder, this.keyEvent, this.encodeBuf, 256, lenPtr);
      if (rc < 0) return null;
      const written = this.rt.dv().getUint32(lenPtr, true);
      if (written === 0) return null;
      return textDecoder.decode(this.rt.u8().subarray(this.encodeBuf, this.encodeBuf + written));
    } finally {
      if (utf8Ptr) this.rt.free(utf8Ptr, utf8Len);
    }
  }

  encodeMouse(
    action: 'press' | 'release' | 'motion',
    button: number | null,
    xPx: number,
    yPx: number,
    mods: number,
    metrics: MouseSurfaceMetrics,
  ): string | null {
    if (this.disposed || !this.isMouseTracking()) return null;

    this.e.ghostty_mouse_encoder_set_from_terminal(this.mouseEncoder, this.term);
    const dv = this.rt.dv();
    // GhosttyMouseEncoderSize (36 bytes)
    dv.setUint32(this.scratch, 36, true);
    dv.setUint32(this.scratch + 4, Math.max(1, Math.round(metrics.screenWidth)), true);
    dv.setUint32(this.scratch + 8, Math.max(1, Math.round(metrics.screenHeight)), true);
    dv.setUint32(this.scratch + 12, Math.max(1, Math.round(metrics.cellWidth)), true);
    dv.setUint32(this.scratch + 16, Math.max(1, Math.round(metrics.cellHeight)), true);
    dv.setUint32(this.scratch + 20, Math.round(metrics.paddingTop ?? 0), true);
    dv.setUint32(this.scratch + 24, Math.round(metrics.paddingBottom ?? 0), true);
    dv.setUint32(this.scratch + 28, Math.round(metrics.paddingRight ?? 0), true);
    dv.setUint32(this.scratch + 32, Math.round(metrics.paddingLeft ?? 0), true);
    this.e.ghostty_mouse_encoder_set(this.mouseEncoder, MOUSE_ENCODER_OPT_SIZE, this.scratch);

    const actCode = action === 'press' ? 0 : action === 'release' ? 1 : 2;
    this.e.ghostty_mouse_event_set_action(this.mouseEvent, actCode);
    if (button !== null && button > 0) {
      this.e.ghostty_mouse_event_set_button(this.mouseEvent, button);
    } else {
      this.e.ghostty_mouse_event_clear_button(this.mouseEvent);
    }
    this.e.ghostty_mouse_event_set_mods(this.mouseEvent, mods);

    // GhosttyMousePosition (8 bytes: f32 x, f32 y)
    const posPtr = this.scratch + 48;
    dv.setFloat32(posPtr, xPx, true);
    dv.setFloat32(posPtr + 4, yPx, true);
    this.e.ghostty_mouse_event_set_position(this.mouseEvent, posPtr);

    const lenPtr = this.scratch + 64;
    const rc = this.e.ghostty_mouse_encoder_encode(this.mouseEncoder, this.mouseEvent, this.encodeBuf, 256, lenPtr);
    if (rc < 0) return null;
    const written = this.rt.dv().getUint32(lenPtr, true);
    if (written === 0) return null;
    return textDecoder.decode(this.rt.u8().subarray(this.encodeBuf, this.encodeBuf + written));
  }

  encodePaste(text: string): string {
    if (this.disposed || !text) return '';
    const bracketed = this.getMode(DEC_MODE_BRACKETED_PASTE, false);
    const src = textEncoder.encode(text);
    const srcPtr = this.rt.alloc(src.length);
    const outCap = src.length + 32;
    const outPtr = this.rt.alloc(outCap);
    try {
      this.rt.u8().set(src, srcPtr);
      const lenPtr = this.scratch;
      const rc = this.e.ghostty_paste_encode(srcPtr, src.length, bracketed ? 1 : 0, outPtr, outCap, lenPtr);
      if (rc < 0) return '';
      const written = this.rt.dv().getUint32(lenPtr, true);
      return textDecoder.decode(this.rt.u8().subarray(outPtr, outPtr + written));
    } finally {
      this.rt.free(outPtr, outCap);
      this.rt.free(srcPtr, src.length);
    }
  }

  encodeFocus(focused: boolean): string | null {
    if (this.disposed || !this.getMode(DEC_MODE_FOCUS_EVENT, false)) return null;
    const lenPtr = this.scratch;
    const rc = this.e.ghostty_focus_encode(focused ? 0 : 1, this.encodeBuf, 256, lenPtr);
    if (rc < 0) return null;
    const written = this.rt.dv().getUint32(lenPtr, true);
    if (written === 0) return null;
    return textDecoder.decode(this.rt.u8().subarray(this.encodeBuf, this.encodeBuf + written));
  }

  // --- Native Ghostty Selection Gestures & Extraction ---

  private viewportGridRef(col: number, row: number, outRefPtr: number): boolean {
    const pointPtr = this.scratch + 256;
    this.rt.u8().fill(0, pointPtr, pointPtr + 24);
    const dv = this.rt.dv();
    dv.setInt32(pointPtr, 1 /* VIEWPORT */, true);
    dv.setUint16(pointPtr + 8, Math.max(0, Math.min(this.cols - 1, col)), true);
    dv.setUint32(pointPtr + 12, Math.max(0, Math.min(this.rows - 1, row)), true);
    return this.e.ghostty_terminal_grid_ref(this.term, pointPtr, outRefPtr) === 0;
  }

  private applySelectionBuffer(valid: boolean): void {
    this.hasActiveSelection = valid;
    this.e.ghostty_terminal_set(this.term, TERM_OPT_SELECTION, valid ? this.activeSelectionBuf : 0);
  }

  selectionPress(
    col: number,
    row: number,
    xPx: number,
    yPx: number,
    timeMs: number,
    _rectangle = false,
    cellWidthPx?: number,
  ): boolean {
    if (this.disposed) return false;
    const refPtr = this.scratch;
    if (!this.viewportGridRef(col, row, refPtr)) return false;
    const cellWidthInt = cellWidthPx ? Math.max(1, Math.round(cellWidthPx)) : 0;
    const scaledX = cellWidthPx && cellWidthPx > 0 ? (xPx / cellWidthPx) * cellWidthInt : xPx;

    check(this.e.ghostty_selection_gesture_event_new(0, this.slot, GESTURE_EVENT_PRESS), 'gesture_ev_press');
    const ev = this.e.ghostty_wasm_take_opaque(this.slot);
    try {
      this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_REF, refPtr);

      const posPtr = this.scratch + 32;
      this.rt.dv().setFloat64(posPtr, scaledX, true);
      this.rt.dv().setFloat64(posPtr + 8, yPx, true);
      this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_POSITION, posPtr);

      const distPtr = this.scratch + 48;
      this.rt.dv().setFloat64(distPtr, 8.0, true);
      this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_REPEAT_DISTANCE, distPtr);

      const timePtr = this.scratch + 56;
      this.rt.dv().setBigUint64(timePtr, BigInt(Math.max(0, Math.round(timeMs))) * 1_000_000n, true);
      this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_TIME_NS, timePtr);

      const intervalPtr = this.scratch + 64;
      this.rt.dv().setBigUint64(intervalPtr, 500_000_000n, true);
      this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_REPEAT_INTERVAL_NS, intervalPtr);

      const rc = this.e.ghostty_selection_gesture_event(this.gesture, this.term, ev, this.activeSelectionBuf);
      if (rc === 0) {
        this.applySelectionBuffer(true);
        return true;
      }
      this.applySelectionBuffer(false);
      return false;
    } finally {
      this.e.ghostty_selection_gesture_event_free(ev);
    }
  }

  selectionDrag(
    col: number,
    row: number,
    xPx: number,
    yPx: number,
    cellWidthPx: number,
    screenHeightPx: number,
    rectangle: boolean,
  ): { hasSelection: boolean; autoscroll: number } {
    if (this.disposed) return { hasSelection: false, autoscroll: AUTOSCROLL_NONE };
    const refPtr = this.scratch;
    if (!this.viewportGridRef(col, row, refPtr)) {
      return { hasSelection: this.hasActiveSelection, autoscroll: AUTOSCROLL_NONE };
    }

    const cellWidthInt = Math.max(1, Math.round(cellWidthPx));
    const scaledX = cellWidthPx > 0 ? (xPx / cellWidthPx) * cellWidthInt : xPx;

    check(this.e.ghostty_selection_gesture_event_new(0, this.slot, GESTURE_EVENT_DRAG), 'gesture_ev_drag');
    const ev = this.e.ghostty_wasm_take_opaque(this.slot);
    try {
      this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_REF, refPtr);

      const posPtr = this.scratch + 32;
      this.rt.dv().setFloat64(posPtr, scaledX, true);
      this.rt.dv().setFloat64(posPtr + 8, yPx, true);
      this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_POSITION, posPtr);

      const geomPtr = this.scratch + 64;
      const dv = this.rt.dv();
      dv.setUint32(geomPtr, this.cols, true);
      dv.setUint32(geomPtr + 4, cellWidthInt, true);
      dv.setUint32(geomPtr + 8, 0, true);
      dv.setUint32(geomPtr + 12, Math.max(1, Math.round(screenHeightPx)), true);
      this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_GEOMETRY, geomPtr);

      const rectPtr = this.scratch + 96;
      this.rt.u8()[rectPtr] = rectangle ? 1 : 0;
      this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_RECTANGLE, rectPtr);

      const rc = this.e.ghostty_selection_gesture_event(this.gesture, this.term, ev, this.activeSelectionBuf);
      if (rc === 0) {
        this.applySelectionBuffer(true);
      }
      let autoscroll = AUTOSCROLL_NONE;
      const autoPtr = this.scratch + 112;
      if (this.e.ghostty_selection_gesture_get(this.gesture, this.term, GESTURE_DATA_AUTOSCROLL, autoPtr) === 0) {
        autoscroll = this.rt.dv().getInt32(autoPtr, true);
      }
      return { hasSelection: this.hasActiveSelection, autoscroll };
    } finally {
      this.e.ghostty_selection_gesture_event_free(ev);
    }
  }

  selectionAutoscrollTick(
    col: number,
    row: number,
    xPx: number,
    yPx: number,
    cellWidthPx: number,
    screenHeightPx: number,
    rectangle: boolean,
  ): boolean {
    if (this.disposed) return false;
    check(this.e.ghostty_selection_gesture_event_new(0, this.slot, GESTURE_EVENT_AUTOSCROLL_TICK), 'gesture_ev_tick');
    const ev = this.e.ghostty_wasm_take_opaque(this.slot);
    try {
      const vpPtr = this.scratch;
      const dv = this.rt.dv();
      dv.setUint16(vpPtr, Math.max(0, Math.min(this.cols - 1, col)), true);
      dv.setUint32(vpPtr + 4, Math.max(0, Math.min(this.rows - 1, row)), true);
      this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_VIEWPORT, vpPtr);

      const cellWidthInt = Math.max(1, Math.round(cellWidthPx));
      const scaledX = cellWidthPx > 0 ? (xPx / cellWidthPx) * cellWidthInt : xPx;

      const posPtr = this.scratch + 32;
      dv.setFloat64(posPtr, scaledX, true);
      dv.setFloat64(posPtr + 8, yPx, true);
      this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_POSITION, posPtr);

      const geomPtr = this.scratch + 64;
      dv.setUint32(geomPtr, this.cols, true);
      dv.setUint32(geomPtr + 4, cellWidthInt, true);
      dv.setUint32(geomPtr + 8, 0, true);
      dv.setUint32(geomPtr + 12, Math.max(1, Math.round(screenHeightPx)), true);
      this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_GEOMETRY, geomPtr);

      const rectPtr = this.scratch + 96;
      this.rt.u8()[rectPtr] = rectangle ? 1 : 0;
      this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_RECTANGLE, rectPtr);

      const rc = this.e.ghostty_selection_gesture_event(this.gesture, this.term, ev, this.activeSelectionBuf);
      if (rc === 0) {
        this.applySelectionBuffer(true);
        return true;
      }
      return false;
    } finally {
      this.e.ghostty_selection_gesture_event_free(ev);
    }
  }

  selectionRelease(col?: number, row?: number): void {
    if (this.disposed) return;
    check(this.e.ghostty_selection_gesture_event_new(0, this.slot, GESTURE_EVENT_RELEASE), 'gesture_ev_release');
    const ev = this.e.ghostty_wasm_take_opaque(this.slot);
    try {
      if (col !== undefined && row !== undefined) {
        const refPtr = this.scratch;
        if (this.viewportGridRef(col, row, refPtr)) {
          this.e.ghostty_selection_gesture_event_set(ev, GESTURE_OPT_REF, refPtr);
        }
      }
      this.e.ghostty_selection_gesture_event(this.gesture, this.term, ev, 0);
    } finally {
      this.e.ghostty_selection_gesture_event_free(ev);
    }
  }

  selectAll(): boolean {
    if (this.disposed) return false;
    const rc = this.e.ghostty_terminal_select_all(this.term, this.activeSelectionBuf);
    if (rc === 0) {
      this.applySelectionBuffer(true);
      return true;
    }
    return false;
  }

  clearSelection(): void {
    if (this.disposed) return;
    this.e.ghostty_selection_gesture_reset(this.gesture, this.term);
    if (this.hasActiveSelection) {
      this.applySelectionBuffer(false);
    }
  }

  hasSelection(): boolean {
    return this.hasActiveSelection;
  }

  /** Extract selected text using Ghostty's native formatter (proper soft-wrap unwrapping & trimming). */
  getSelectionText(): string {
    if (this.disposed || !this.hasActiveSelection) return '';
    check(this.e.ghostty_formatter_terminal_new(0, this.slot, this.term), 'formatter_new');
    const fmt = this.e.ghostty_wasm_take_opaque(this.slot);
    try {
      this.rt.dv().setInt32(this.scratch, 0 /* PLAIN */, true);
      this.e.ghostty_formatter_set(fmt, FMT_OPT_EMIT, this.scratch);
      this.rt.u8()[this.scratch] = 1;
      this.e.ghostty_formatter_set(fmt, FMT_OPT_UNWRAP, this.scratch);
      this.e.ghostty_formatter_set(fmt, FMT_OPT_TRIM, this.scratch);
      this.e.ghostty_formatter_set(fmt, FMT_OPT_SELECTION, this.activeSelectionBuf);

      const outPtrPtr = this.scratch + 16;
      const outLenPtr = this.scratch + 20;
      const rc = this.e.ghostty_formatter_format_alloc(fmt, 0, outPtrPtr, outLenPtr);
      if (rc < 0) return '';
      const dv = this.rt.dv();
      const ptr = dv.getUint32(outPtrPtr, true);
      const len = dv.getUint32(outLenPtr, true);
      try {
        if (!ptr || !len) return '';
        return textDecoder.decode(this.rt.u8().subarray(ptr, ptr + len));
      } finally {
        if (ptr) this.e.ghostty_free(0, ptr, len);
      }
    } finally {
      this.e.ghostty_formatter_free(fmt);
    }
  }

  /** Read OSC 8 hyperlink URI at a viewport cell, if any. */
  getHyperlinkAt(col: number, row: number): string | null {
    if (this.disposed) return null;
    const refPtr = this.scratch;
    if (!this.viewportGridRef(col, row, refPtr)) return null;
    const lenPtr = this.scratch + 16;
    const rc = this.e.ghostty_grid_ref_hyperlink_uri(refPtr, this.utf8Scratch, 256, lenPtr);
    if (rc === 0) {
      const len = this.rt.dv().getUint32(lenPtr, true);
      if (len === 0) return null;
      return textDecoder.decode(this.rt.u8().subarray(this.utf8Scratch, this.utf8Scratch + len));
    }
    if (rc === -3 /* OUT_OF_SPACE */) {
      const needed = this.rt.dv().getUint32(lenPtr, true);
      if (needed === 0 || needed > 8192) return null;
      const big = this.rt.alloc(needed);
      try {
        if (this.e.ghostty_grid_ref_hyperlink_uri(refPtr, big, needed, lenPtr) === 0) {
          return textDecoder.decode(this.rt.u8().subarray(big, big + needed));
        }
      } finally {
        this.rt.free(big, needed);
      }
    }
    return null;
  }

  // --- Native Ghostty Scrollback Search ---

  private ensureSearch(): number {
    if (!this.searchHandle) {
      check(this.e.ghostty_search_new(0, this.slot, this.term), 'search_new');
      this.searchHandle = this.e.ghostty_wasm_take_opaque(this.slot);
    }
    return this.searchHandle;
  }

  private refreshSearch(): void {
    const handle = this.searchHandle;
    if (!handle || !this.searchDirty) return;
    // Coalesce reflow and PTY writes until the renderer or navigation needs matches.
    this.e.ghostty_search_run(handle);
    this.searchDirty = false;
    // Grid changes can invalidate the selected match. Select the newest result
    // without moving the viewport; explicit navigation can still scroll.
    const { total, index } = this.readSearchCounts();
    if (total === 0 || index >= 0) return;
    this.rt.dv().setInt32(this.scratch, SEARCH_SCROLL_NONE, true);
    this.e.ghostty_search_set(handle, SEARCH_OPT_SELECT_SCROLL, this.scratch);
    this.e.ghostty_search_select_next(handle);
    this.rt.dv().setInt32(this.scratch, SEARCH_SCROLL_IF_NEEDED, true);
    this.e.ghostty_search_set(handle, SEARCH_OPT_SELECT_SCROLL, this.scratch);
  }

  search(query: string): { total: number; index: number } {
    if (this.disposed) return { total: 0, index: -1 };
    if (!query) {
      this.clearSearch();
      return { total: 0, index: -1 };
    }
    const h = this.ensureSearch();
    const bytes = textEncoder.encode(query);
    const ptr = this.rt.alloc(bytes.length);
    try {
      this.rt.u8().set(bytes, ptr);
      const dv = this.rt.dv();
      dv.setUint32(this.scratch, ptr, true);
      dv.setUint32(this.scratch + 4, bytes.length, true);
      this.e.ghostty_search_set(h, SEARCH_OPT_NEEDLE, this.scratch);
      this.e.ghostty_search_run(h);
      this.searchDirty = false;
      this.e.ghostty_search_select_next(h);
    } finally {
      this.rt.free(ptr, bytes.length);
    }
    return this.getSearchCounts();
  }

  searchNext(): { total: number; index: number } {
    if (this.disposed || !this.searchHandle) return { total: 0, index: -1 };
    this.refreshSearch();
    this.e.ghostty_search_select_next(this.searchHandle);
    return this.getSearchCounts();
  }

  searchPrev(): { total: number; index: number } {
    if (this.disposed || !this.searchHandle) return { total: 0, index: -1 };
    this.refreshSearch();
    this.e.ghostty_search_select_prev(this.searchHandle);
    return this.getSearchCounts();
  }

  clearSearch(): void {
    if (this.disposed || !this.searchHandle) return;
    this.e.ghostty_search_free(this.searchHandle);
    this.searchHandle = 0;
    this.searchDirty = false;
  }

  getSearchCounts(): { total: number; index: number } {
    this.refreshSearch();
    return this.readSearchCounts();
  }

  private readSearchCounts(): { total: number; index: number } {
    if (!this.searchHandle) return { total: 0, index: -1 };
    const totalRc = this.e.ghostty_search_get(this.searchHandle, SEARCH_DATA_TOTAL_MATCHES, this.scratch);
    const total = totalRc === 0 ? this.rt.dv().getUint32(this.scratch, true) : 0;
    const idxRc = this.e.ghostty_search_get(this.searchHandle, SEARCH_DATA_SELECTED_INDEX, this.scratch + 4);
    const index = idxRc === 0 ? this.rt.dv().getUint32(this.scratch + 4, true) : -1;
    return { total, index };
  }

  getViewportSearchMatches(): SearchMatchSpan[] {
    if (this.disposed || !this.searchHandle) return [];
    this.refreshSearch();
    const maxMatches = 256;
    const arrBytes = maxMatches * 20; // GhosttySelection is 20 bytes
    const arrPtr = this.rt.alloc(arrBytes);
    try {
      const dv = this.rt.dv();
      // GhosttySelectionBuffer (12 bytes): ptr@0, cap@4, len@8
      dv.setUint32(this.scratch, arrPtr, true);
      dv.setUint32(this.scratch + 4, maxMatches, true);
      dv.setUint32(this.scratch + 8, 0, true);
      const rc = this.e.ghostty_search_get(this.searchHandle, SEARCH_DATA_VIEWPORT_MATCHES, this.scratch);
      if (rc < 0 && rc !== -3) return [];
      const count = Math.min(maxMatches, this.rt.dv().getUint32(this.scratch + 8, true));
      if (count === 0) return [];

      // Also fetch selected match to distinguish active highlight
      const selPtr = this.scratch + 32;
      const hasSel = this.e.ghostty_search_get(this.searchHandle, SEARCH_DATA_SELECTED_MATCH, selPtr) === 0;
      const selStartCoord = this.scratch + 64;
      const selEndCoord = this.scratch + 72;
      let selSR = -1, selSC = -1, selER = -1, selEC = -1;
      if (hasSel
        && this.e.ghostty_terminal_point_from_grid_ref(this.term, selPtr, 1 /* VIEWPORT */, selStartCoord) === 0
        && this.e.ghostty_terminal_point_from_grid_ref(this.term, selPtr + 8, 1 /* VIEWPORT */, selEndCoord) === 0) {
        const d2 = this.rt.dv();
        selSC = d2.getUint16(selStartCoord, true);
        selSR = d2.getUint32(selStartCoord + 4, true);
        selEC = d2.getUint16(selEndCoord, true);
        selER = d2.getUint32(selEndCoord + 4, true);
      }

      const out: SearchMatchSpan[] = [];
      const c1 = this.scratch + 80;
      const c2 = this.scratch + 88;
      for (let i = 0; i < count; i++) {
        const item = arrPtr + i * 20;
        if (this.e.ghostty_terminal_point_from_grid_ref(this.term, item, 1, c1) !== 0) continue;
        if (this.e.ghostty_terminal_point_from_grid_ref(this.term, item + 8, 1, c2) !== 0) continue;
        const d2 = this.rt.dv();
        const startCol = d2.getUint16(c1, true);
        const startRow = d2.getUint32(c1 + 4, true);
        const endCol = d2.getUint16(c2, true);
        const endRow = d2.getUint32(c2 + 4, true);
        const isSelected = startRow === selSR && startCol === selSC && endRow === selER && endCol === selEC;
        out.push({ startRow, startCol, endRow, endCol, isSelected });
      }
      return out;
    } finally {
      this.rt.free(arrPtr, arrBytes);
    }
  }

  // --- Render State Extraction ---

  updateRenderState(forceFull = false): RenderFrame {
    check(this.e.ghostty_render_state_update(this.renderState, this.term), 'render_state_update');

    this.e.ghostty_render_state_get(this.renderState, RS_DATA_DIRTY, this.scratch);
    let dirty = this.rt.dv().getInt32(this.scratch, true);
    if (forceFull) dirty = DIRTY_FULL;

    this.e.ghostty_render_state_get(this.renderState, RS_DATA_COLS, this.scratch);
    const cols = this.rt.dv().getUint16(this.scratch, true);
    this.e.ghostty_render_state_get(this.renderState, RS_DATA_ROWS, this.scratch);
    const rows = this.rt.dv().getUint16(this.scratch, true);

    // Colors struct (784 bytes: size@0, bg@4, fg@7, cursor@10, cursor_has_value@13, palette@14[768])
    this.rt.u8().fill(0, this.scratch, this.scratch + 784);
    this.rt.dv().setUint32(this.scratch, 784, true);
    this.e.ghostty_render_state_get(this.renderState, RS_DATA_COLORS, this.scratch);
    const u8c = this.rt.u8();
    const colors: RenderColorsState = {
      background: { r: u8c[this.scratch + 4], g: u8c[this.scratch + 5], b: u8c[this.scratch + 6] },
      foreground: { r: u8c[this.scratch + 7], g: u8c[this.scratch + 8], b: u8c[this.scratch + 9] },
      cursor: { r: u8c[this.scratch + 10], g: u8c[this.scratch + 11], b: u8c[this.scratch + 12] },
      cursorHasValue: u8c[this.scratch + 13] !== 0,
      palette: u8c.slice(this.scratch + 14, this.scratch + 14 + 768),
    };

    // Cursor struct (20 bytes)
    const curOff = this.scratch + 800;
    this.rt.u8().fill(0, curOff, curOff + 20);
    this.rt.dv().setUint32(curOff, 20, true);
    this.e.ghostty_render_state_get(this.renderState, RS_DATA_CURSOR, curOff);
    const dvc = this.rt.dv();
    const u8cur = this.rt.u8();
    const cursor: RenderCursorState = {
      viewportHasValue: u8cur[curOff + 4] !== 0,
      x: dvc.getUint16(curOff + 6, true),
      y: dvc.getUint16(curOff + 8, true),
      wideTail: u8cur[curOff + 10] !== 0,
      visible: u8cur[curOff + 11] !== 0,
      blinking: u8cur[curOff + 12] !== 0,
      passwordInput: u8cur[curOff + 13] !== 0,
      style: dvc.getInt32(curOff + 16, true),
    };

    const changedRows: RenderRow[] = [];
    if (dirty !== DIRTY_FALSE) {
      const iterPtr = this.scratch;
      this.rt.dv().setUint32(iterPtr, this.rowIter, true);
      check(this.e.ghostty_render_state_get(this.renderState, RS_DATA_ROW_ITERATOR, iterPtr), 'rs_get_row_iter');

      const cellsPtr = this.scratch + 8;
      const dirtyPtr = this.scratch + 16;
      const selPtr = this.scratch + 24;
      const rawPtr = this.scratch + 40; // 8 bytes u64
      const stylePtr = this.scratch + 48; // 16 bytes GhosttyStyle
      const fgPtr = this.scratch + 64; // 3 bytes
      const bgPtr = this.scratch + 68; // 3 bytes
      const selCellPtr = this.scratch + 72; // 1 byte
      const bufStructPtr = this.scratch + 80; // 12 bytes GhosttyBuffer

      let y = 0;
      while (this.e.ghostty_render_state_row_iterator_next(this.rowIter)) {
        this.e.ghostty_render_state_row_get(this.rowIter, RS_ROW_DATA_DIRTY, dirtyPtr);
        const rowDirty = this.rt.u8()[dirtyPtr] !== 0;

        if (dirty === DIRTY_FULL || rowDirty) {
          this.rt.dv().setUint32(selPtr, 8, true);
          let selectionStart = -1;
          let selectionEnd = -1;
          if (this.e.ghostty_render_state_row_get(this.rowIter, RS_ROW_DATA_SELECTION, selPtr) === 0) {
            selectionStart = this.rt.dv().getUint16(selPtr + 4, true);
            selectionEnd = this.rt.dv().getUint16(selPtr + 6, true);
          }

          this.rt.dv().setUint32(cellsPtr, this.rowCells, true);
          this.e.ghostty_render_state_row_get(this.rowIter, RS_ROW_DATA_CELLS, cellsPtr);

          const cells: RenderCell[] = [];
          let col = 0;
          while (this.e.ghostty_render_state_row_cells_next(this.rowCells)) {
            this.e.ghostty_render_state_row_cells_get(this.rowCells, RS_CELL_DATA_RAW, rawPtr);
            const rawBits = this.rt.dv().getBigUint64(rawPtr, true);
            const wide = Number((rawBits >> 42n) & 3n);
            const hyperlink = ((rawBits >> 45n) & 1n) !== 0n;

            this.e.ghostty_render_state_row_cells_get(this.rowCells, RS_CELL_DATA_STYLE, stylePtr);
            const dv = this.rt.dv();
            const u8 = this.rt.u8();
            const flags = dv.getUint16(stylePtr + 12, true);
            const underline = (flags >> 8) & 0x7;

            let underlineColor: RgbColor | null = null;
            const ulTag = u8[stylePtr + 8];
            if (ulTag === 1) {
              const pIdx = u8[stylePtr + 9] * 3;
              underlineColor = {
                r: colors.palette[pIdx],
                g: colors.palette[pIdx + 1],
                b: colors.palette[pIdx + 2],
              };
            } else if (ulTag === 2) {
              underlineColor = {
                r: u8[stylePtr + 9],
                g: u8[stylePtr + 10],
                b: u8[stylePtr + 11],
              };
            }

            const hasFg = this.e.ghostty_render_state_row_cells_get(this.rowCells, RS_CELL_DATA_FG_COLOR, fgPtr) === 0;
            const hasBg = this.e.ghostty_render_state_row_cells_get(this.rowCells, RS_CELL_DATA_BG_COLOR, bgPtr) === 0;
            this.e.ghostty_render_state_row_cells_get(this.rowCells, RS_CELL_DATA_SELECTED, selCellPtr);
            const u8Now = this.rt.u8();

            let fgR = hasFg ? u8Now[fgPtr] : colors.foreground.r;
            let fgG = hasFg ? u8Now[fgPtr + 1] : colors.foreground.g;
            let fgB = hasFg ? u8Now[fgPtr + 2] : colors.foreground.b;
            let bgR = hasBg ? u8Now[bgPtr] : colors.background.r;
            let bgG = hasBg ? u8Now[bgPtr + 1] : colors.background.g;
            let bgB = hasBg ? u8Now[bgPtr + 2] : colors.background.b;

            if (flags & STYLE_FLAG_INVERSE) {
              const tr = fgR, tg = fgG, tb = fgB;
              fgR = bgR; fgG = bgG; fgB = bgB;
              bgR = tr; bgG = tg; bgB = tb;
            }

            // Read UTF-8 grapheme cluster
            const dvNow = this.rt.dv();
            dvNow.setUint32(bufStructPtr, this.utf8Scratch, true);
            dvNow.setUint32(bufStructPtr + 4, 256, true);
            dvNow.setUint32(bufStructPtr + 8, 0, true);
            this.e.ghostty_render_state_row_cells_get(this.rowCells, RS_CELL_DATA_GRAPHEMES_UTF8, bufStructPtr);
            const uLen = this.rt.dv().getUint32(bufStructPtr + 8, true);
            const text = uLen > 0
              ? textDecoder.decode(this.rt.u8().subarray(this.utf8Scratch, this.utf8Scratch + Math.min(uLen, 256)))
              : '';

            cells.push({
              col,
              text,
              fgR,
              fgG,
              fgB,
              bgR,
              bgG,
              bgB,
              flags,
              underline,
              underlineColor,
              wide,
              hyperlink,
              selected: u8Now[selCellPtr] !== 0,
            });
            col++;
          }

          changedRows.push({
            y,
            dirty: rowDirty,
            selectionStart,
            selectionEnd,
            cells,
          });
        }
        y++;
      }

      this.e.ghostty_render_state_clean(this.renderState);
    }

    return { dirty, cols, rows, colors, cursor, changedRows };
  }
}
