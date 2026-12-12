// Maps W3C DOM KeyboardEvent codes & modifiers to libghostty-vt 1.0 constants.

export const GHOSTTY_MODS_SHIFT = 1 << 0;
export const GHOSTTY_MODS_CTRL = 1 << 1;
export const GHOSTTY_MODS_ALT = 1 << 2;
export const GHOSTTY_MODS_SUPER = 1 << 3;
export const GHOSTTY_MODS_CAPS_LOCK = 1 << 4;
export const GHOSTTY_MODS_NUM_LOCK = 1 << 5;
export const GHOSTTY_MODS_SHIFT_SIDE = 1 << 6;
export const GHOSTTY_MODS_CTRL_SIDE = 1 << 7;
export const GHOSTTY_MODS_ALT_SIDE = 1 << 8;
export const GHOSTTY_MODS_SUPER_SIDE = 1 << 9;

export const DOM_CODE_TO_GHOSTTY_KEY: Readonly<Record<string, number>> = {
  Backquote: 1,
  Backslash: 2,
  BracketLeft: 3,
  BracketRight: 4,
  Comma: 5,
  Digit0: 6,
  Digit1: 7,
  Digit2: 8,
  Digit3: 9,
  Digit4: 10,
  Digit5: 11,
  Digit6: 12,
  Digit7: 13,
  Digit8: 14,
  Digit9: 15,
  Equal: 16,
  IntlBackslash: 17,
  IntlRo: 18,
  IntlYen: 19,
  KeyA: 20,
  KeyB: 21,
  KeyC: 22,
  KeyD: 23,
  KeyE: 24,
  KeyF: 25,
  KeyG: 26,
  KeyH: 27,
  KeyI: 28,
  KeyJ: 29,
  KeyK: 30,
  KeyL: 31,
  KeyM: 32,
  KeyN: 33,
  KeyO: 34,
  KeyP: 35,
  KeyQ: 36,
  KeyR: 37,
  KeyS: 38,
  KeyT: 39,
  KeyU: 40,
  KeyV: 41,
  KeyW: 42,
  KeyX: 43,
  KeyY: 44,
  KeyZ: 45,
  Minus: 46,
  Period: 47,
  Quote: 48,
  Semicolon: 49,
  Slash: 50,
  AltLeft: 51,
  AltRight: 52,
  Backspace: 53,
  CapsLock: 54,
  ContextMenu: 55,
  ControlLeft: 56,
  ControlRight: 57,
  Enter: 58,
  MetaLeft: 59,
  MetaRight: 60,
  ShiftLeft: 61,
  ShiftRight: 62,
  Space: 63,
  Tab: 64,
  Convert: 65,
  KanaMode: 66,
  NonConvert: 67,
  Delete: 68,
  End: 69,
  Help: 70,
  Home: 71,
  Insert: 72,
  PageDown: 73,
  PageUp: 74,
  ArrowDown: 75,
  ArrowLeft: 76,
  ArrowRight: 77,
  ArrowUp: 78,
  NumLock: 79,
  Numpad0: 80,
  Numpad1: 81,
  Numpad2: 82,
  Numpad3: 83,
  Numpad4: 84,
  Numpad5: 85,
  Numpad6: 86,
  Numpad7: 87,
  Numpad8: 88,
  Numpad9: 89,
  NumpadAdd: 90,
  NumpadBackspace: 91,
  NumpadClear: 92,
  NumpadClearEntry: 93,
  NumpadComma: 94,
  NumpadDecimal: 95,
  NumpadDivide: 96,
  NumpadEnter: 97,
  NumpadEqual: 98,
  NumpadMemoryAdd: 99,
  NumpadMemoryClear: 100,
  NumpadMemoryRecall: 101,
  NumpadMemoryStore: 102,
  NumpadMemorySubtract: 103,
  NumpadMultiply: 104,
  NumpadParenLeft: 105,
  NumpadParenRight: 106,
  NumpadSubtract: 107,
  NumpadSeparator: 108,
  Escape: 120,
  F1: 121,
  F2: 122,
  F3: 123,
  F4: 124,
  F5: 125,
  F6: 126,
  F7: 127,
  F8: 128,
  F9: 129,
  F10: 130,
  F11: 131,
  F12: 132,
  F13: 133,
  F14: 134,
  F15: 135,
  F16: 136,
  F17: 137,
  F18: 138,
  F19: 139,
  F20: 140,
  F21: 141,
  F22: 142,
  F23: 143,
  F24: 144,
  F25: 145,
  Fn: 146,
  FnLock: 147,
  PrintScreen: 148,
  ScrollLock: 149,
  Pause: 150,
};

const US_UNSHIFTED_CODEPOINT: Readonly<Record<string, number>> = {
  Backquote: 0x60,
  Backslash: 0x5c,
  BracketLeft: 0x5b,
  BracketRight: 0x5d,
  Comma: 0x2c,
  Equal: 0x3d,
  Minus: 0x2d,
  Period: 0x2e,
  Quote: 0x27,
  Semicolon: 0x3b,
  Slash: 0x2f,
  Space: 0x20,
};

export interface KeyEventLike {
  key: string;
  code: string;
  shiftKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
  metaKey: boolean;
  location?: number;
  getModifierState?: (key: string) => boolean;
}

export function domCodeToGhosttyKey(code: string, key: string): number {
  const mapped = DOM_CODE_TO_GHOSTTY_KEY[code];
  if (mapped !== undefined) return mapped;
  if (key.length === 1) {
    const upper = key.toUpperCase();
    if (upper >= 'A' && upper <= 'Z') {
      return 20 + (upper.charCodeAt(0) - 65);
    }
    if (key >= '0' && key <= '9') {
      return 6 + (key.charCodeAt(0) - 48);
    }
  }
  switch (key) {
    case 'Enter': return 58;
    case 'Backspace': return 53;
    case 'Tab': return 64;
    case 'Escape': return 120;
    case 'Delete': return 68;
    case 'Home': return 71;
    case 'End': return 69;
    case 'PageUp': return 74;
    case 'PageDown': return 73;
    case 'Insert': return 72;
    case 'ArrowUp': return 78;
    case 'ArrowDown': return 75;
    case 'ArrowLeft': return 76;
    case 'ArrowRight': return 77;
    case ' ': return 63;
    default: return 0;
  }
}

export function keyboardEventToGhosttyMods(event: KeyEventLike): number {
  let mods = 0;
  if (event.shiftKey) mods |= GHOSTTY_MODS_SHIFT;
  if (event.ctrlKey) mods |= GHOSTTY_MODS_CTRL;
  if (event.altKey) mods |= GHOSTTY_MODS_ALT;
  if (event.metaKey) mods |= GHOSTTY_MODS_SUPER;
  if (event.getModifierState?.('CapsLock')) mods |= GHOSTTY_MODS_CAPS_LOCK;
  if (event.getModifierState?.('NumLock')) mods |= GHOSTTY_MODS_NUM_LOCK;
  if (event.location === 2) {
    if (event.code === 'ShiftRight') mods |= GHOSTTY_MODS_SHIFT_SIDE;
    if (event.code === 'ControlRight') mods |= GHOSTTY_MODS_CTRL_SIDE;
    if (event.code === 'AltRight') mods |= GHOSTTY_MODS_ALT_SIDE;
    if (event.code === 'MetaRight') mods |= GHOSTTY_MODS_SUPER_SIDE;
  }
  return mods;
}

export function mouseEventToGhosttyMods(event: {
  shiftKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
  metaKey: boolean;
}): number {
  let mods = 0;
  if (event.shiftKey) mods |= GHOSTTY_MODS_SHIFT;
  if (event.ctrlKey) mods |= GHOSTTY_MODS_CTRL;
  if (event.altKey) mods |= GHOSTTY_MODS_ALT;
  if (event.metaKey) mods |= GHOSTTY_MODS_SUPER;
  return mods;
}

export function domButtonToGhosttyButton(button: number): number {
  switch (button) {
    case 0: return 1; // LEFT
    case 1: return 3; // MIDDLE
    case 2: return 2; // RIGHT
    case 3: return 8; // EIGHT (browser back)
    case 4: return 9; // NINE (browser forward)
    default: return 0;
  }
}

/** Extract the printable UTF-8 text a key press represents (empty for control/special keys). */
export function keyEventUtf8(event: KeyEventLike): string {
  if (event.key.length === 1) return event.key;
  // Multi-UTF-16-unit single grapheme (e.g. emoji or surrogate pair)
  if (event.key.length === 2 && event.key.charCodeAt(0) >= 0xd800 && event.key.charCodeAt(0) <= 0xdbff) {
    return event.key;
  }
  return '';
}

/** Best-effort unshifted Unicode scalar value for Kitty/legacy key encoding. */
export function keyEventUnshiftedCodepoint(event: KeyEventLike): number {
  if (event.code.startsWith('Key') && event.code.length === 4) {
    return event.code.charCodeAt(3) + 32; // lowercase ASCII letter
  }
  if (event.code.startsWith('Digit') && event.code.length === 6) {
    return event.code.charCodeAt(5);
  }
  const us = US_UNSHIFTED_CODEPOINT[event.code];
  if (us !== undefined) return us;
  const text = keyEventUtf8(event);
  if (text && !event.shiftKey) {
    return text.codePointAt(0) ?? 0;
  }
  return 0;
}

export const MOUSE_SHAPE_TO_CSS: Readonly<Record<number, string>> = {
  0: 'default',
  1: 'context-menu',
  2: 'help',
  3: 'pointer',
  4: 'progress',
  5: 'wait',
  6: 'cell',
  7: 'crosshair',
  8: 'text',
  9: 'vertical-text',
  10: 'alias',
  11: 'copy',
  12: 'move',
  13: 'no-drop',
  14: 'not-allowed',
  15: 'grab',
  16: 'grabbing',
  17: 'all-scroll',
  18: 'col-resize',
  19: 'row-resize',
  20: 'n-resize',
  21: 'e-resize',
  22: 's-resize',
  23: 'w-resize',
  24: 'ne-resize',
  25: 'nw-resize',
  26: 'se-resize',
  27: 'sw-resize',
  28: 'ew-resize',
  29: 'ns-resize',
  30: 'nesw-resize',
  31: 'nwse-resize',
  32: 'zoom-in',
  33: 'zoom-out',
};
