import { describe, expect, it } from 'vitest';
import { fitTerminalSizeToPixels } from '@frontend/utils/terminalSizing';

describe('terminal sizing', () => {
  it('keeps configured dimensions when the pixel area can fit them', () => {
    expect(fitTerminalSizeToPixels(120, 40, 14, 2000, 900)).toEqual({ cols: 120, rows: 40 });
  });

  it('caps configured dimensions to the available pixel area', () => {
    const size = fitTerminalSizeToPixels(190, 44, 14, 780, 540);
    expect(size.cols).toBeLessThan(190);
    expect(size.rows).toBeLessThanOrEqual(44);
    expect(size.cols).toBeGreaterThanOrEqual(40);
    expect(size.rows).toBeGreaterThanOrEqual(10);
  });
});
