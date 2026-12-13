const otherModifier = (event: WheelEvent) => event.ctrlKey || event.metaKey || event.altKey;
const ownedWheelEvents = new WeakSet<Event>();
const wheelRemainder = new WeakMap<HTMLElement, { x: number; y: number }>();

function gridPosition(requested: number, content: number, viewport: number): number {
  return Math.max(0, Math.min(requested, content - viewport));
}

// Shared by the grid and its portalled browser panes. The caller supplies the
// owning grid; a document-wide lookup could pan another server's workspace.
export function panGridWheel(root: HTMLElement, event: WheelEvent): boolean {
  if (!event.shiftKey || otherModifier(event)) return false;
  event.preventDefault();
  event.stopImmediatePropagation();
  const x = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? root.clientWidth : 1;
  const y = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? root.clientHeight : 1;
  const remainder = wheelRemainder.get(root) ?? { x: 0, y: 0 };
  // Scroll properties can round to device pixels. Carry that rounding error
  // across events, and discard movement beyond the scrollable range.
  const left = gridPosition(root.scrollLeft + event.deltaX * x + remainder.x, root.scrollWidth, root.clientWidth);
  const top = gridPosition(root.scrollTop + event.deltaY * y + remainder.y, root.scrollHeight, root.clientHeight);
  root.scrollLeft = left;
  root.scrollTop = top;
  wheelRemainder.set(root, { x: left - root.scrollLeft, y: top - root.scrollTop });
  return true;
}

// An already-targeted gesture must reach this surface even if its tile is
// outside the selection that normally owns unmodified grid wheel events.
export function dispatchOwnedWheel(surface: HTMLElement, init: WheelEventInit, original?: WheelEvent): void {
  const rect = surface.getBoundingClientRect();
  const routed = new WheelEvent('wheel', {
    ...init, bubbles: true, cancelable: true, composed: true,
    clientX: rect.left + rect.width / 2, clientY: rect.top + rect.height / 2,
  });
  // Preserve legacy wheel deltas when forwarding a real browser event.
  if (original) {
    for (const key of ['wheelDelta', 'wheelDeltaX', 'wheelDeltaY']) {
      const value: unknown = Reflect.get(original, key);
      if (typeof value === 'number') Object.defineProperty(routed, key, { value });
    }
  }
  ownedWheelEvents.add(routed);
  surface.dispatchEvent(routed);
}

// Wheel ownership is decided before terminal/application mouse handlers run.
// Ordinary browser scroll chaining happens after bubbling, so stop it there.
export function installGridWheel(root: HTMLElement, selectedSession: () => string | null): () => void {
  const nativeControl = (event: WheelEvent) => event.target instanceof Element
    && !event.target.closest('[data-terminal-session]')
    && Boolean(event.target.closest('input, textarea, select'));
  const capture = (event: WheelEvent) => {
    if (ownedWheelEvents.has(event) || otherModifier(event)) return;
    if (panGridWheel(root, event)) return;
    if (nativeControl(event) || (event.target instanceof Element && event.target.closest('[data-wheel-native]'))) return;
    const id = selectedSession();
    const windows = root.querySelectorAll<HTMLElement>('[data-terminal-session], [data-desktop-session]');
    const selected = Array.from(windows).find(element => (element.dataset.terminalSession ?? element.dataset.desktopSession) === id);
    const surface = selected?.querySelector<HTMLElement>('[data-wheel-surface], .xterm-screen');
    if (!surface || !(event.target instanceof Node) || surface.contains(event.target)) return;
    // Keep the selected session as the gesture owner even over another tile or
    // grid gap. Native viewer handlers still own scrollback and remote mouse input.
    event.preventDefault();
    event.stopImmediatePropagation();
    dispatchOwnedWheel(surface, {
      view: event.view, deltaX: event.deltaX, deltaY: event.deltaY,
      deltaZ: event.deltaZ, deltaMode: event.deltaMode,
    }, event);
  };
  const contain = (event: WheelEvent) => {
    if (!event.shiftKey && !otherModifier(event) && !nativeControl(event)) event.preventDefault();
  };
  root.addEventListener('wheel', capture, { capture: true, passive: false });
  root.addEventListener('wheel', contain, { passive: false });
  return () => {
    root.removeEventListener('wheel', capture, true);
    root.removeEventListener('wheel', contain);
  };
}
