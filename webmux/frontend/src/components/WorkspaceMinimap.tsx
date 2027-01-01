import { useEffect, useRef, useState, useCallback, RefObject } from 'react';
import type { ConnectionState, Session } from '../types';

export interface WorkspaceOverviewTile {
  id: string;
  title: string;
  state: ConnectionState;
  x: number;
  y: number;
  width: number;
  height: number;
}

interface WorkspaceMinimapProps {
  scrollRef: RefObject<HTMLDivElement | null>;
  sessions: Session[];
  numCols: number;
  numRows: number;
  // Tile pixel dimensions INCLUDING neither gap nor padding — intrinsic cell size.
  tileWidth: number;
  tileHeight: number;
  gap: number;
}

const MINIMAP_W = 180;
const MINIMAP_H_MIN = 50;
const MINIMAP_H_MAX = 140;
const PAD = 12;

export function WorkspaceMinimap({ scrollRef, sessions, numCols, numRows, tileWidth, tileHeight, gap }: WorkspaceMinimapProps) {
  const tiles = sessions.map(s => ({
    id: s.id,
    title: s.title,
    state: s.state,
    x: s.col * tileWidth + (s.col + 1) * gap,
    y: s.row * tileHeight + (s.row + 1) * gap,
    width: tileWidth,
    height: tileHeight,
  }));
  return <WorkspaceOverview scrollRef={scrollRef} tiles={tiles}
    gridW={numCols * tileWidth + (numCols + 1) * gap}
    gridH={numRows * tileHeight + (numRows + 1) * gap} />;
}

export function WorkspaceOverview({ scrollRef, tiles, gridW, gridH, alwaysShow = false, inline = false }: {
  scrollRef: RefObject<HTMLDivElement | null>;
  tiles: WorkspaceOverviewTile[];
  gridW: number;
  gridH: number;
  alwaysShow?: boolean;
  inline?: boolean;
}) {
  const [viewport, setViewport] = useState({ x: 0, y: 0, w: 0, h: 0 });
  const [visible, setVisible] = useState(false);
  const popupRef = useRef<HTMLDivElement>(null);
  const [position, setPosition] = useState({ right: PAD, bottom: PAD });
  const moveStart = useRef<{ x: number; y: number; right: number; bottom: number } | null>(null);
  const movePopup = (right: number, bottom: number) => {
    const popup = popupRef.current;
    const parent = popup?.offsetParent;
    if (!popup || !parent) return;
    setPosition({
      right: Math.max(0, Math.min(parent.clientWidth - popup.offsetWidth, right)),
      bottom: Math.max(0, Math.min(parent.clientHeight - popup.offsetHeight, bottom)),
    });
  };
  const svgRef = useRef<SVGSVGElement>(null);

  // Derive minimap pixel size: preserve grid aspect ratio, cap dimensions.
  const aspect = gridH / Math.max(1, gridW);
  const mmW = MINIMAP_W;
  // The inline touch map shares height with the viewport that sizes the grid.
  // Keep its height independent of grid aspect to avoid a resize feedback loop.
  const mmH = inline ? MINIMAP_H_MIN : Math.max(MINIMAP_H_MIN, Math.min(MINIMAP_H_MAX, Math.round(MINIMAP_W * aspect)));
  const scaleX = mmW / Math.max(1, gridW);
  const scaleY = mmH / Math.max(1, gridH);

  // Track scroll + size changes on the outer scroll container.
  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;

    const sync = () => {
      setViewport({ x: el.scrollLeft, y: el.scrollTop, w: el.clientWidth, h: el.clientHeight });
      setVisible(
        alwaysShow ||
        el.scrollWidth > el.clientWidth + 1 ||
        el.scrollHeight > el.clientHeight + 1 ||
        (el.clientWidth > 0 && gridW > el.clientWidth + 1) ||
        (el.clientHeight > 0 && gridH > el.clientHeight + 1),
      );
    };
    sync();
    el.addEventListener('scroll', sync, { passive: true });
    const ro = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(sync) : null;
    ro?.observe(el);
    window.addEventListener('resize', sync);
    return () => {
      el.removeEventListener('scroll', sync);
      window.removeEventListener('resize', sync);
      ro?.disconnect();
    };
  }, [scrollRef, tiles.length, gridW, gridH, alwaysShow]);

  const jumpTo = useCallback((clientX: number, clientY: number) => {
    const el = scrollRef.current;
    const svg = svgRef.current;
    if (!el || !svg) return;
    const rect = svg.getBoundingClientRect();
    // Map click in minimap-pixels back to grid-pixels, then center viewport.
    const mx = (clientX - rect.left) / scaleX;
    const my = (clientY - rect.top) / scaleY;
    const targetLeft = Math.max(0, Math.min(el.scrollWidth - el.clientWidth, mx - el.clientWidth / 2));
    const targetTop = Math.max(0, Math.min(el.scrollHeight - el.clientHeight, my - el.clientHeight / 2));
    el.scrollTo({ left: targetLeft, top: targetTop, behavior: 'smooth' });
  }, [scrollRef, scaleX, scaleY]);

  const handleMouseDown = (e: React.MouseEvent) => {
    e.preventDefault();
    jumpTo(e.clientX, e.clientY);
    const onMove = (me: MouseEvent) => jumpTo(me.clientX, me.clientY);
    const onUp = () => {
      document.removeEventListener('mousemove', onMove);
      document.removeEventListener('mouseup', onUp);
    };
    document.addEventListener('mousemove', onMove);
    document.addEventListener('mouseup', onUp);
  };

  if (!visible || tiles.length === 0) return null;

  // Viewport rect clamped so it stays visible at the edges of the minimap.
  const vpX = viewport.x * scaleX;
  const vpY = viewport.y * scaleY;
  const vpW = Math.max(4, Math.min(mmW - 1, viewport.w * scaleX));
  const vpH = Math.max(4, Math.min(mmH - 1, viewport.h * scaleY));

  return (
    <div
      ref={popupRef}
      data-testid="workspace-overview"
      title="Workspace overview — click or drag to jump"
      style={{
        ...(inline
          ? { alignSelf: 'flex-end', flexShrink: 0, margin: 6 }
          : { position: 'absolute', bottom: `clamp(0px, ${position.bottom}px, max(0px, 100% - ${mmH + 36}px))`, right: `clamp(0px, ${position.right}px, max(0px, 100% - ${mmW + 14}px))`, zIndex: 50 }),
        background: 'rgba(13, 13, 26, 0.92)',
        border: '1px solid #333366',
        borderRadius: 6,
        padding: 6,
        pointerEvents: 'auto',
        boxShadow: '0 4px 12px rgba(0, 0, 0, 0.5)',
      }}
    >
      {!inline && <button
        type="button"
        aria-label="Move workspace overview"
        title="Drag to move overview · Arrow keys to move"
        onPointerDown={event => {
          if (event.button !== 0) return;
          event.preventDefault();
          event.stopPropagation();
          const popup = popupRef.current;
          const parent = popup?.offsetParent;
          if (!popup || !parent) return;
          const rect = popup.getBoundingClientRect();
          const bounds = parent.getBoundingClientRect();
          moveStart.current = { x: event.clientX, y: event.clientY, right: bounds.right - rect.right, bottom: bounds.bottom - rect.bottom };
          event.currentTarget.setPointerCapture(event.pointerId);
        }}
        onPointerMove={event => {
          const start = moveStart.current;
          if (start) movePopup(start.right + start.x - event.clientX, start.bottom + start.y - event.clientY);
        }}
        onPointerUp={event => {
          moveStart.current = null;
          if (event.currentTarget.hasPointerCapture(event.pointerId)) event.currentTarget.releasePointerCapture(event.pointerId);
        }}
        onPointerCancel={() => { moveStart.current = null; }}
        onLostPointerCapture={() => { moveStart.current = null; }}
        onKeyDown={event => {
          const offsets: Record<string, [number, number]> = { ArrowLeft: [20, 0], ArrowRight: [-20, 0], ArrowUp: [0, 20], ArrowDown: [0, -20] };
          const delta = offsets[event.key];
          if (!delta) return;
          event.preventDefault();
          event.stopPropagation();
          movePopup(position.right + delta[0], position.bottom + delta[1]);
        }}
        style={{ display: 'block', width: '100%', height: 20, padding: 0, marginBottom: 2, border: 0, borderRadius: 3, background: '#252540', color: '#aaaacc', cursor: 'move', touchAction: 'none' }}
      >⠿</button>}
      <svg
        aria-label="Workspace overview — click or drag to jump"
        ref={svgRef}
        width={mmW}
        height={mmH}
        onMouseDown={handleMouseDown}
        style={{ display: 'block', cursor: 'pointer', background: '#0a0a18', borderRadius: 3 }}
      >
        {tiles.map(s => {
          const x = s.x * scaleX;
          const y = s.y * scaleY;
          const w = Math.max(2, s.width * scaleX);
          const h = Math.max(2, s.height * scaleY);
          const fill = s.state === 'connected' ? '#4aaa6a'
            : s.state === 'connecting' ? '#caaa4a'
            : s.state === 'error' ? '#ff5555'
            : '#555';
          return (
            <rect key={s.id} x={x} y={y} width={w} height={h} fill={fill} opacity={0.65} rx={1}>
              <title>{s.title} · viewer {s.state}</title>
            </rect>
          );
        })}
        <rect
          x={vpX}
          y={vpY}
          width={vpW}
          height={vpH}
          fill="rgba(124, 106, 247, 0.15)"
          stroke="#7c6af7"
          strokeWidth={1.5}
          pointerEvents="none"
        />
      </svg>
    </div>
  );
}
