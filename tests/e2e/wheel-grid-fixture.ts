import type { Page } from '@playwright/test';

export async function arrangeWheelGrid(page: Page, sessionIds: string[], width: number): Promise<void> {
  await page.setViewportSize({ width, height: 580 });
  // The legacy grid uses the API rows and columns. The tiling workspace
  // needs an explicit layout that extends beyond both viewport axes.
  await page.addInitScript(([left, right, bottom]) => {
    const leaf = (sessionId: string) => ({ kind: 'leaf', sessionId });
    localStorage.setItem('webmux-tiling-layout-v1', JSON.stringify({
      kind: 'split', id: 'vertical', direction: 'vertical', ratio: 0.5,
      first: {
        kind: 'split', id: 'horizontal', direction: 'horizontal', ratio: 0.5,
        first: leaf(left), second: leaf(right),
      },
      second: leaf(bottom),
    }));
  }, sessionIds);
}
