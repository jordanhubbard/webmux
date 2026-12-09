import { useEffect, useId, useState, type CSSProperties, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import './FloatingPanel.css';

/** Modeless: the menu and terminal grid remain usable while the panel is open. */
export function FloatingPanel({ id, title, visible, onClose, children }: {
  id: string; title: string; visible: boolean; onClose: () => void; children: ReactNode;
}) {
  const titleID = useId();
  const [top, setTop] = useState(80);
  useEffect(() => {
    const bar = document.querySelector('.webmux-topbar');
    if (!bar) return;
    const update = () => setTop(Math.max(16, bar.getBoundingClientRect().bottom + 8));
    update();
    const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(update);
    observer?.observe(bar);
    window.addEventListener('resize', update);
    return () => { observer?.disconnect(); window.removeEventListener('resize', update); };
  }, []);
  return createPortal(<section id={id} role="dialog" aria-modal="false" aria-labelledby={titleID}
    hidden={!visible} style={{ '--floating-top': `${top}px` } as CSSProperties} className="webmux-floating-panel" onKeyDown={event => {
      event.stopPropagation();
      if (event.key === 'Escape') { event.preventDefault(); onClose(); }
    }}>
    <header className="webmux-floating-header"><strong id={titleID}>{title}</strong>
      <button type="button" aria-label={`Close ${title.toLowerCase()} panel`} onClick={onClose}>✕</button>
    </header>
    <div className="webmux-floating-content">{children}</div>
  </section>, document.body);
}
