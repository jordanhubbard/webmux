import type { GhosttyTerminalEngine } from './ghosttyWasm';

const ESC = '\x1b';
const CSI = ESC + '[';
const alternateModes = new Set(['47', '1047', '1049']);
type State = 'ground' | 'escape' | 'csi' | 'string' | 'stringEscape';

/** Retain alternate-screen output in a separate viewport for local scrollback.
 * The live terminal receives the original bytes and remains responsible for PTY input. */
export class AlternateScreenHistory {
  engine: GhosttyTerminalEngine | null = null;
  private state: State = 'ground';
  private pending = '';
  private osc = false;

  constructor(private readonly createEngine: () => GhosttyTerminalEngine) {}

  private disposeEngine(): void {
    this.engine?.dispose();
    this.engine = null;
  }

  reset(): void {
    this.disposeEngine();
    this.state = 'ground';
    this.pending = '';
    this.osc = false;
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
          } else {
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
            const switches = modes.filter(mode => alternateModes.has(mode));
            if (switches.length && (char === 'h' || char === 'l')) {
              flush();
              if (char === 'h') {
                this.engine ??= this.createEngine();
              } else {
                this.disposeEngine();
              }
              const other = modes.filter(mode => !alternateModes.has(mode));
              if (other.length) forward(CSI + '?' + other.join(';') + char);
            } else {
              forward(this.pending + char);
            }
            this.pending = '';
            this.state = 'ground';
          } else if (this.pending.length < 128) {
            this.pending += char;
          } else {
            forward(this.pending + char);
            this.pending = '';
            this.state = 'ground';
          }
          break;
        case 'string':
          forward(char);
          if (char === ESC) this.state = 'stringEscape';
          else if (code === 0x18 || code === 0x1a || (this.osc && code === 7)) this.state = 'ground';
          break;
        case 'stringEscape':
          forward(char);
          if (char === '\\') this.state = 'ground';
          else if (char !== ESC) this.state = 'string';
          break;
      }
    }
    flush();
  }
}
