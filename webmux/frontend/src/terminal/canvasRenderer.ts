// High-DPI Canvas 2D renderer consuming libghostty-vt RenderFrame dirty updates.

import {
  CELL_WIDE_SPACER_TAIL,
  CELL_WIDE_WIDE,
  CURSOR_STYLE_BAR,
  CURSOR_STYLE_BLOCK,
  CURSOR_STYLE_BLOCK_HOLLOW,
  CURSOR_STYLE_UNDERLINE,
  DIRTY_FALSE,
  DIRTY_FULL,
  STYLE_FLAG_BOLD,
  STYLE_FLAG_FAINT,
  STYLE_FLAG_INVISIBLE,
  STYLE_FLAG_ITALIC,
  STYLE_FLAG_OVERLINE,
  STYLE_FLAG_STRIKETHROUGH,
  UNDERLINE_CURLY,
  UNDERLINE_DASHED,
  UNDERLINE_DOTTED,
  UNDERLINE_DOUBLE,
  UNDERLINE_NONE,
  UNDERLINE_SINGLE,
  type RenderFrame,
  type RenderRow,
  type RgbColor,
  type SearchMatchSpan,
} from './ghosttyWasm';

export interface CellMetrics {
  cellWidth: number;
  cellHeight: number;
  baseline: number;
  fontSize: number;
  fontFamily: string;
}

export interface CanvasRenderOptions {
  focused: boolean;
  cursorBlinkOn: boolean;
  selectionColor: string;
  searchMatchColor: string;
  searchActiveColor: string;
  searchMatches?: SearchMatchSpan[];
  hoveredHyperlinkRow?: number;
  hoveredHyperlinkCol?: number;
}

const DEFAULT_SELECTION_BG = 'rgba(124, 106, 247, 0.35)';
const DEFAULT_SEARCH_MATCH_BG = 'rgba(124, 106, 247, 0.30)';
const DEFAULT_SEARCH_ACTIVE_BG = 'rgba(80, 250, 123, 0.45)';

function rgbStr(r: number, g: number, b: number, alpha?: number): string {
  return alpha !== undefined ? `rgba(${r},${g},${b},${alpha})` : `rgb(${r},${g},${b})`;
}

/** Measure crisp monospace cell geometry using real Canvas 2D font metrics. */
export function measureCellMetrics(fontFamily: string, fontSize: number): CellMetrics {
  const safeSize = Math.max(8, Math.min(48, fontSize));
  if (typeof document === 'undefined') {
    return {
      cellWidth: Math.ceil(safeSize * 0.6),
      cellHeight: Math.ceil(safeSize * 1.25),
      baseline: Math.ceil(safeSize * 0.96),
      fontSize: safeSize,
      fontFamily,
    };
  }
  const canvas = document.createElement('canvas');
  const ctx = canvas.getContext('2d');
  if (!ctx) {
    return {
      cellWidth: Math.ceil(safeSize * 0.6),
      cellHeight: Math.ceil(safeSize * 1.25),
      baseline: Math.ceil(safeSize * 0.96),
      fontSize: safeSize,
      fontFamily,
    };
  }
  ctx.font = `${safeSize}px ${fontFamily}`;
  const sample = ctx.measureText('MMMMMMMMMM');
  const measuredW = sample.width > 0 ? sample.width / 10 : safeSize * 0.6;
  const ascent = sample.fontBoundingBoxAscent || safeSize * 0.82;
  const descent = sample.fontBoundingBoxDescent || safeSize * 0.24;
  const rawHeight = ascent + descent;
  const cellWidth = Math.max(4, Math.round(measuredW * 100) / 100);
  const cellHeight = Math.max(8, Math.ceil(rawHeight * 1.12));
  const leading = Math.max(0, (cellHeight - rawHeight) / 2);
  const baseline = Math.round(leading + ascent);
  return { cellWidth, cellHeight, baseline, fontSize: safeSize, fontFamily };
}

export class TerminalCanvasRenderer {
  private readonly canvas: HTMLCanvasElement;
  private readonly ctx: CanvasRenderingContext2D | null;
  private metrics: CellMetrics;
  private dpr = 1;
  private lastCols = 0;
  private lastRows = 0;
  private lastCursorRow = -1;
  private lastSearchRows = new Set<number>();

  constructor(canvas: HTMLCanvasElement, metrics: CellMetrics) {
    this.canvas = canvas;
    this.ctx = canvas.getContext('2d', { alpha: false });
    this.metrics = metrics;
  }

  setMetrics(metrics: CellMetrics): void {
    this.metrics = metrics;
  }

  getMetrics(): CellMetrics {
    return this.metrics;
  }

  syncCanvasSize(cols: number, rows: number, cssWidth: number, cssHeight: number): boolean {
    const dpr = typeof window !== 'undefined' ? Math.max(1, window.devicePixelRatio || 1) : 1;
    const targetW = Math.max(1, Math.floor(cssWidth * dpr));
    const targetH = Math.max(1, Math.floor(cssHeight * dpr));
    const changed =
      this.canvas.width !== targetW ||
      this.canvas.height !== targetH ||
      this.dpr !== dpr ||
      this.lastCols !== cols ||
      this.lastRows !== rows;

    if (changed) {
      this.dpr = dpr;
      this.lastCols = cols;
      this.lastRows = rows;
      this.canvas.width = targetW;
      this.canvas.height = targetH;
      this.canvas.style.width = `${cssWidth}px`;
      this.canvas.style.height = `${cssHeight}px`;
    }
    return changed;
  }

  paint(frame: RenderFrame, options: CanvasRenderOptions): void {
    const ctx = this.ctx;
    if (!ctx) return;

    const { cellWidth, cellHeight, baseline, fontSize, fontFamily } = this.metrics;
    const bgCss = rgbStr(frame.colors.background.r, frame.colors.background.g, frame.colors.background.b);

    // Index search matches by row for O(1) lookup while painting
    const searchByRow = new Map<number, SearchMatchSpan[]>();
    const newSearchRows = new Set<number>();
    if (options.searchMatches && options.searchMatches.length > 0) {
      for (const m of options.searchMatches) {
        for (let r = m.startRow; r <= m.endRow; r++) {
          let list = searchByRow.get(r);
          if (!list) {
            list = [];
            searchByRow.set(r, list);
          }
          list.push(m);
          newSearchRows.add(r);
        }
      }
    }

    ctx.save();
    ctx.scale(this.dpr, this.dpr);

    if (frame.dirty === DIRTY_FULL) {
      const cssW = this.canvas.width / this.dpr;
      const cssH = this.canvas.height / this.dpr;
      ctx.fillStyle = bgCss;
      ctx.fillRect(0, 0, cssW, cssH);
    }

    if (frame.dirty !== DIRTY_FALSE) {
      for (const row of frame.changedRows) {
        this.paintRow(ctx, row, frame, bgCss, cellWidth, cellHeight, baseline, fontSize, fontFamily, options, searchByRow.get(row.y));
      }
    }

    // Draw cursor if visible and inside viewport
    const cur = frame.cursor;
    if (cur.viewportHasValue && cur.visible && cur.y < frame.rows && cur.x < frame.cols) {
      const cx = cur.x * cellWidth;
      const cy = cur.y * cellHeight;
      const cw = cur.wideTail ? cellWidth * 2 : cellWidth;
      const cursorRgb: RgbColor = frame.colors.cursorHasValue
        ? frame.colors.cursor
        : frame.colors.foreground;
      const cursorCss = rgbStr(cursorRgb.r, cursorRgb.g, cursorRgb.b);

      if (!options.focused) {
        ctx.strokeStyle = cursorCss;
        ctx.lineWidth = 1.5;
        ctx.strokeRect(cx + 0.75, cy + 0.75, Math.max(1, cw - 1.5), Math.max(1, cellHeight - 1.5));
      } else if (!cur.blinking || options.cursorBlinkOn) {
        ctx.fillStyle = cursorCss;
        ctx.strokeStyle = cursorCss;
        if (cur.style === CURSOR_STYLE_BAR) {
          ctx.fillRect(cx, cy, Math.max(2, Math.round(cellWidth * 0.16)), cellHeight);
        } else if (cur.style === CURSOR_STYLE_UNDERLINE) {
          const h = Math.max(2, Math.round(cellHeight * 0.14));
          ctx.fillRect(cx, cy + cellHeight - h, cw, h);
        } else if (cur.style === CURSOR_STYLE_BLOCK_HOLLOW) {
          ctx.lineWidth = 1.5;
          ctx.strokeRect(cx + 0.75, cy + 0.75, Math.max(1, cw - 1.5), Math.max(1, cellHeight - 1.5));
        } else if (cur.style === CURSOR_STYLE_BLOCK) {
          ctx.globalAlpha = 0.75;
          ctx.fillRect(cx, cy, cw, cellHeight);
          ctx.globalAlpha = 1;
        }
      }
      this.lastCursorRow = cur.y;
    } else {
      this.lastCursorRow = -1;
    }

    this.lastSearchRows = newSearchRows;
    ctx.restore();

    const matchCount = String(options.searchMatches?.length ?? 0);
    if (this.canvas.dataset.renderedSearchMatches !== matchCount) {
      this.canvas.dataset.renderedSearchMatches = matchCount;
    }
  }

  needsFullRepaintForCursorOrSearch(cursorRow: number, searchMatches?: SearchMatchSpan[]): boolean {
    if (cursorRow !== this.lastCursorRow) return true;
    const count = searchMatches?.length ?? 0;
    if (count === 0 && this.lastSearchRows.size > 0) return true;
    if (count > 0) return true;
    return false;
  }

  private paintRow(
    ctx: CanvasRenderingContext2D,
    row: RenderRow,
    frame: RenderFrame,
    defaultBgCss: string,
    cellWidth: number,
    cellHeight: number,
    baseline: number,
    fontSize: number,
    fontFamily: string,
    options: CanvasRenderOptions,
    rowMatches?: SearchMatchSpan[],
  ): void {
    const yPx = row.y * cellHeight;
    const rowWidth = Math.ceil(frame.cols * cellWidth);

    // Clear row to default terminal background
    ctx.fillStyle = defaultBgCss;
    ctx.fillRect(0, yPx, rowWidth + 2, cellHeight);

    const defBg = frame.colors.background;

    // Pass 1: non-default cell backgrounds + selection + search highlights
    for (const cell of row.cells) {
      if (cell.wide === CELL_WIDE_SPACER_TAIL) continue;
      const span = cell.wide === CELL_WIDE_WIDE ? 2 : 1;
      const xPx = cell.col * cellWidth;
      const wPx = span * cellWidth;

      if (cell.bgR !== defBg.r || cell.bgG !== defBg.g || cell.bgB !== defBg.b) {
        ctx.fillStyle = rgbStr(cell.bgR, cell.bgG, cell.bgB);
        ctx.fillRect(xPx, yPx, Math.ceil(wPx) + 0.5, cellHeight + 0.5);
      }

      if (cell.selected) {
        ctx.fillStyle = options.selectionColor || DEFAULT_SELECTION_BG;
        ctx.fillRect(xPx, yPx, Math.ceil(wPx) + 0.5, cellHeight);
      }
    }

    // Search highlights on this row
    if (rowMatches) {
      for (const m of rowMatches) {
        const sCol = row.y === m.startRow ? m.startCol : 0;
        const eCol = row.y === m.endRow ? m.endCol : frame.cols - 1;
        if (eCol >= sCol) {
          ctx.fillStyle = m.isSelected
            ? (options.searchActiveColor || DEFAULT_SEARCH_ACTIVE_BG)
            : (options.searchMatchColor || DEFAULT_SEARCH_MATCH_BG);
          ctx.fillRect(sCol * cellWidth, yPx, (eCol - sCol + 1) * cellWidth, cellHeight);
        }
      }
    }

    // Pass 2: glyphs & text decorations
    ctx.textBaseline = 'alphabetic';
    let lastFont = '';

    for (const cell of row.cells) {
      if (cell.wide === CELL_WIDE_SPACER_TAIL) continue;
      const span = cell.wide === CELL_WIDE_WIDE ? 2 : 1;
      const xPx = cell.col * cellWidth;
      const wPx = span * cellWidth;

      const isInvisible = (cell.flags & STYLE_FLAG_INVISIBLE) !== 0;
      const isFaint = (cell.flags & STYLE_FLAG_FAINT) !== 0;
      const fgCss = rgbStr(cell.fgR, cell.fgG, cell.fgB, isFaint ? 0.55 : undefined);

      if (!isInvisible && cell.text && cell.text !== ' ') {
        const bold = (cell.flags & STYLE_FLAG_BOLD) !== 0;
        const italic = (cell.flags & STYLE_FLAG_ITALIC) !== 0;
        const fontStr = `${italic ? 'italic ' : ''}${bold ? 'bold ' : ''}${fontSize}px ${fontFamily}`;
        if (fontStr !== lastFont) {
          ctx.font = fontStr;
          lastFont = fontStr;
        }
        ctx.fillStyle = fgCss;
        ctx.fillText(cell.text, xPx, yPx + baseline);
      }

      // Underlines (SGR 4 / 4:x) or hovered OSC 8 hyperlink
      const hoveredLink =
        cell.hyperlink &&
        options.hoveredHyperlinkRow === row.y &&
        options.hoveredHyperlinkCol !== undefined &&
        Math.abs(options.hoveredHyperlinkCol - cell.col) <= 2;

      const ulStyle = cell.underline !== UNDERLINE_NONE ? cell.underline : hoveredLink ? UNDERLINE_SINGLE : UNDERLINE_NONE;
      if (ulStyle !== UNDERLINE_NONE) {
        const ulCss = cell.underlineColor
          ? rgbStr(cell.underlineColor.r, cell.underlineColor.g, cell.underlineColor.b)
          : fgCss;
        this.paintUnderline(ctx, ulStyle, ulCss, xPx, yPx + baseline + 2, wPx);
      }

      if (cell.flags & STYLE_FLAG_STRIKETHROUGH) {
        ctx.fillStyle = fgCss;
        ctx.fillRect(xPx, yPx + Math.round(cellHeight * 0.52), wPx, 1);
      }
      if (cell.flags & STYLE_FLAG_OVERLINE) {
        ctx.fillStyle = fgCss;
        ctx.fillRect(xPx, yPx + 1, wPx, 1);
      }
    }
  }

  private paintUnderline(
    ctx: CanvasRenderingContext2D,
    style: number,
    color: string,
    x: number,
    y: number,
    w: number,
  ): void {
    ctx.strokeStyle = color;
    ctx.fillStyle = color;
    ctx.lineWidth = 1;
    switch (style) {
      case UNDERLINE_SINGLE:
        ctx.fillRect(x, y, w, 1);
        break;
      case UNDERLINE_DOUBLE:
        ctx.fillRect(x, y - 1, w, 1);
        ctx.fillRect(x, y + 1, w, 1);
        break;
      case UNDERLINE_DOTTED:
        ctx.save();
        ctx.setLineDash([1.5, 2]);
        ctx.beginPath();
        ctx.moveTo(x, y + 0.5);
        ctx.lineTo(x + w, y + 0.5);
        ctx.stroke();
        ctx.restore();
        break;
      case UNDERLINE_DASHED:
        ctx.save();
        ctx.setLineDash([4, 2]);
        ctx.beginPath();
        ctx.moveTo(x, y + 0.5);
        ctx.lineTo(x + w, y + 0.5);
        ctx.stroke();
        ctx.restore();
        break;
      case UNDERLINE_CURLY: {
        ctx.beginPath();
        const step = 3;
        let up = true;
        ctx.moveTo(x, y);
        for (let px = x; px < x + w; px += step) {
          ctx.lineTo(Math.min(x + w, px + step / 2), up ? y - 1.5 : y + 1.5);
          up = !up;
        }
        ctx.stroke();
        break;
      }
      default:
        break;
    }
  }
}
