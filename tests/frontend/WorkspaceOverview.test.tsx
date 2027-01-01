import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import { WorkspaceOverview } from '@frontend/components/WorkspaceMinimap';

describe('workspace overview', () => {
  it('keeps navigation in the map and exposes a separate keyboard move handle', () => {
    const scroll = document.createElement('div');
    Object.defineProperties(scroll, {
      clientWidth: { value: 400 }, clientHeight: { value: 300 },
      scrollWidth: { value: 1200 }, scrollHeight: { value: 900 },
    });
    scroll.scrollTo = vi.fn();
    render(<WorkspaceOverview scrollRef={{ current: scroll }} gridW={1200} gridH={900}
      tiles={[{ id: 'one', title: 'One', state: 'connected', x: 0, y: 0, width: 600, height: 450 }]} />);
    const popup = screen.getByTestId('workspace-overview');
    const parent = document.createElement('div');
    Object.defineProperties(parent, { clientWidth: { value: 1000 }, clientHeight: { value: 800 } });
    Object.defineProperties(popup, { offsetParent: { value: parent }, offsetWidth: { value: 194 }, offsetHeight: { value: 169 } });
    fireEvent.keyDown(screen.getByRole('button', { name: 'Move workspace overview' }), { key: 'ArrowLeft' });
    expect(popup.style.right).toContain('32px');
    expect(scroll.scrollTo).not.toHaveBeenCalled();
    fireEvent.mouseDown(screen.getByLabelText('Workspace overview — click or drag to jump'), { clientX: 90, clientY: 60 });
    fireEvent.mouseUp(document);
    expect(scroll.scrollTo).toHaveBeenCalled();
  });

  it('keeps inline height stable as the grid grows and maps navigation to the full new extent', () => {
    const scroll = document.createElement('div');
    Object.defineProperties(scroll, {
      clientWidth: { value: 400 }, clientHeight: { value: 300 },
      scrollWidth: { value: 1200 }, scrollHeight: { value: 1800 },
    });
    scroll.scrollTo = vi.fn();
    const props = {
      scrollRef: { current: scroll }, gridW: 1200, gridH: 900, alwaysShow: true, inline: true,
      tiles: [{ id: 'one', title: 'One', state: 'connected' as const, x: 0, y: 0, width: 600, height: 450 }],
    };
    const view = render(<WorkspaceOverview {...props} />);
    const map = screen.getByLabelText('Workspace overview — click or drag to jump');
    const originalHeight = Number(map.getAttribute('height'));
    view.rerender(<WorkspaceOverview {...props} gridH={1800} />);
    expect(Number(map.getAttribute('height'))).toBe(originalHeight);
    fireEvent.mouseDown(map, { clientX: 90, clientY: originalHeight / 2 });
    fireEvent.mouseUp(document);
    expect(scroll.scrollTo).toHaveBeenCalledWith({ left: 400, top: 750, behavior: 'smooth' });
    view.rerender(<WorkspaceOverview {...props} gridH={300} inline={false} />);
    expect(Number(map.getAttribute('height'))).toBeLessThan(140);
    view.rerender(<WorkspaceOverview {...props} gridH={1800} inline={false} />);
    expect(Number(map.getAttribute('height'))).toBeGreaterThan(originalHeight);
  });

  it('keeps the touch overview inline without a floating move handle', () => {
    render(<WorkspaceOverview scrollRef={{ current: document.createElement('div') }} gridW={100} gridH={100} alwaysShow inline
      tiles={[{ id: 'one', title: 'One', state: 'connected', x: 0, y: 0, width: 100, height: 100 }]} />);
    expect(screen.getByTestId('workspace-overview')).toBeDefined();
    expect(screen.queryByRole('button', { name: 'Move workspace overview' })).toBeNull();
  });
});
