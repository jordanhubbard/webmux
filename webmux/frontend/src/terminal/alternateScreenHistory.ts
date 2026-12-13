import type { GhosttyTerminalEngine } from './ghosttyWasm';

const ESC = '\x1b';
const CSI = ESC + '[';
const alternateModes = new Set([47, 1047, 1049]);
type State = 'ground' | 'escape' | 'csi' | 'string' | 'stringEscape';

/** Retain alternate-screen output in a separate viewport for local scrollback.
 * The live terminal receives the original bytes and remains responsible for PTY input. */
export class AlternateScreenHistory {
  private buffer: GhosttyTerminalEngine | null = null;
  private active = false;
  private state: State = 'ground';
  private pending = '';
  private osc = false;

  constructor(private readonly createEngine: () => GhosttyTerminalEngine) {}

  get engine(): GhosttyTerminalEngine | null {
    return this.active ? this.buffer : null;
  }

  resize(...args: Parameters<GhosttyTerminalEngine['resize']>): void {
    this.buffer?.resize(...args);
  }

  setTheme(theme: Parameters<GhosttyTerminalEngine['setTheme']>[0]): void {
    this.buffer?.setTheme(theme);
  }

  private disposeBuffer(): void {
    this.buffer?.dispose();
    this.buffer = null;
  }

  reset(): void {
    this.disposeBuffer();
    this.active = false;
    this.state = 'ground';
    this.pending = '';
    this.osc = false;
  }

  private switchBuffer(mode: number, entering: boolean): void {
    // Ghostty clears on 1049 set and on 1047 reset from the alternate screen.
    if ((entering && mode === 1049) || (!entering && this.active && mode === 1047)) {
      this.disposeBuffer();
    }
    this.active = entering;
    if (entering) this.buffer ??= this.createEngine();
  }

  write(input: string): void {
    let queue = '';
    const flush = () => {
      if (queue) this.engine?.write(queue);
      queue = '';
    };
    const forward = (text: string) => {
      if (this.engine) queue += text;
    };

    for (const char of input) {
      const code = char.charCodeAt(0);
      if (this.state === 'stringEscape') {
        if (char === '\\') {
          forward(ESC + char);
          this.state = 'ground';
          continue;
        }
        // Abort the shadow's string before filtering the next escape sequence.
        forward(ESC + '\x18');
        this.pending = ESC;
        this.state = 'escape';
      }
      switch (this.state) {
        case 'ground':
          if (char === ESC) {
            this.state = 'escape';
            this.pending = char;
          } else {
            forward(char);
          }
          break;
        case 'escape':
          if (char === '[') {
            this.pending = CSI;
            this.state = 'csi';
          } else if (']P^_X'.includes(char)) {
            this.state = 'string';
            this.osc = char === ']';
            forward(this.pending + char);
            this.pending = '';
          } else if (char === ESC) {
            forward(this.pending);
            this.pending = char;
          } else if (code < 0x20 && code !== 0x18 && code !== 0x1a) {
            forward(char);
          } else if (code !== 0x7f) {
            forward(this.pending + char);
            this.pending = '';
            this.state = 'ground';
            if (char === 'c') {
              flush();
              this.reset();
            }
          }
          break;
        case 'csi':
          if (char === ESC) {
            forward(this.pending);
            this.pending = char;
            this.state = 'escape';
          } else if (code === 0x18 || code === 0x1a) {
            forward(this.pending + char);
            this.pending = '';
            this.state = 'ground';
          } else if (code >= 0x40 && code <= 0x7e) {
            const params = this.pending.slice(2);
            const modes = params.startsWith('?') && /^[?][0-9;]+$/.test(params) ? params.slice(1).split(';') : [];
            if ((char === 'h' || char === 'l') && modes.some(mode => alternateModes.has(Number(mode)))) {
              for (const param of modes) {
                const mode = Number(param);
                if (alternateModes.has(mode)) {
                  flush();
                  this.switchBuffer(mode, char === 'h');
                } else {
                  forward(CSI + '?' + param + char);
                }
              }
            } else {
              forward(this.pending + char);
            }
            this.pending = '';
            this.state = 'ground';
          } else if (code < 0x20 || code === 0x7f) {
            if (code !== 0x7f) forward(char);
          } else if (this.pending.length < 128) {
            this.pending += char;
          } else {
            forward(this.pending + char);
            this.pending = '';
            this.state = 'ground';
          }
          break;
        case 'string':
          if (char === ESC) {
            this.state = 'stringEscape';
          } else {
            forward(char);
            if (code === 0x18 || code === 0x1a || (this.osc && code === 7)) this.state = 'ground';
          }
          break;
      }
    }
    flush();
  }
}
