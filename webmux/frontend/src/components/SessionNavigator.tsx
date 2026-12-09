import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import './SessionNavigator.css';

export interface SessionNavigationEntry {
  id: string;
  label: string;
  detail: string;
  minimized?: boolean;
 attention?: boolean;
}

// The workspace owns the entries and reveal operation. Only this compact
// control is portalled into the menu bar; selecting never toggles visibility.
export function SessionNavigator({ entries, selected, onSelect, disabled, children }: {
  entries: SessionNavigationEntry[];
  selected: string | null;
  onSelect: (id: string) => void;
  disabled?: boolean;
  children?: ReactNode;
}) {
  const [host, setHost] = useState<HTMLElement | null>(null);
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [anchor, setAnchor] = useState({ top: 40, left: 8 });
  const button = useRef<HTMLButtonElement>(null);
  const popup = useRef<HTMLDivElement>(null);
  const search = useRef<HTMLInputElement>(null);
  const id = useId();
  useEffect(() => { setHost(document.getElementById('webmux-session-navigation')); }, []);
  useEffect(() => {
    if (!open) return;
    const position = () => {
      const r = button.current?.getBoundingClientRect();
      if (r) setAnchor({ top: r.bottom + 6, left: Math.max(8, Math.min(r.left, window.innerWidth - 548)) });
    };
    position(); search.current?.focus();
    const outside = (e: PointerEvent) => {
      if (e.target instanceof Node && !button.current?.contains(e.target) && !popup.current?.contains(e.target)) setOpen(false);
    };
    window.addEventListener('resize', position);
    document.addEventListener('pointerdown', outside);
    return () => { window.removeEventListener('resize', position); document.removeEventListener('pointerdown', outside); };
  }, [open]);
  const needle = query.trim().toLocaleLowerCase();
  const matching = entries.filter(entry => `${entry.label} ${entry.detail} ${entry.id}`.toLocaleLowerCase().includes(needle));
  const current = entries.find(entry => entry.id === selected);
  const control = <div className="session-navigation-controls" role="toolbar" aria-label="Terminal layout">
    <button ref={button} type="button" className="session-navigation-trigger" disabled={disabled || entries.length === 0}
      aria-label="Go to session" aria-expanded={open} aria-controls={id} aria-haspopup="dialog"
      title={current ? `Current session: ${current.label}` : 'Reveal and focus a session in the grid'}
      onClick={() => { setQuery(''); setOpen(value => !value); }}>Sessions ({entries.length}){entries.some(entry=>entry.attention) ? ` · ${entries.filter(entry=>entry.attention).length} alerts` : ''} ▾</button>
    {children}
  </div>;
  return <>
    {host ? createPortal(control, host) : control}
    {createPortal(<div ref={popup} id={id} hidden={!open} role="dialog" aria-label="Go to session" className="session-navigation-popup"
      style={{ top: anchor.top, left: anchor.left, maxHeight: `min(480px, calc(100dvh - ${anchor.top + 8}px))` }}
      onKeyDown={event => { event.stopPropagation(); if (event.key === 'Escape') { event.preventDefault(); setOpen(false); button.current?.focus(); } }}>
      <label>Find a session<input ref={search} value={query} onChange={e => setQuery(e.target.value)} placeholder="Project, title, host or session ID" /></label>
      <p>{entries.length} total · {entries.filter(entry => entry.minimized).length} minimized. Select to jump to its pane, including off-screen panes.</p>
      <div className="session-navigation-options">
        {matching.map(entry => <button key={entry.id} type="button" disabled={disabled} data-testid={`session-option-${entry.id}`}
          data-focused={selected === entry.id ? 'true' : 'false'} aria-current={selected === entry.id ? 'true' : undefined}
          onClick={() => { setOpen(false); onSelect(entry.id); }}>
          <strong>{entry.label}{selected === entry.id ? ' · current' : ''}</strong><span>{entry.detail}{entry.minimized ? ' · minimized' : ''}{entry.attention ? ' · bell alert' : ''}</span>
        </button>)}
        {matching.length === 0 && <p>No matching sessions.</p>}
      </div>
    </div>, document.body)}
  </>;
}
