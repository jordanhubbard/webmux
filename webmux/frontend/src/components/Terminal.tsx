import { forwardRef, lazy, Suspense, useCallback, useLayoutEffect, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import {
  GhosttyTerminal,
  type RendererHandoff,
  type TerminalHandle,
  type TerminalProps,
} from '../terminal/GhosttyTerminal';

export { DEFAULT_TERMINAL_THEME, type TerminalHandle, type TerminalProps } from '../terminal/GhosttyTerminal';

const WindowsSnapshotTerminal = lazy(async () => {
  const { WindowsSnapshotTerminal } = await import('./WindowsSnapshotTerminal');
  return { default: WindowsSnapshotTerminal };
});

function SnapshotLoadingFallback({
  restoreFocus,
  onInput,
  onFocusChange,
}: {
  restoreFocus: boolean;
  onInput: (data: string) => void;
  onFocusChange: (focused: boolean) => void;
}) {
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    if (restoreFocus) textareaRef.current?.focus({ preventScroll: true });
  }, [restoreFocus]);
  return (
    <div style={{ position: 'relative', width: '100%', height: '100%' }}>
      <textarea
        ref={textareaRef}
        className="xterm-helper-textarea"
        aria-label="Terminal input"
        autoCapitalize="off"
        autoComplete="off"
        autoCorrect="off"
        spellCheck={false}
        onFocus={() => onFocusChange(true)}
        onBlur={() => onFocusChange(false)}
        onKeyDown={event => {
          if (event.key === 'Enter' && !event.altKey && !event.ctrlKey && !event.metaKey) {
            event.preventDefault();
            onInput('\r');
          }
        }}
        onInput={() => {
          const el = textareaRef.current;
          if (el && el.value) {
            const text = el.value;
            el.value = '';
            onInput(text);
          }
        }}
        style={{
          position: 'absolute',
          left: 0,
          top: 0,
          width: 1,
          height: 1,
          opacity: 0,
          border: 0,
          padding: 0,
          resize: 'none',
          pointerEvents: 'none',
        }}
      />
      <div role="status">Opening terminal…</div>
    </div>
  );
}

export const Terminal = forwardRef<TerminalHandle, TerminalProps>(function Terminal(props, ref) {
  const { sessionId, presentationOperation } = props;
  const [snapshot, setSnapshot] = useState<Pick<TerminalProps, 'sessionId' | 'presentationOperation'>>();
  const handoffRef = useRef<RendererHandoff & { sessionId: string; presentationOperation?: string }>({
    sessionId,
    presentationOperation,
    pendingInput: '',
    restoreFocus: false,
  });

  const consumeHandoff = useCallback((): RendererHandoff => {
    const current = handoffRef.current;
    if (current.sessionId !== sessionId || current.presentationOperation !== presentationOperation) {
      return { pendingInput: '', restoreFocus: false };
    }
    const result = { pendingInput: current.pendingInput, restoreFocus: current.restoreFocus };
    current.pendingInput = '';
    current.restoreFocus = false;
    return result;
  }, [sessionId, presentationOperation]);

  if (snapshot?.sessionId === sessionId && snapshot.presentationOperation === presentationOperation) {
    return (
      <Suspense
        fallback={
          <SnapshotLoadingFallback
            restoreFocus={handoffRef.current.restoreFocus}
            onInput={data => {
              if (handoffRef.current.sessionId === sessionId && handoffRef.current.presentationOperation === presentationOperation) {
                handoffRef.current.pendingInput += data;
              }
            }}
            onFocusChange={focused => {
              if (handoffRef.current.sessionId === sessionId && handoffRef.current.presentationOperation === presentationOperation) {
                handoffRef.current.restoreFocus = focused;
              }
            }}
          />
        }
      >
        <WindowsSnapshotTerminal {...props} ref={ref} consumeHandoff={consumeHandoff} />
      </Suspense>
    );
  }
  return (
    <GhosttyTerminal
      {...props}
      ref={ref}
      onRendererUnsupported={handoff => {
        handoffRef.current = {
          sessionId,
          presentationOperation,
          pendingInput: handoff.pendingInput,
          restoreFocus: handoff.restoreFocus,
        };
        // Keep the next key event on the replacement input even when its chunk
        // is still loading. The old viewer has already refused the renderer.
        flushSync(() => setSnapshot({ sessionId, presentationOperation }));
      }}
    />
  );
});
