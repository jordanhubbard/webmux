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

  it('keeps the touch overview inline without a floating move handle', () => {
    render(<WorkspaceOverview scrollRef={{ current: document.createElement('div') }} gridW={100} gridH={100} alwaysShow inline
      tiles={[{ id: 'one', title: 'One', state: 'connected', x: 0, y: 0, width: 100, height: 100 }]} />);
    expect(screen.getByTestId('workspace-overview')).toBeDefined();
    expect(screen.queryByRole('button', { name: 'Move workspace overview' })).toBeNull();
  });
});
