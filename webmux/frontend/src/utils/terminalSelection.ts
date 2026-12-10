import type { Terminal } from '@xterm/xterm';

/** Let xterm own mouse reporting, word selection and drag scrolling. Complete
 * the linewise range on release when a triple-click drag ends on a soft wrap. */
export function installTerminalSelection(term: Terminal, onSelection: () => void): () => void {
  const element = term.element!;
  const document = element.ownerDocument;
  const screen = element.querySelector('.xterm-screen');
  const mac = /Mac|iPhone|iPad/.test(navigator.platform);
  let expanding = false;
  const subscription = term.onSelectionChange(() => {
    if (!expanding) onSelection();
  });

  function cancelLineDrag() {
    document.removeEventListener('mouseup', completeLineDrag, true);
  }

  function completeLineDrag(event: MouseEvent) {
    if (event.button !== 0) return;
    cancelLineDrag();
    const selection = term.getSelectionPosition();
    if (!selection || !term.hasSelection()) return;

    const buffer = term.buffer.active;
    let first = selection.start.y;
    // An end at column zero is exclusive of that row.
    let last = Math.max(first, selection.end.y - (selection.end.x === 0 ? 1 : 0));
    while (first > 0 && buffer.getLine(first)?.isWrapped) first--;
    while (buffer.getLine(last + 1)?.isWrapped) last++;
    if (first === selection.start.y && last === selection.end.y && selection.end.x === term.cols) return;

    // selectLines emits immediately. Let xterm's mouseup publish the final
    // selection once, in the original browser clipboard gesture.
    expanding = true;
    try {
      term.selectLines(first, last);
    } finally {
      expanding = false;
    }
  }

  function startSelection(event: MouseEvent) {
    cancelLineDrag();
    if (event.button !== 0 || event.detail !== 3 || !screen?.contains(event.target as Node)) return;
    const lineSelection = term.modes.mouseTrackingMode === 'none'
      ? !event.shiftKey
      : mac ? event.altKey && term.options.macOptionClickForcesSelection : event.shiftKey;
    if (lineSelection) document.addEventListener('mouseup', completeLineDrag, true);
  }

  element.addEventListener('mousedown', startSelection, true);
  document.defaultView?.addEventListener('blur', cancelLineDrag);
  return () => {
    cancelLineDrag();
    element.removeEventListener('mousedown', startSelection, true);
    document.defaultView?.removeEventListener('blur', cancelLineDrag);
    subscription.dispose();
  };
}
