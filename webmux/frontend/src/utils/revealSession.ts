// Pan only the terminal grid, keeping oversized panes' title/top-left visible.
export function revealSessionPane(container: HTMLElement, element: HTMLElement): void {
  const viewport = container.getBoundingClientRect();
  const pane = element.getBoundingClientRect();
  let x = container.scrollLeft;
  let y = container.scrollTop;
  if (pane.left < viewport.left || pane.width > viewport.width) x += pane.left - viewport.left;
  else if (pane.right > viewport.right) x += pane.right - viewport.right;
  if (pane.top < viewport.top || pane.height > viewport.height) y += pane.top - viewport.top;
  else if (pane.bottom > viewport.bottom) y += pane.bottom - viewport.bottom;
  container.scrollLeft = Math.max(0, x);
  container.scrollTop = Math.max(0, y);
}
