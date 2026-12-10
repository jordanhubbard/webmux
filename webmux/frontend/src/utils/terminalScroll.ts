// Helpers for scrolling a terminal by pages, used by the touch scroll strip.
import type { IDisposable, Terminal } from '@xterm/xterm';

type ScrollbackBuffer = {
  lines: { maxLength: number };
  _getCorrectBufferLength(rows: number): number;
};

/** Keep lines that scroll off the alternate screen in the viewer. Only change
 * buffer capacity. The alternate screen keeps its cursor and resize rules. */
export function installAlternateScrollback(term: Terminal): IDisposable {
  const core = (term as unknown as { _core?: {
    buffers?: { normal: ScrollbackBuffer; alt: ScrollbackBuffer };
    _inputHandler?: { eraseInDisplay(params: { params: number[] }): void };
  } })._core;
  const input = core?._inputHandler;
  if (typeof input?.eraseInDisplay !== 'function') return { dispose() {} };
  let installed: ScrollbackBuffer | undefined;
  const extend = () => {
    const buffers = core?.buffers;
    if (!buffers || buffers.alt === installed) return;
    const { alt, normal } = buffers;
    if (typeof normal._getCorrectBufferLength !== 'function' || typeof alt._getCorrectBufferLength !== 'function' || alt.lines.maxLength !== term.rows) return;
    alt._getCorrectBufferLength = rows => normal._getCorrectBufferLength(rows);
    alt.lines.maxLength = alt._getCorrectBufferLength(term.rows);
    installed = alt;
  };
  extend();
  // RIS and the transport's snapshot reset replace the underlying buffers.
  const buffers = term.buffer.onBufferChange(extend);
  const clear = term.parser.registerCsiHandler({ final: 'J' }, params => {
    // A full alternate-screen redraw starts a fresh screen. Drop stale
    // history before applying the erase, including when replaying a snapshot.
    if (params[0] === 2 && term.buffer.active.type === 'alternate' && term.buffer.active.baseY > 0) {
      input.eraseInDisplay({ params: [3] });
    }
    return false;
  });
  return { dispose() { buffers.dispose(); clear.dispose(); } };
}

// A minimal mutable holder, compatible with React's MutableRefObject<boolean>.
export interface BooleanRef {
  current: boolean;
}

// Standard Page Up / Page Down key sequences — the same bytes a physical key
// sends (unaffected by application-cursor mode), used to scroll full-screen apps.
export const PAGE_UP = '\x1b[5~';
export const PAGE_DOWN = '\x1b[6~';

/**
 * Scroll the terminal by whole pages, picking the right mechanism for the
 * current screen:
 *
 * - Alternate screen (a full-screen app like Claude Code, vim, less, tmux): the
 *   app owns the display and xterm keeps no scrollback here, so send Page Up /
 *   Page Down to the session and let the app scroll its own history.
 * - Normal screen (a plain shell): scroll xterm's own scrollback buffer, and
 *   keep the "user has scrolled up" flag (which pauses auto-scroll-on-output)
 *   consistent with the wheel handler.
 *
 * `delta` is in pages: -1 = one screenful up, +1 = one screenful down.
 */
export function scrollTerminalPages(
  term: Terminal,
  delta: number,
  userScrolled: BooleanRef,
  sendInput: (data: string) => void,
): void {
  if (delta === 0) return;
  if (term.buffer.active.type === 'alternate') {
    sendInput(delta < 0 ? PAGE_UP : PAGE_DOWN);
    return;
  }
  term.scrollPages(delta);
  if (delta < 0) {
    userScrolled.current = true;
  } else if (term.buffer.active.viewportY >= term.buffer.active.baseY) {
    userScrolled.current = false;
  }
}
