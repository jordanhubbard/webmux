import { useRef } from 'react';
import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { useElementSize } from '@frontend/utils/viewport';

function DeferredWorkspace({ ready }: { ready: boolean }) {
  const ref = useRef<HTMLDivElement>(null);
  const size = useElementSize(ref, ready);
  return <>{ready && <div ref={ref} data-testid="workspace" />}<output>{size.width} × {size.height}</output></>;
}

describe('workspace element sizing', () => {
  it('attaches measurement after the loading screen is replaced by the workspace', () => {
    const observe = vi.fn();
    const disconnect = vi.fn();
    vi.stubGlobal('ResizeObserver', class {
      observe = observe;
      disconnect = disconnect;
    });
    const bounds = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({ width: 1400, height: 900 } as DOMRect);
    try {
      const view = render(<DeferredWorkspace ready={false} />);
      expect(observe).not.toHaveBeenCalled();
      view.rerender(<DeferredWorkspace ready />);
      expect(observe).toHaveBeenCalledWith(screen.getByTestId('workspace'));
      expect(screen.getByText('1400 × 900')).toBeDefined();
      view.unmount();
      expect(disconnect).toHaveBeenCalledOnce();
    } finally {
      bounds.mockRestore();
      vi.unstubAllGlobals();
    }
  });
});
