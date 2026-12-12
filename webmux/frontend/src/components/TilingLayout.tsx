import { useState, useRef, useCallback, type ReactNode } from 'react';
import {
  clampRatio,
  type DropZone,
  type LayoutNode,
  type SplitNode,
} from '../layout/tilingTree';

interface TilingLayoutProps {
  tree: LayoutNode;
  zoomedSessionId?: string | null;
  draggingSessionId?: string | null;
  onResizeSplit: (splitId: string, ratio: number) => void;
  onDropPane?: (sourceSessionId: string, targetSessionId: string, zone: DropZone) => void;
  renderPane: (sessionId: string) => ReactNode;
}

const DIVIDER_SIZE = 6;

function detectDropZone(rect: DOMRect, clientX: number, clientY: number): DropZone {
  const rx = (clientX - rect.left) / Math.max(1, rect.width);
  const ry = (clientY - rect.top) / Math.max(1, rect.height);
  const edge = 0.27;
  if (rx < edge) return 'left';
  if (rx > 1 - edge) return 'right';
  if (ry < edge) return 'top';
  if (ry > 1 - edge) return 'bottom';
  return 'center';
}

function SplitContainer({
  node,
  zoomedSessionId,
  draggingSessionId,
  activeDrop,
  onDropHover,
  onResizeSplit,
  onDropPane,
  renderPane,
}: {
  node: SplitNode;
  zoomedSessionId?: string | null;
  draggingSessionId?: string | null;
  activeDrop: { targetId: string; zone: DropZone } | null;
  onDropHover: (next: { targetId: string; zone: DropZone } | null) => void;
  onResizeSplit: (splitId: string, ratio: number) => void;
  onDropPane?: (sourceSessionId: string, targetSessionId: string, zone: DropZone) => void;
  renderPane: (sessionId: string) => ReactNode;
}) {
  const containerRef = useRef<HTMLDivElement>(null);
  const [resizing, setResizing] = useState(false);

  const isHorizontal = node.direction === 'horizontal';
  const ratioPct = clampRatio(node.ratio) * 100;

  const startResize = useCallback(
    (event: React.MouseEvent<HTMLDivElement>) => {
      event.preventDefault();
      event.stopPropagation();
      const container = containerRef.current;
      if (!container) return;
      setResizing(true);

      const updateFromClient = (clientX: number, clientY: number) => {
        const rect = container.getBoundingClientRect();
        const nextRatio = isHorizontal
          ? (clientX - rect.left) / Math.max(1, rect.width)
          : (clientY - rect.top) / Math.max(1, rect.height);
        onResizeSplit(node.id, clampRatio(nextRatio));
      };

      const onMove = (e: MouseEvent) => updateFromClient(e.clientX, e.clientY);
      const onUp = () => {
        setResizing(false);
        window.removeEventListener('mousemove', onMove);
        window.removeEventListener('mouseup', onUp);
      };
      window.addEventListener('mousemove', onMove);
      window.addEventListener('mouseup', onUp);
    },
    [isHorizontal, node.id, onResizeSplit],
  );

  return (
    <div
      ref={containerRef}
      data-split-id={node.id}
      data-split-direction={node.direction}
      style={{
        display: 'flex',
        flexDirection: isHorizontal ? 'row' : 'column',
        width: '100%',
        height: '100%',
        minWidth: 0,
        minHeight: 0,
        overflow: zoomedSessionId ? 'visible' : 'hidden',
      }}
    >
      <div
        style={{
          flex: `0 0 calc(${ratioPct}% - ${DIVIDER_SIZE / 2}px)`,
          minWidth: 0,
          minHeight: 0,
          display: 'flex',
          overflow: zoomedSessionId ? 'visible' : 'hidden',
        }}
      >
        <LayoutBranch
          node={node.first}
          zoomedSessionId={zoomedSessionId}
          draggingSessionId={draggingSessionId}
          activeDrop={activeDrop}
          onDropHover={onDropHover}
          onResizeSplit={onResizeSplit}
          onDropPane={onDropPane}
          renderPane={renderPane}
        />
      </div>

      {/* Draggable split divider (double-click to reset to 50/50) */}
      <div
        role="separator"
        aria-orientation={isHorizontal ? 'vertical' : 'horizontal'}
        aria-label={isHorizontal ? 'Resize panes horizontally' : 'Resize panes vertically'}
        title="Drag to resize panes · Double-click to equalize"
        onMouseDown={startResize}
        onDoubleClick={() => onResizeSplit(node.id, 0.5)}
        style={{
          flex: `0 0 ${DIVIDER_SIZE}px`,
          cursor: isHorizontal ? 'col-resize' : 'row-resize',
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'center',
          background: 'transparent',
          userSelect: 'none',
          zIndex: 5,
        }}
      >
        <div
          style={{
            width: isHorizontal ? 2 : '100%',
            height: isHorizontal ? '100%' : 2,
            borderRadius: 1,
            background: resizing ? '#7c6af7' : '#26264d',
            transition: resizing ? 'none' : 'background 0.12s',
          }}
        />
      </div>

      <div
        style={{
          flex: '1 1 0',
          minWidth: 0,
          minHeight: 0,
          display: 'flex',
          overflow: zoomedSessionId ? 'visible' : 'hidden',
        }}
      >
        <LayoutBranch
          node={node.second}
          zoomedSessionId={zoomedSessionId}
          draggingSessionId={draggingSessionId}
          activeDrop={activeDrop}
          onDropHover={onDropHover}
          onResizeSplit={onResizeSplit}
          onDropPane={onDropPane}
          renderPane={renderPane}
        />
      </div>
    </div>
  );
}

function LayoutBranch({
  node,
  zoomedSessionId,
  draggingSessionId,
  activeDrop,
  onDropHover,
  onResizeSplit,
  onDropPane,
  renderPane,
}: {
  node: LayoutNode;
  zoomedSessionId?: string | null;
  draggingSessionId?: string | null;
  activeDrop: { targetId: string; zone: DropZone } | null;
  onDropHover: (next: { targetId: string; zone: DropZone } | null) => void;
  onResizeSplit: (splitId: string, ratio: number) => void;
  onDropPane?: (sourceSessionId: string, targetSessionId: string, zone: DropZone) => void;
  renderPane: (sessionId: string) => ReactNode;
}) {
  if (node.kind === 'split') {
    return (
      <SplitContainer
        node={node}
        zoomedSessionId={zoomedSessionId}
        draggingSessionId={draggingSessionId}
        activeDrop={activeDrop}
        onDropHover={onDropHover}
        onResizeSplit={onResizeSplit}
        onDropPane={onDropPane}
        renderPane={renderPane}
      />
    );
  }

  const sid = node.sessionId;
  const isZoomed = zoomedSessionId === sid;
  const isDragTarget = Boolean(draggingSessionId && draggingSessionId !== sid && !zoomedSessionId);
  const dropZone = activeDrop?.targetId === sid ? activeDrop.zone : null;

  const overlayRect = (zone: DropZone): React.CSSProperties => {
    switch (zone) {
      case 'left': return { top: 0, bottom: 0, left: 0, width: '50%' };
      case 'right': return { top: 0, bottom: 0, right: 0, width: '50%' };
      case 'top': return { left: 0, right: 0, top: 0, height: '50%' };
      case 'bottom': return { left: 0, right: 0, bottom: 0, height: '50%' };
      case 'center': return { inset: 8 };
    }
  };

  return (
    <div
      data-tiling-pane={sid}
      data-zoomed={isZoomed ? 'true' : undefined}
      style={
        isZoomed
          ? {
              position: 'absolute',
              inset: 6,
              zIndex: 35,
              display: 'flex',
              overflow: 'hidden',
              background: '#0d0d1a',
            }
          : {
              position: 'relative',
              width: '100%',
              height: '100%',
              minWidth: 0,
              minHeight: 0,
              display: 'flex',
              overflow: 'hidden',
            }
      }
      onMouseMove={
        isDragTarget
          ? event => {
              const zone = detectDropZone(event.currentTarget.getBoundingClientRect(), event.clientX, event.clientY);
              if (activeDrop?.targetId !== sid || activeDrop.zone !== zone) {
                onDropHover({ targetId: sid, zone });
              }
            }
          : undefined
      }
      onMouseLeave={
        isDragTarget
          ? () => {
              if (activeDrop?.targetId === sid) onDropHover(null);
            }
          : undefined
      }
      onMouseUp={
        isDragTarget
          ? event => {
              const zone = detectDropZone(event.currentTarget.getBoundingClientRect(), event.clientX, event.clientY);
              onDropHover(null);
              if (draggingSessionId) onDropPane?.(draggingSessionId, sid, zone);
            }
          : undefined
      }
    >
      {renderPane(sid)}
      {isDragTarget && dropZone && (
        <div
          data-testid={`drop-preview-${sid}-${dropZone}`}
          style={{
            position: 'absolute',
            ...overlayRect(dropZone),
            background: 'rgba(124, 106, 247, 0.24)',
            border: '2px solid #7c6af7',
            borderRadius: 6,
            pointerEvents: 'none',
            zIndex: 25,
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'center',
            color: '#e5e0ff',
            fontSize: 12,
            fontWeight: 600,
          }}
        >
          {dropZone === 'center' ? 'Swap panes' : `Dock ${dropZone}`}
        </div>
      )}
    </div>
  );
}

export function TilingLayout({
  tree,
  zoomedSessionId,
  draggingSessionId,
  onResizeSplit,
  onDropPane,
  renderPane,
}: TilingLayoutProps) {
  const [activeDrop, setActiveDrop] = useState<{ targetId: string; zone: DropZone } | null>(null);

  return (
    <div
      data-testid="tiling-workspace"
      style={{
        position: 'relative',
        flex: 1,
        width: '100%',
        height: '100%',
        minWidth: 0,
        minHeight: 0,
        padding: 6,
        boxSizing: 'border-box',
        overflow: 'hidden',
        background: '#0d0d1a',
      }}
    >
      <div
        style={{
          width: '100%',
          height: '100%',
          display: 'flex',
        }}
      >
        <LayoutBranch
          node={tree}
          zoomedSessionId={zoomedSessionId}
          draggingSessionId={draggingSessionId}
          activeDrop={draggingSessionId ? activeDrop : null}
          onDropHover={setActiveDrop}
          onResizeSplit={onResizeSplit}
          onDropPane={onDropPane}
          renderPane={renderPane}
        />
      </div>
    </div>
  );
}
