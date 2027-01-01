// Immutable Binary Space Partitioning (BSP) tiling layout tree.
// Supports arbitrary nested horizontal/vertical splits, resizable ratios,
// drag-to-dock drop zones, directional focus navigation, and equalization.

export type SplitDirection = 'horizontal' | 'vertical';
export type DropZone = 'left' | 'right' | 'top' | 'bottom' | 'center';
export type NavDirection = 'left' | 'right' | 'up' | 'down';

export interface LeafNode {
  kind: 'leaf';
  sessionId: string;
}

export interface SplitNode {
  kind: 'split';
  id: string;
  direction: SplitDirection; // 'horizontal' = side-by-side (left | right), 'vertical' = stacked (top / bottom)
  ratio: number; // fraction allocated to `first`
  minSize?: { width: number; height: number }; // inner canvas size reserved by a workspace extension
  first: LayoutNode;
  second: LayoutNode;
}

export interface EmptyNode {
  kind: 'empty';
  id: string;
}

export type LayoutNode = LeafNode | EmptyNode | SplitNode;

export interface NormalizedRect {
  x: number;
  y: number;
  w: number;
  h: number;
}

const MIN_RATIO = 0.12;
const MAX_RATIO = 0.88;
const STORAGE_KEY = 'webmux-tiling-layout-v1';
export const TILING_DIVIDER_SIZE = 6;

let nextSplitSeq = 1;
function makeSplitId(): string {
  return `split-${Date.now().toString(36)}-${(nextSplitSeq++).toString(36)}`;
}

function clampRatio(ratio: number, extended = false): number {
  if (!Number.isFinite(ratio)) return 0.5;
  return Math.max(extended ? 0 : MIN_RATIO, Math.min(extended ? 1 : MAX_RATIO, ratio));
}

export function splitRatio(node: SplitNode): number {
  return clampRatio(node.ratio, node.minSize !== undefined);
}

export function listSessionIds(node: LayoutNode | null): string[] {
  if (!node || node.kind === 'empty') return [];
  if (node.kind === 'leaf') return [node.sessionId];
  return [...listSessionIds(node.first), ...listSessionIds(node.second)];
}

export function containsSession(node: LayoutNode | null, sessionId: string): boolean {
  if (!node || node.kind === 'empty') return false;
  if (node.kind === 'leaf') return node.sessionId === sessionId;
  return containsSession(node.first, sessionId) || containsSession(node.second, sessionId);
}

export function computeNormalizedRects(
  node: LayoutNode | null,
  bounds: NormalizedRect = { x: 0, y: 0, w: 1, h: 1 },
  out = new Map<string, NormalizedRect>(),
  includeEmpty = false,
): Map<string, NormalizedRect> {
  if (!node) return out;
  if (node.kind === 'empty') {
    if (includeEmpty) out.set(node.id, bounds);
    return out;
  }
  if (node.kind === 'leaf') {
    out.set(node.sessionId, bounds);
    return out;
  }
  const r = splitRatio(node);
  if (node.direction === 'horizontal') {
    const w1 = bounds.w * r;
    computeNormalizedRects(node.first, { x: bounds.x, y: bounds.y, w: w1, h: bounds.h }, out, includeEmpty);
    computeNormalizedRects(node.second, { x: bounds.x + w1, y: bounds.y, w: bounds.w - w1, h: bounds.h }, out, includeEmpty);
  } else {
    const h1 = bounds.h * r;
    computeNormalizedRects(node.first, { x: bounds.x, y: bounds.y, w: bounds.w, h: h1 }, out, includeEmpty);
    computeNormalizedRects(node.second, { x: bounds.x, y: bounds.y + h1, w: bounds.w, h: bounds.h - h1 }, out, includeEmpty);
  }
  return out;
}

export function splitRoot(
  tree: LayoutNode | null,
  direction: SplitDirection,
  newSessionId: string,
  place: 'after' | 'before' = 'after',
  ratio = 0.5,
): LayoutNode {
  const leaf: LeafNode = { kind: 'leaf', sessionId: newSessionId };
  if (!tree) return leaf;
  return {
    kind: 'split',
    id: makeSplitId(),
    direction,
    ratio: clampRatio(ratio),
    first: place === 'before' ? leaf : tree,
    second: place === 'before' ? tree : leaf,
  };
}

/**
 * Compute additive minimum pixel dimensions for a tiling tree so panes stay
 * comfortably readable on a 2D virtual canvas without jumping during divider drags.
 */
export function computeMinTreeSize(
  node: LayoutNode | null,
  minPaneWidth: number,
  minPaneHeight: number,
  dividerSize = TILING_DIVIDER_SIZE,
  includeWorkspaceExtent = true,
): { width: number; height: number } {
  if (!node) return { width: 0, height: 0 };
  if (node.kind !== 'split') {
    return { width: minPaneWidth, height: minPaneHeight };
  }
  const a = computeMinTreeSize(node.first, minPaneWidth, minPaneHeight, dividerSize, includeWorkspaceExtent);
  const b = computeMinTreeSize(node.second, minPaneWidth, minPaneHeight, dividerSize, includeWorkspaceExtent);
  const minSize = includeWorkspaceExtent ? node.minSize : undefined;
  if (node.direction === 'horizontal') {
    return {
      width: Math.max(minSize?.width ?? 0, a.width + b.width + dividerSize),
      height: Math.max(minSize?.height ?? 0, a.height, b.height),
    };
  }
  return {
    width: Math.max(minSize?.width ?? 0, a.width, b.width),
    height: Math.max(minSize?.height ?? 0, a.height + b.height + dividerSize),
  };
}

export function splitSession(
  tree: LayoutNode | null,
  targetSessionId: string,
  direction: SplitDirection,
  newSessionId: string,
  place: 'after' | 'before' = 'after',
  ratio = 0.5,
): LayoutNode {
  if (!tree) return { kind: 'leaf', sessionId: newSessionId };
  if (tree.kind === 'empty') return tree;
  if (tree.kind === 'leaf') {
    if (tree.sessionId !== targetSessionId) return tree;
    const newLeaf: LeafNode = { kind: 'leaf', sessionId: newSessionId };
    return {
      kind: 'split',
      id: makeSplitId(),
      direction,
      ratio: clampRatio(ratio),
      first: place === 'before' ? newLeaf : tree,
      second: place === 'before' ? tree : newLeaf,
    };
  }
  const nextFirst = splitSession(tree.first, targetSessionId, direction, newSessionId, place, ratio);
  if (nextFirst !== tree.first) return { ...tree, first: nextFirst };
  const nextSecond = splitSession(tree.second, targetSessionId, direction, newSessionId, place, ratio);
  if (nextSecond !== tree.second) return { ...tree, second: nextSecond };
  return tree;
}

export function removeSession(tree: LayoutNode | null, sessionId: string): LayoutNode | null {
  if (!tree) return null;
  if (tree.kind === 'empty') return tree;
  if (tree.kind === 'leaf') {
    return tree.sessionId === sessionId ? null : tree;
  }
  const nextFirst = removeSession(tree.first, sessionId);
  const nextSecond = removeSession(tree.second, sessionId);
  if (!nextFirst && !nextSecond) return null;
  if (!nextFirst) return nextSecond;
  if (!nextSecond) return nextFirst;
  if (nextFirst === tree.first && nextSecond === tree.second) return tree;
  return { ...tree, first: nextFirst, second: nextSecond };
}

export function setSplitRatio(tree: LayoutNode | null, splitId: string, ratio: number): LayoutNode | null {
  if (!tree || tree.kind !== 'split') return tree;
  if (tree.id === splitId) {
    const clamped = clampRatio(ratio, tree.minSize !== undefined);
    return clamped === tree.ratio ? tree : { ...tree, ratio: clamped };
  }
  const nextFirst = setSplitRatio(tree.first, splitId, ratio)!;
  if (nextFirst !== tree.first) return { ...tree, first: nextFirst };
  const nextSecond = setSplitRatio(tree.second, splitId, ratio)!;
  if (nextSecond !== tree.second) return { ...tree, second: nextSecond };
  return tree;
}

function axisWeight(node: LayoutNode, direction: SplitDirection): number {
  if (node.kind !== 'split') return 1;
  if (node.direction === direction) {
    return axisWeight(node.first, direction) + axisWeight(node.second, direction);
  }
  return Math.max(axisWeight(node.first, direction), axisWeight(node.second, direction));
}

/** Balance all split ratios proportionally to pane counts along each split axis. */
export function equalizeSplits(tree: LayoutNode | null): LayoutNode | null {
  if (!tree || tree.kind !== 'split') return tree;
  const first = equalizeSplits(tree.first)!;
  const second = equalizeSplits(tree.second)!;
  const w1 = axisWeight(first, tree.direction);
  const w2 = axisWeight(second, tree.direction);
  const ratio = clampRatio(w1 / (w1 + w2), tree.minSize !== undefined);
  return { ...tree, ratio, first, second };
}

export function swapSessions(tree: LayoutNode | null, a: string, b: string): LayoutNode | null {
  if (!tree || a === b || tree.kind === 'empty') return tree;
  if (tree.kind === 'leaf') {
    if (tree.sessionId === a) return { kind: 'leaf', sessionId: b };
    if (tree.sessionId === b) return { kind: 'leaf', sessionId: a };
    return tree;
  }
  const first = swapSessions(tree.first, a, b)!;
  const second = swapSessions(tree.second, a, b)!;
  if (first === tree.first && second === tree.second) return tree;
  return { ...tree, first, second };
}

/** Move sourceSessionId to dock next to (or swap with) targetSessionId. */
export function moveSessionToZone(
  tree: LayoutNode | null,
  sourceSessionId: string,
  targetSessionId: string,
  zone: DropZone,
): LayoutNode | null {
  if (!tree || sourceSessionId === targetSessionId) return tree;
  if (!containsSession(tree, sourceSessionId) || !containsSession(tree, targetSessionId)) return tree;
  if (zone === 'center') return swapSessions(tree, sourceSessionId, targetSessionId);

  const withoutSource = removeSession(tree, sourceSessionId);
  if (!withoutSource) return { kind: 'leaf', sessionId: sourceSessionId };

  const direction: SplitDirection = zone === 'left' || zone === 'right' ? 'horizontal' : 'vertical';
  const place: 'before' | 'after' = zone === 'left' || zone === 'top' ? 'before' : 'after';
  return splitSession(withoutSource, targetSessionId, direction, sourceSessionId, place, 0.5);
}

function replaceSlot(tree: LayoutNode, id: string, replacement: LayoutNode): LayoutNode {
  if (tree.kind === 'empty') return tree.id === id ? replacement : tree;
  if (tree.kind === 'leaf') return tree.sessionId === id ? replacement : tree;
  const first = replaceSlot(tree.first, id, replacement);
  const second = replaceSlot(tree.second, id, replacement);
  return first === tree.first && second === tree.second ? tree : { ...tree, first, second };
}

export function firstEmptySlot(tree: LayoutNode | null): string | null {
  const sessions = new Set(listSessionIds(tree));
  const slots = [...computeNormalizedRects(tree, undefined, undefined, true)]
    .filter(([id]) => !sessions.has(id))
    .sort(([, a], [, b]) => a.y - b.y || a.x - b.x);
  return slots[0]?.[0] ?? null;
}

export function fillEmptySlot(tree: LayoutNode, slotId: string, sessionId: string): LayoutNode {
  return replaceSlot(tree, slotId, { kind: 'leaf', sessionId });
}

/** Keep the source slot empty so moving a pane does not collapse its old row. */
export function vacateSession(tree: LayoutNode, sessionId: string): LayoutNode {
  return replaceSlot(tree, sessionId, { kind: 'empty', id: makeSplitId() });
}

/** Append a row/column of addressable slots without splitting existing panes. */
export function appendWorkspaceSlot(
  tree: LayoutNode | null,
  direction: SplitDirection,
  index: number,
  count: number,
  sessionId: string,
  lengths: { current: number; extra: number; slotLength: number },
): LayoutNode {
  if (!tree) return { kind: 'leaf', sessionId };
  const slots = Math.max(1, Math.floor(count));
  const selected = Math.max(0, Math.min(slots - 1, index));
  const stripLength = (size: number) => size * lengths.slotLength + (size - 1) * TILING_DIVIDER_SIZE;
  const strip = (start: number, end: number): LayoutNode => {
    if (end - start === 1) return start === selected
      ? { kind: 'leaf', sessionId }
      : { kind: 'empty', id: makeSplitId() };
    const middle = start + Math.floor((end - start) / 2);
    return {
      kind: 'split', id: makeSplitId(),
      direction: direction === 'horizontal' ? 'vertical' : 'horizontal',
      ratio: (stripLength(middle - start) + TILING_DIVIDER_SIZE / 2) / stripLength(end - start),
      first: strip(start, middle), second: strip(middle, end),
    };
  };
  // The divider sits between the original canvas and the new slot.
  const length = lengths.current + TILING_DIVIDER_SIZE + lengths.extra;
  const span = stripLength(slots);
  const minSize = direction === 'horizontal' ? { width: length, height: span } : { width: span, height: length };
  return {
    kind: 'split', id: makeSplitId(), direction, minSize,
    ratio: (lengths.current + TILING_DIVIDER_SIZE / 2) / length,
    first: tree, second: strip(0, slots),
  };
}

/**
 * Reconcile persisted tree with the current list of visible session IDs:
 * - Drops sessions that were closed or minimized.
 * - Inserts newly added sessions by splitting either preferredTarget or the
 *   largest pane along its longer dimension (aspect-aware BSP tiling).
 */
export function reconcileTree(
  tree: LayoutNode | null,
  visibleSessionIds: string[],
  viewportAspect = 16 / 9,
  preferredTargetId?: string | null,
): LayoutNode | null {
  const validSet = new Set(visibleSessionIds);

  // Prune missing / duplicate leaves
  const seen = new Set<string>();
  const prune = (node: LayoutNode | null): LayoutNode | null => {
    if (!node) return null;
    if (node.kind === 'empty') return node;
    if (node.kind === 'leaf') {
      if (!validSet.has(node.sessionId) || seen.has(node.sessionId)) return null;
      seen.add(node.sessionId);
      return node;
    }
    const f = prune(node.first);
    const s = prune(node.second);
    if (!f && !s) return null;
    if (!f) return s;
    if (!s) return f;
    if (f === node.first && s === node.second) return node;
    return { ...node, first: f, second: s };
  };

  let current = visibleSessionIds.length ? prune(tree) : null;

  for (const id of visibleSessionIds) {
    if (seen.has(id)) continue;
    seen.add(id);
    if (!current) {
      current = { kind: 'leaf', sessionId: id };
      continue;
    }
    const empty = firstEmptySlot(current);
    if (empty) {
      current = fillEmptySlot(current, empty, id);
      continue;
    }
    const rects = computeNormalizedRects(current);
    let targetId = preferredTargetId && rects.has(preferredTargetId) ? preferredTargetId : '';
    let bestArea = -1;
    if (!targetId) {
      for (const [sid, rect] of rects) {
        const area = rect.w * rect.h;
        if (area > bestArea) {
          bestArea = area;
          targetId = sid;
        }
      }
    }
    const targetRect = rects.get(targetId) ?? { x: 0, y: 0, w: 1, h: 1 };
    const direction: SplitDirection =
      targetRect.w * viewportAspect >= targetRect.h ? 'horizontal' : 'vertical';
    current = splitSession(current, targetId, direction, id, 'after', 0.5);
  }

  return current;
}

/** Find the closest pane in a cardinal direction for keyboard focus navigation. */
export function findDirectionalNeighbor(
  tree: LayoutNode | null,
  sessionId: string,
  direction: NavDirection,
): string | null {
  const rects = computeNormalizedRects(tree);
  const src = rects.get(sessionId);
  if (!src) return null;

  const srcCx = src.x + src.w / 2;
  const srcCy = src.y + src.h / 2;
  const eps = 1e-4;

  let bestId: string | null = null;
  let bestScore = Infinity;

  for (const [candidateId, r] of rects) {
    if (candidateId === sessionId) continue;
    const cx = r.x + r.w / 2;
    const cy = r.y + r.h / 2;

    if (direction === 'left' || direction === 'right') {
      const aligned = direction === 'left' ? r.x + r.w <= src.x + eps : r.x >= src.x + src.w - eps;
      if (!aligned) continue;
      const overlapY = Math.min(src.y + src.h, r.y + r.h) - Math.max(src.y, r.y);
      if (overlapY <= eps) continue;
      const primaryDist = direction === 'left' ? src.x - (r.x + r.w) : r.x - (src.x + src.w);
      const secondaryDist = Math.abs(cy - srcCy);
      const score = primaryDist * 10 + secondaryDist;
      if (score < bestScore) {
        bestScore = score;
        bestId = candidateId;
      }
    } else {
      const aligned = direction === 'up' ? r.y + r.h <= src.y + eps : r.y >= src.y + src.h - eps;
      if (!aligned) continue;
      const overlapX = Math.min(src.x + src.w, r.x + r.w) - Math.max(src.x, r.x);
      if (overlapX <= eps) continue;
      const primaryDist = direction === 'up' ? src.y - (r.y + r.h) : r.y - (src.y + src.h);
      const secondaryDist = Math.abs(cx - srcCx);
      const score = primaryDist * 10 + secondaryDist;
      if (score < bestScore) {
        bestScore = score;
        bestId = candidateId;
      }
    }
  }
  return bestId;
}

// --- Persistence (localStorage, strictly validated) ---

function isValidWorkspaceSize(value: unknown): boolean {
  if (!value || typeof value !== 'object') return false;
  const { width, height } = value as Record<string, unknown>;
  return typeof width === 'number' && Number.isFinite(width) && width > 0 &&
    typeof height === 'number' && Number.isFinite(height) && height > 0;
}

function isValidNode(value: unknown): value is LayoutNode {
  // Each workspace extension can add another root split.
  const pending = [value];
  while (pending.length > 0) {
    const node = pending.pop();
    if (!node || typeof node !== 'object') return false;
    const v = node as Record<string, unknown>;
    switch (v.kind) {
      case 'empty':
        if (typeof v.id !== 'string' || !v.id) return false;
        break;
      case 'leaf':
        if (typeof v.sessionId !== 'string' || !v.sessionId) return false;
        break;
      case 'split':
        if (typeof v.id !== 'string' ||
            (v.direction !== 'horizontal' && v.direction !== 'vertical') ||
            typeof v.ratio !== 'number' || !Number.isFinite(v.ratio) ||
            (v.minSize !== undefined && !isValidWorkspaceSize(v.minSize))) return false;
        pending.push(v.second, v.first);
        break;
      default:
        return false;
    }
  }
  return true;
}

export function loadSavedTilingTree(): LayoutNode | null {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return null;
    const parsed: unknown = JSON.parse(raw);
    return isValidNode(parsed) ? parsed : null;
  } catch {
    return null;
  }
}

export function saveTilingTree(tree: LayoutNode | null): void {
  try {
    if (!tree) localStorage.removeItem(STORAGE_KEY);
    else localStorage.setItem(STORAGE_KEY, JSON.stringify(tree));
  } catch {
    // Ignore quota/private-mode storage failures
  }
}
