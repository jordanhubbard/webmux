import { describe, it, expect } from 'vitest';
import {
  appendWorkspaceSlot,
  fillEmptySlot,
  firstEmptySlot,
  vacateSession,
  loadSavedTilingTree,
  saveTilingTree,
  computeMinTreeSize,
  computeNormalizedRects,
  equalizeSplits,
  findDirectionalNeighbor,
  listSessionIds,
  moveSessionToZone,
  reconcileTree,
  removeSession,
  setSplitRatio,
  splitRoot,
  splitSession,
  type LayoutNode,
} from '@frontend/layout/tilingTree';

describe('tilingTree BSP window manager', () => {
  it('keeps empty positions after a move, reloads them, and fills them in reading order', () => {
    let tree: LayoutNode = { kind: 'leaf', sessionId: 'a' };
    tree = appendWorkspaceSlot(tree, 'vertical', 1, 2, 'b', { current: 597, extra: 397, slotLength: 497 });
    const before = computeNormalizedRects(tree);
    expect(before.get('b')!.x).toBeCloseTo(0.5);
    expect(before.get('b')!.y).toBeCloseTo(0.6);
    const slot = firstEmptySlot(tree)!;
    expect(slot).toBeTruthy();
    tree = fillEmptySlot(vacateSession(tree, 'a'), slot, 'a');
    const moved = computeNormalizedRects(tree);
    expect(moved.get('a')!.y).toBeCloseTo(0.6);
    expect(moved.get('a')!.x).toBe(0);
    expect(moved.get('b')).toEqual(before.get('b'));
    saveTilingTree(tree);
    const restored = reconcileTree(loadSavedTilingTree(), ['a', 'b'])!;
    expect(restored).toEqual(tree);
    const filled = reconcileTree(restored, ['a', 'b', 'c'])!;
    expect(computeNormalizedRects(filled).get('c')!.y).toBe(0);
    expect(listSessionIds(filled).sort()).toEqual(['a', 'b', 'c']);
    expect(reconcileTree(filled, [])).toBeNull();
    localStorage.clear();
  });

  it('restores all positions after repeated moves into new rows and columns', () => {
    let tree = splitRoot({ kind: 'leaf', sessionId: 'a' }, 'horizontal', 'b');
    let width = 1200;
    let height = 800;
    for (let i = 0; i < 40; i++) {
      const horizontal = i % 2 === 0;
      tree = appendWorkspaceSlot(vacateSession(tree, 'b'), horizontal ? 'horizontal' : 'vertical',
        1, 2, 'b', { current: horizontal ? width : height, extra: 500, slotLength: ((horizontal ? height : width) - 6) / 2 });
      if (horizontal) width += 506;
      else height += 506;
      expect(tree.kind === 'split' && tree.ratio).toBeGreaterThan(0.5);
    }

    saveTilingTree(tree);
    try {
      const restored = reconcileTree(loadSavedTilingTree(), ['a', 'b']);
      expect(restored).toEqual(tree);
      expect(computeMinTreeSize(restored, 460, 320)).toEqual({ width, height });
      expect(computeNormalizedRects(restored).get('b')!.h * height).toBeCloseTo(503, 6);
    } finally {
      localStorage.clear();
    }
  });

  it('splits, resizes, equalizes, and closes panes cleanly', () => {
    let tree: LayoutNode | null = reconcileTree(null, ['s1']);
    expect(tree).toEqual({ kind: 'leaf', sessionId: 's1' });

    tree = splitSession(tree, 's1', 'horizontal', 's2');
    expect(listSessionIds(tree)).toEqual(['s1', 's2']);
    expect(tree.kind).toBe('split');
    const splitId = tree.kind === 'split' ? tree.id : '';

    // Resize split with clamping
    tree = setSplitRatio(tree, splitId, 0.72)!;
    expect(tree.kind === 'split' && tree.ratio).toBeCloseTo(0.72);
    tree = setSplitRatio(tree, splitId, 0.01)!;
    expect(tree.kind === 'split' && tree.ratio).toBeCloseTo(0.12);

    // Split s2 horizontally -> 3 side-by-side panes, then equalize to 1/3 each
    tree = splitSession(tree, 's2', 'horizontal', 's3');
    tree = equalizeSplits(tree)!;
    const rects = computeNormalizedRects(tree);
    expect(rects.get('s1')!.w).toBeCloseTo(1 / 3, 2);
    expect(rects.get('s2')!.w).toBeCloseTo(1 / 3, 2);
    expect(rects.get('s3')!.w).toBeCloseTo(1 / 3, 2);

    // Closing s2 collapses parent split cleanly
    tree = removeSession(tree, 's2');
    expect(listSessionIds(tree)).toEqual(['s1', 's3']);
  });

  it('supports drag-to-dock drop zones and center swaps', () => {
    let tree: LayoutNode | null = reconcileTree(null, ['a', 'b', 'c']);
    // Swap a and c
    const swapped = moveSessionToZone(tree, 'a', 'c', 'center')!;
    const origRects = computeNormalizedRects(tree);
    const swapRects = computeNormalizedRects(swapped);
    expect(swapRects.get('a')).toEqual(origRects.get('c'));
    expect(swapRects.get('c')).toEqual(origRects.get('a'));

    // Dock c to the top of a
    const docked = moveSessionToZone(tree, 'c', 'a', 'top')!;
    const dRects = computeNormalizedRects(docked);
    expect(dRects.get('c')!.y).toBeLessThan(dRects.get('a')!.y);
    expect(dRects.get('c')!.x).toBeCloseTo(dRects.get('a')!.x);
  });

  it('finds directional neighbors for keyboard focus navigation', () => {
    let tree: LayoutNode = { kind: 'leaf', sessionId: 'tl' };
    tree = splitSession(tree, 'tl', 'horizontal', 'tr');
    tree = splitSession(tree, 'tl', 'vertical', 'bl');
    tree = splitSession(tree, 'tr', 'vertical', 'br');

    expect(findDirectionalNeighbor(tree, 'tl', 'right')).toBe('tr');
    expect(findDirectionalNeighbor(tree, 'tl', 'down')).toBe('bl');
    expect(findDirectionalNeighbor(tree, 'tl', 'left')).toBeNull();
    expect(findDirectionalNeighbor(tree, 'br', 'up')).toBe('tr');
    expect(findDirectionalNeighbor(tree, 'br', 'left')).toBe('bl');
  });

  it('reconciles added and removed sessions while preserving existing split ratios', () => {
    let tree: LayoutNode = splitSession({ kind: 'leaf', sessionId: 'a' }, 'a', 'horizontal', 'b', 'after', 0.3);
    // Add c -> preserves a/b split
    const withC = reconcileTree(tree, ['a', 'b', 'c']);
    expect(listSessionIds(withC)).toEqual(['a', 'b', 'c']);
    expect(withC?.kind === 'split' && withC.ratio).toBeCloseTo(0.3);

    // Remove b -> collapses cleanly to a + c
    const withoutB = reconcileTree(withC, ['a', 'c']);
    expect(listSessionIds(withoutB)).toEqual(['a', 'c']);
  });

  it('computes additive 2D minimum canvas size and splits root vertically/horizontally', () => {
    let tree: LayoutNode = { kind: 'leaf', sessionId: 's1' };
    tree = splitRoot(tree, 'horizontal', 's2');
    tree = splitRoot(tree, 'horizontal', 's3');
    expect(computeMinTreeSize(tree, 600, 400, 6)).toEqual({ width: 1812, height: 400 });

    // Adding a row on the vertical axis expands height without squishing horizontal panes
    tree = splitRoot(tree, 'vertical', 's4');
    expect(computeMinTreeSize(tree, 600, 400, 6)).toEqual({ width: 1812, height: 806 });
  });
});
